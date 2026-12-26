package surrealgoorm

import (
	"reflect"
	"sync"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/surrealdb/surrealdb.go/pkg/models"
)

var cborMarshaler = reflect.TypeFor[cbor.Marshaler]()

// encodeVars prepares query parameters for the wire. The client encodes
// time.Time as a text datetime, which SurrealDB 4 rejects, and time.Duration
// as a plain integer; both are converted to SurrealDB's native types here, at
// any depth. The caller's map is never modified.
func encodeVars(vars map[string]any) map[string]any {
	if len(vars) == 0 {
		return vars
	}
	out := make(map[string]any, len(vars))
	for k, v := range vars {
		out[k] = encodeValue(v)
	}
	return out
}

func encodeTime(t time.Time) cbor.Tag {
	return cbor.Tag{
		Number:  models.TagCustomDatetime,
		Content: [2]int64{t.Unix(), int64(t.Nanosecond())},
	}
}

func encodeDuration(d time.Duration) cbor.Tag {
	sec := d / time.Second
	return cbor.Tag{
		Number:  models.TagCustomDuration,
		Content: [2]int64{int64(sec), int64(d - sec*time.Second)},
	}
}

func encodeValue(v any) any {
	switch t := v.(type) {
	case nil, string, bool, int, int64, float64, []byte, models.RecordID, *models.RecordID, cbor.Tag:
		return v
	case time.Time:
		return encodeTime(t)
	case time.Duration:
		return encodeDuration(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = encodeValue(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = encodeValue(item)
		}
		return out
	}
	rv := reflect.ValueOf(v)
	if !needsEncoding(rv.Type()) {
		return v
	}
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return encodeValue(rv.Elem().Interface())
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return v
		}
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = encodeValue(rv.Index(i).Interface())
		}
		return out
	case reflect.Map:
		if rv.IsNil() {
			return v
		}
		out := make(map[any]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().Interface()] = encodeValue(iter.Value().Interface())
		}
		return out
	case reflect.Struct:
		meta := reflectMeta(rv.Type())
		out := make(map[string]any, len(meta.fields))
		for _, fm := range meta.fields {
			fv := readField(rv, fm.index)
			if !fv.IsValid() || (fm.omitEmpty && isEmpty(fv)) {
				continue
			}
			out[fm.name] = encodeValue(fv.Interface())
		}
		return out
	}
	return v
}

// isEmpty matches the encoding/json definition used by omitempty.
func isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Struct:
		return false
	}
	return v.IsZero()
}

var encodingCache sync.Map // reflect.Type -> bool

// needsEncoding reports whether values of type t can hold a time or duration.
// Everything else is handed to the client untouched.
func needsEncoding(t reflect.Type) bool {
	if v, ok := encodingCache.Load(t); ok {
		return v.(bool)
	}
	need := findTime(t, map[reflect.Type]bool{})
	encodingCache.Store(t, need)
	return need
}

func findTime(t reflect.Type, seen map[reflect.Type]bool) bool {
	if t == timeType || t == durationType {
		return true
	}
	if seen[t] || t.Implements(cborMarshaler) || reflect.PointerTo(t).Implements(cborMarshaler) ||
		t.PkgPath() == recordIDType.PkgPath() {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return findTime(t.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if f := t.Field(i); (f.IsExported() || f.Anonymous) && findTime(f.Type, seen) {
				return true
			}
		}
	}
	return false
}
