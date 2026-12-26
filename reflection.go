package surrealgoorm

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/surrealdb/surrealdb.go/pkg/models"
)

// structToMap returns the database attributes of the struct behind v. Relation
// fields and nil pointers are left out.
func structToMap(v any) (map[string]any, error) {
	return structAttrs(v, false)
}

// structAttrs is structToMap with control over nil pointers: when keepNil is
// set they are reported as nil so that an update clears the stored value.
func structAttrs(v any, keepNil bool) (map[string]any, error) {
	rv, ok := structValue(v)
	if !ok {
		return nil, fmt.Errorf("surrealgoorm: expected a non-nil struct, got %T", v)
	}
	meta := reflectMeta(rv.Type())
	out := make(map[string]any, len(meta.fields))
	for _, fm := range meta.fields {
		if !fm.tagged || meta.relJSON[fm.name] {
			continue
		}
		fv := readField(rv, fm.index)
		if !fv.IsValid() {
			continue
		}
		if fv.Kind() == reflect.Pointer {
			if fv.IsNil() {
				if keepNil {
					out[fm.name] = nil
				}
				continue
			}
			if fv.Type().Elem() != recordIDType {
				fv = fv.Elem()
			}
		}
		out[fm.name] = fv.Interface()
	}
	return out, nil
}

// applyMapToStruct assigns attrs to the matching tagged fields of out. Unknown
// keys are ignored; a value of the wrong type is an error.
func applyMapToStruct(out any, attrs map[string]any) error {
	for k, v := range attrs {
		fv := namedField(out, k, true)
		if !fv.IsValid() {
			continue
		}
		if v == nil {
			fv.SetZero()
			continue
		}
		if sv := reflect.ValueOf(v); sv.Type().AssignableTo(fv.Type()) {
			fv.Set(sv)
			continue
		}
		if err := decodeValue(v, fv); err != nil {
			return fmt.Errorf("surrealgoorm: field %q: %w", k, err)
		}
	}
	return nil
}

func applyTimestamps(attrs map[string]any, data any, creating bool, meta *modelMeta) {
	if meta == nil || !meta.timestamps {
		return
	}
	now := time.Now().UTC()
	set := func(name string) {
		fm := meta.byName[name]
		if fm == nil || hasTime(attrs[name]) {
			return
		}
		attrs[name] = now
		setTimestampField(data, name, now)
	}
	if creating {
		set("created_at")
	}
	set("updated_at")
}

func hasTime(v any) bool {
	switch t := v.(type) {
	case time.Time:
		return !t.IsZero()
	case *time.Time:
		return t != nil && !t.IsZero()
	case string:
		return t != ""
	case models.CustomDateTime:
		return !t.Time.IsZero()
	case *models.CustomDateTime:
		return t != nil && !t.Time.IsZero()
	}
	return false
}

func setTimestampField(data any, name string, now time.Time) {
	if data == nil {
		return
	}
	fv := namedField(data, name, true)
	if !fv.IsValid() || !fv.CanSet() {
		return
	}
	if fv.Kind() == reflect.Pointer {
		fv.Set(reflect.New(fv.Type().Elem()))
		fv = fv.Elem()
	}
	switch {
	case fv.Type() == timeType:
		fv.Set(reflect.ValueOf(now))
	case fv.Kind() == reflect.String:
		fv.SetString(now.Format(time.RFC3339Nano))
	}
}

// fieldValue returns the non-zero value of a tagged field, following pointers.
func fieldValue(v any, name string) (any, bool) {
	fv := namedField(v, name, false)
	for fv.IsValid() && fv.Kind() == reflect.Pointer {
		fv = fv.Elem()
	}
	if !fv.IsValid() || fv.IsZero() {
		return nil, false
	}
	return fv.Interface(), true
}

func getID(v any) (any, bool) { return fieldValue(v, "id") }

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func toInt(v any) int {
	f, _ := toFloat64(v)
	if rv := reflect.ValueOf(v); rv.IsValid() && rv.CanInt() {
		return int(rv.Int())
	}
	return int(f)
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case nil:
		return 0, false
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case models.DecimalString:
		f, err := strconv.ParseFloat(string(n), 64)
		return f, err == nil
	}
	rv := reflect.ValueOf(v)
	switch {
	case rv.CanFloat():
		return rv.Float(), true
	case rv.CanInt():
		return float64(rv.Int()), true
	case rv.CanUint():
		return float64(rv.Uint()), true
	}
	return 0, false
}
