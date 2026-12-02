package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---------------------------------------------------------------- attachments

// MaxAttachmentSize is the largest file that can be attached to an item.
const MaxAttachmentSize = 64 << 20

// Attachment is the metadata of a file attached to an item; the bytes are
// fetched separately with GetAttachment.
type Attachment struct {
	ID          int64  `json:"id"`
	ItemID      int64  `json:"item_id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	CreatedAt   string `json:"created_at"`
}

const attachmentCols = `a.ID, a.Item_ID, a.File_Name, a.Media_Type, a.Size_Bytes, a.Created_UTC`

func scanAttachment(r scanner, extra ...any) (*Attachment, error) {
	var a Attachment
	var created time.Time
	dest := append([]any{&a.ID, &a.ItemID, &a.Name, &a.ContentType, &a.Size, &created}, extra...)
	if err := r.Scan(dest...); err != nil {
		return nil, err
	}
	a.CreatedAt = stamp(created)
	return &a, nil
}

// fillAttachments attaches live attachment metadata to the items, oldest
// first. A single item is looked up directly; a set is filled from one scan.
func fillAttachments(ctx context.Context, q querier, items map[int64]*Item) error {
	sql := `SELECT ` + attachmentCols + ` FROM Attachments a WHERE a.Deleted_UTC IS NULL`
	var args []any
	if len(items) == 1 {
		for id := range items {
			sql += ` AND a.Item_ID = $1`
			args = append(args, id)
		}
	}
	rows, err := q.Query(ctx, sql+` ORDER BY a.ID`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return err
		}
		if it, ok := items[a.ItemID]; ok {
			it.Attachments = append(it.Attachments, *a)
		}
	}
	return rows.Err()
}

// baseName strips any directory components (either separator) from a file
// name supplied by a client.
func baseName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return strings.TrimSpace(name)
}

// CheckAttachment applies the validation AddAttachment performs on a file's
// name and size, returning the stored form of the name (its base name,
// trimmed). Callers with several files use it to reject the whole batch
// before anything is stored.
func CheckAttachment(name string, size int) (string, error) {
	name = baseName(strings.TrimSpace(name))
	if name == "" {
		return "", verr("file name is required")
	}
	if len(name) > 255 {
		return "", verr("file name must be at most 255 characters")
	}
	if err := noNUL("file name", name); err != nil {
		return "", err
	}
	if size == 0 {
		return "", verr("empty file: %s", name)
	}
	if size > MaxAttachmentSize {
		return "", verr("file is larger than the %d MiB limit", MaxAttachmentSize>>20)
	}
	return name, nil
}

// maxMediaType is the longest content type kept (the column's width).
const maxMediaType = 255

// GetAttachmentMeta returns an attachment's metadata without its bytes,
// under the same visibility rules as GetAttachment.
func (s *Store) GetAttachmentMeta(ctx context.Context, id int64) (*Attachment, error) {
	a, err := scanAttachment(s.Pool.QueryRow(ctx, `SELECT `+attachmentCols+` FROM Attachments a
		JOIN Items i ON i.ID = a.Item_ID AND i.Deleted_UTC IS NULL
		WHERE a.ID = $1::bigint AND a.Deleted_UTC IS NULL`, id))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return a, err
}

// AddAttachment stores data as a file attached to a live item. Only the base
// name of name is kept; an empty contentType (or one that is no media type
// at all: too long, or with a NUL in it) is stored as
// application/octet-stream.
func (s *Store) AddAttachment(ctx context.Context, itemID int64, name, contentType string, data []byte) (*Attachment, error) {
	name, err := CheckAttachment(name, len(data))
	if err != nil {
		return nil, err
	}
	if contentType == "" || len(contentType) > maxMediaType || strings.ContainsRune(contentType, 0) {
		contentType = "application/octet-stream"
	}
	// One statement: the file lands only if the item is live as it does.
	a, err := scanAttachment(s.Pool.QueryRow(ctx, `
		INSERT INTO Attachments AS a (Item_ID, File_Name, Media_Type, Size_Bytes, Data)
		SELECT i.ID, $2::varchar, $3::varchar, $4::int, $5::bytea FROM Items i
		 WHERE i.ID = $1::bigint AND i.Deleted_UTC IS NULL
		RETURNING `+attachmentCols, itemID, name, contentType, len(data), data))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return a, err
}

// GetAttachment returns an attachment's metadata and bytes. Soft-deleted
// attachments and attachments of soft-deleted items are not found.
func (s *Store) GetAttachment(ctx context.Context, id int64) (*Attachment, []byte, error) {
	var data []byte
	a, err := scanAttachment(s.Pool.QueryRow(ctx, `SELECT `+attachmentCols+`, a.Data FROM Attachments a
		JOIN Items i ON i.ID = a.Item_ID AND i.Deleted_UTC IS NULL
		WHERE a.ID = $1::bigint AND a.Deleted_UTC IS NULL`, id), &data)
	if isNoRows(err) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return a, data, nil
}

// ListAttachments returns the live attachments of a live item, oldest first.
func (s *Store) ListAttachments(ctx context.Context, itemID int64) ([]Attachment, error) {
	out := []Attachment{}
	err := s.read(ctx, func(tx pgx.Tx) error {
		if typ, err := liveItemType(ctx, tx, itemID); err != nil {
			return err
		} else if typ == "" {
			return ErrNotFound
		}
		rows, err := tx.Query(ctx, `SELECT `+attachmentCols+` FROM Attachments a
			WHERE a.Item_ID = $1::bigint AND a.Deleted_UTC IS NULL ORDER BY a.ID`, itemID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAttachment(rows)
			if err != nil {
				return err
			}
			out = append(out, *a)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteAttachment soft-deletes an attachment.
func (s *Store) DeleteAttachment(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE Attachments SET Deleted_UTC = UTC_Now() WHERE ID = $1::bigint AND Deleted_UTC IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RestoreAttachment undoes a soft delete. Restoring an attachment whose item
// is deleted is rejected; restoring a live attachment is a no-op.
func (s *Store) RestoreAttachment(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var deleted, itemDeleted bool
		err := tx.QueryRow(ctx, `SELECT a.Deleted_UTC IS NOT NULL, i.Deleted_UTC IS NOT NULL
			FROM Attachments a JOIN Items i ON i.ID = a.Item_ID WHERE a.ID = $1::bigint`, id).Scan(&deleted, &itemDeleted)
		if isNoRows(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if !deleted {
			return nil
		}
		if itemDeleted {
			return verr("cannot restore: its item is deleted")
		}
		_, err = tx.Exec(ctx, `UPDATE Attachments SET Deleted_UTC = NULL WHERE ID = $1::bigint`, id)
		return err
	})
}
