package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"
)

// Settings are stored as JSON documents and round-trip through Go structs.
// A build that does not know a field (an older release after a rollback, or
// a parallel development branch) used to drop it on the next save: on box
// .110 the gallery configuration of a newer build vanished that way.
// saveStructSetting therefore keeps every key of the stored document that the
// struct type of v does not know. Keys the type knows are written exactly as
// the struct encodes them, so a deliberately cleared (omitempty) field stays
// cleared and is not resurrected.
func (s *Store) saveStructSetting(key string, v any) error {
	return s.saveStructSettingWith(key, v, nil)
}
func (s *Store) saveStructSettingWith(key string, v any, also func(*sql.Tx) error) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous string
	switch err := tx.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&previous); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	default:
		raw = preserveUnknownJSON([]byte(previous), raw, reflect.TypeOf(v))
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		key, string(raw), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if also != nil {
		if err := also(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// preserveUnknownJSON returns next with the keys from previous that type t
// does not declare. Nested structs are merged recursively, and slices of
// structs element by element when both elements carry the same "id". next is
// returned unchanged (byte for byte) when there is nothing to keep, and also
// when previous is not valid JSON.
func preserveUnknownJSON(previous, next []byte, t reflect.Type) []byte {
	prev, ok := decodeJSONValue(previous)
	if !ok {
		return next
	}
	cur, ok := decodeJSONValue(next)
	if !ok {
		return next
	}
	merged, changed := mergeUnknownJSON(prev, cur, t)
	if !changed {
		return next
	}
	out, err := json.Marshal(merged)
	if err != nil {
		return next
	}
	return out
}

func decodeJSONValue(raw []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber() // keep numbers exactly as stored
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	return value, true
}

func mergeUnknownJSON(prev, cur any, t reflect.Type) (any, bool) {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return cur, false
	}
	switch t.Kind() {
	case reflect.Struct:
		prevMap, ok1 := prev.(map[string]any)
		curMap, ok2 := cur.(map[string]any)
		if !ok1 || !ok2 {
			return cur, false
		}
		fields := jsonFieldTypes(t)
		changed := false
		for key, prevValue := range prevMap {
			fieldType, known := fields[strings.ToLower(key)]
			curValue, present := curMap[key]
			switch {
			case !known && !present:
				curMap[key] = prevValue
				changed = true
			case known && present:
				if merged, ok := mergeUnknownJSON(prevValue, curValue, fieldType); ok {
					curMap[key] = merged
					changed = true
				}
			}
		}
		return curMap, changed
	case reflect.Slice, reflect.Array:
		elem := t.Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		prevList, ok1 := prev.([]any)
		curList, ok2 := cur.([]any)
		if elem.Kind() != reflect.Struct || !ok1 || !ok2 {
			return cur, false
		}
		byID := map[string]any{}
		for _, item := range prevList {
			if id, ok := jsonObjectID(item); ok {
				byID[id] = item
			}
		}
		changed := false
		for i, item := range curList {
			id, ok := jsonObjectID(item)
			if !ok {
				continue
			}
			if previous, found := byID[id]; found {
				if merged, ok := mergeUnknownJSON(previous, item, elem); ok {
					curList[i] = merged
					changed = true
				}
			}
		}
		return curList, changed
	case reflect.Map:
		prevMap, ok1 := prev.(map[string]any)
		curMap, ok2 := cur.(map[string]any)
		if !ok1 || !ok2 {
			return cur, false
		}
		changed := false
		for key, curValue := range curMap {
			if prevValue, found := prevMap[key]; found {
				if merged, ok := mergeUnknownJSON(prevValue, curValue, t.Elem()); ok {
					curMap[key] = merged
					changed = true
				}
			}
		}
		return curMap, changed
	}
	return cur, false
}

func jsonObjectID(item any) (string, bool) {
	object, ok := item.(map[string]any)
	if !ok {
		return "", false
	}
	id, ok := object["id"].(string)
	return id, ok && id != ""
}

// jsonFieldTypes maps the lower-cased JSON names of t's fields (as
// encoding/json matches them case-insensitively) to their types, including
// promoted fields of embedded structs.
func jsonFieldTypes(t reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if field.Anonymous && name == "" {
			embedded := field.Type
			for embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct {
				for key, value := range jsonFieldTypes(embedded) {
					if _, exists := fields[key]; !exists {
						fields[key] = value
					}
				}
				continue
			}
		}
		if !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		fields[strings.ToLower(name)] = field.Type
	}
	return fields
}
