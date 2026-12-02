package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"planner/internal/legacy"
)

// The types the API sends are, field for field (name, order, JSON tag and
// Go type), the ones Planner 1.8 sent, so that a client built for 1.x (the
// Android app decodes into fixed models) reads 2.0's answers. The one
// addition is User.IsVirtual, after the fields that were there.
func TestWireTypesAreVersion1s(t *testing.T) {
	type field struct{ name, tag, typ string }
	fields := func(v any) []field {
		rt := reflect.TypeOf(v)
		var out []field
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			typ := f.Type.String()
			if f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Struct {
				typ = "[]" + f.Type.Elem().Name() // the package differs, the shape is compared on its own
			}
			out = append(out, field{f.Name, f.Tag.Get("json"), typ})
		}
		return out
	}
	for name, pair := range map[string][2]any{
		"Item":         {legacy.Item{}, Item{}},
		"StatusChange": {legacy.StatusChange{}, StatusChange{}},
		"Attachment":   {legacy.Attachment{}, Attachment{}},
		"Scratch":      {legacy.Scratch{}, Scratch{}},
		"Patch":        {legacy.Patch{}, Patch{}},
	} {
		if old, now := fields(pair[0]), fields(pair[1]); !reflect.DeepEqual(old, now) {
			t.Errorf("%s changed:\n 1.8: %v\n 2.0: %v", name, old, now)
		}
	}
	old, now := fields(legacy.User{}), fields(User{})
	if len(now) != len(old)+1 || !reflect.DeepEqual(old, now[:len(old)]) || now[len(old)] != (field{"IsVirtual", "is_virtual", "bool"}) {
		t.Errorf("User changed by more than is_virtual:\n 1.8: %v\n 2.0: %v", old, now)
	}
	// The settings a client may know are the same too, and so are the
	// preferences it knew.
	if !reflect.DeepEqual(legacy.SettingDefaults, SettingDefaults) {
		t.Error("SettingDefaults changed")
	}
	// Preferences may be added (2.1: history), never changed or taken away.
	added := map[string]string{"history": "0"}
	for k, v := range legacy.PrefDefaults {
		if PrefDefaults[k] != v {
			t.Errorf("PrefDefaults[%q] changed: %q -> %q", k, v, PrefDefaults[k])
		}
	}
	for k, v := range PrefDefaults {
		if _, old := legacy.PrefDefaults[k]; !old && added[k] != v {
			t.Errorf("PrefDefaults[%q] = %q is new and not listed here", k, v)
		}
	}
	// Empty lists are [], not null.
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("p")})
	raw, _ := json.Marshal(p)
	var m map[string]json.RawMessage
	json.Unmarshal(raw, &m)
	for _, k := range []string{"blocked_by", "blocks", "attachments"} {
		if string(m[k]) != "[]" {
			t.Errorf("%s of a new item is %s", k, m[k])
		}
	}
}
