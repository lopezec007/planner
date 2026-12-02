package legacy

import "database/sql"

// This package is Planner 1.8's store, kept as it was (store.go, scratch.go
// and their tests are that release's, with the package renamed) for one
// purpose: `planner import-sqlite` opens a 1.x SQLite file with it, which
// brings a file of any earlier schema version up to version 8 exactly as
// starting Planner 1.8 on it would have, and then reads the tables.
// Nothing else uses it, and it is not to be developed further.

// DB is the open database, for reading the tables as they are.
func (s *Store) DB() *sql.DB { return s.db }

// SchemaVersion is the schema version Open brings a database to.
const SchemaVersion = schemaVersion

// DefaultShort is the chip label 1.x derived from a name.
func DefaultShort(name string) string { return defaultShort(name) }
