package surrealgoorm

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/surrealdb/surrealdb.go/pkg/models"
)

var (
	timeType      = reflect.TypeFor[time.Time]()
	durationType  = reflect.TypeFor[time.Duration]()
	recordIDType  = reflect.TypeFor[models.RecordID]()
	jsonUnmarshal = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshal = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// mapToStruct copies a decoded SurrealDB record into the struct behind out.
func mapToStruct(raw map[string]any, out any) error {
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("mapToStruct: out must be a non-nil pointer, got %T", out)
	}
	target := rv.Elem()
	for target.Kind() == reflect.Pointer {
		if target.IsNil() {
			target.Set(reflect.New(target.Type().Elem()))
		}
		target = target.Elem()
	}
	switch target.Kind() {
	case reflect.Struct:
		return decodeStruct(raw, target)
	case reflect.Map, reflect.Interface:
		return decodeJSON(raw, target)
	}
	return fmt.Errorf("mapToStruct: target must be a struct, got %s", target.Kind())
}

func decodeStruct(raw map[string]any, dst reflect.Value) error {
	meta := reflectMeta(dst.Type())
	if meta.useJSON {
		return decodeJSON(raw, dst)
	}
	for key, value := range raw {
		fm := meta.byName[key]
		if fm == nil {
			if fm = meta.byFold[strings.ToLower(key)]; fm == nil {
				continue
			}
		}
		if err := decodeValue(value, writeField(dst, fm.index)); err != nil {
			return fmt.Errorf("surrealgoorm: field %q: %w", key, err)
		}
	}
	return nil
}

// decodeValue assigns src to dst. The common shapes are handled directly;
// anything unusual goes through encoding/json so custom unmarshalers and
// interface-typed fields behave as they would when decoding a JSON response.
func decodeValue(src any, dst reflect.Value) error {
	switch v := src.(type) {
	case nil, models.CustomNil, *models.CustomNil:
		switch dst.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
			dst.SetZero()
		}
		return nil
	case *models.RecordID:
		src = *v
	case *models.CustomDateTime:
		src = v.Time
	case models.CustomDateTime:
		src = v.Time
	case *models.CustomDuration:
		src = v.Duration
	case models.CustomDuration:
		src = v.Duration
	}

	if dst.Kind() == reflect.Pointer {
		// Decode into a fresh value so a shared pointer is never mutated.
		ptr := reflect.New(dst.Type().Elem())
		if err := decodeValue(src, ptr.Elem()); err != nil {
			return err
		}
		dst.Set(ptr)
		return nil
	}

	sv := reflect.ValueOf(src)
	switch dst.Type() {
	case timeType, recordIDType:
		if sv.Type() == dst.Type() {
			dst.Set(sv)
			return nil
		}
		if s, ok := src.(string); ok && dst.Type() == recordIDType {
			rid, ok := parseRecordID(s)
			if !ok {
				return fmt.Errorf("%q is not a record id", s)
			}
			dst.Set(reflect.ValueOf(rid))
			return nil
		}
		return decodeJSON(src, dst)
	case durationType:
		if d, ok := src.(time.Duration); ok {
			dst.SetInt(int64(d))
			return nil
		}
	}
	if sv.Type() == dst.Type() && dst.Kind() != reflect.Interface && dst.Kind() != reflect.Map && dst.Kind() != reflect.Slice {
		dst.Set(sv)
		return nil
	}
	if ptr := reflect.PointerTo(dst.Type()); ptr.Implements(jsonUnmarshal) || ptr.Implements(textUnmarshal) {
		return decodeJSON(src, dst)
	}

	switch dst.Kind() {
	case reflect.String:
		switch v := src.(type) {
		case string:
			dst.SetString(v)
			return nil
		case models.RecordID:
			dst.SetString(v.String())
			return nil
		}
	case reflect.Bool:
		if v, ok := src.(bool); ok {
			dst.SetBool(v)
			return nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if sv.CanInt() && !dst.OverflowInt(sv.Int()) {
			dst.SetInt(sv.Int())
			return nil
		}
		if sv.CanUint() && sv.Uint() <= 1<<63-1 && !dst.OverflowInt(int64(sv.Uint())) {
			dst.SetInt(int64(sv.Uint()))
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if sv.CanUint() && !dst.OverflowUint(sv.Uint()) {
			dst.SetUint(sv.Uint())
			return nil
		}
		if sv.CanInt() && sv.Int() >= 0 && !dst.OverflowUint(uint64(sv.Int())) {
			dst.SetUint(uint64(sv.Int()))
			return nil
		}
	case reflect.Float32, reflect.Float64:
		switch {
		case sv.CanFloat():
			dst.SetFloat(sv.Float())
			return nil
		case sv.CanInt():
			dst.SetFloat(float64(sv.Int()))
			return nil
		case sv.CanUint():
			dst.SetFloat(float64(sv.Uint()))
			return nil
		}
	case reflect.Struct:
		switch v := src.(type) {
		case map[string]any:
			return decodeStruct(v, dst)
		case models.RecordID:
			// A record link that was not fetched: keep its id.
			if fm := reflectMeta(dst.Type()).byName["id"]; fm != nil {
				return decodeValue(v, writeField(dst, fm.index))
			}
		}
	case reflect.Slice:
		if b, ok := src.([]byte); ok && dst.Type().Elem().Kind() == reflect.Uint8 {
			dst.SetBytes(append([]byte(nil), b...))
			return nil
		}
		if items, ok := src.([]any); ok && dst.Type().Elem().Kind() != reflect.Interface {
			out := reflect.MakeSlice(dst.Type(), len(items), len(items))
			for i, item := range items {
				if err := decodeValue(item, out.Index(i)); err != nil {
					return fmt.Errorf("index %d: %w", i, err)
				}
			}
			dst.Set(out)
			return nil
		}
	}
	return decodeJSON(src, dst)
}

func decodeJSON(src any, dst reflect.Value) error {
	b, err := json.Marshal(sanitizeJSON(src))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst.Addr().Interface())
}

func sanitizeJSON(v any) any {
	switch t := v.(type) {
	case nil, models.CustomNil, *models.CustomNil:
		return nil
	case string, bool, int64, uint64, float64, time.Time, []byte:
		return t
	case models.RecordID:
		return t.String()
	case *models.RecordID:
		return t.String()
	case models.CustomDateTime:
		return t.Time
	case *models.CustomDateTime:
		return t.Time
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[fmt.Sprint(iter.Key().Interface())] = sanitizeJSON(iter.Value().Interface())
		}
		return out
	case reflect.Slice:
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = sanitizeJSON(rv.Index(i).Interface())
		}
		return out
	default:
		return v
	}
}
