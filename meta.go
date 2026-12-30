package surrealgoorm

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

type relKind int

const (
	relNone relKind = iota
	relHasMany
	relHasOne
	relBelongsTo
	relFetch
	relGraph
)

type relationMeta struct {
	kind      relKind
	fieldName string
	jsonName  string
	table     string
	fk        string
	edge      string
	inbound   bool // graph relations only: follow <-edge<- instead of ->edge->
	fieldType reflect.Type
	elemType  reflect.Type // related model struct type
	index     []int
}

// fieldMeta describes one struct field reachable from a model, including the
// fields promoted from embedded structs.
type fieldMeta struct {
	name      string
	index     []int
	typ       reflect.Type
	tagged    bool // has an explicit json name, so it is written to the database
	omitEmpty bool
}

// modelMeta is everything the ORM needs to know about a struct type. It is
// computed once per type and must be treated as read-only.
type modelMeta struct {
	timestamps bool
	softDelete bool
	hasID      bool
	fillable   map[string]bool
	guarded    map[string]bool
	links      map[string]bool // string fields stored as record links
	relations  []*relationMeta
	relByName  map[string]*relationMeta
	relJSON    map[string]bool

	fields  []*fieldMeta
	byName  map[string]*fieldMeta
	byFold  map[string]*fieldMeta // lower-cased names, mirroring encoding/json
	useJSON bool                  // a field uses the ",string" option
}

var metaCache sync.Map // reflect.Type -> *modelMeta

// reflectMeta returns the cached metadata for t, computing it on first use.
func reflectMeta(t reflect.Type) *modelMeta {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if m, ok := metaCache.Load(t); ok {
		return m.(*modelMeta)
	}
	m, _ := metaCache.LoadOrStore(t, buildMeta(t))
	return m.(*modelMeta)
}

func buildMeta(t reflect.Type) *modelMeta {
	meta := &modelMeta{
		fillable:  map[string]bool{},
		guarded:   map[string]bool{},
		links:     map[string]bool{},
		relByName: map[string]*relationMeta{},
		relJSON:   map[string]bool{},
		byName:    map[string]*fieldMeta{},
		byFold:    map[string]*fieldMeta{},
	}
	if t.Kind() == reflect.Struct {
		meta.collect(t, nil, map[reflect.Type]bool{})
	}
	return meta
}

func (meta *modelMeta) collect(t reflect.Type, prefix []int, seen map[reflect.Type]bool) {
	if seen[t] {
		return
	}
	seen[t] = true
	defer delete(seen, t)

	type embedded struct {
		t     reflect.Type
		index []int
	}
	var later []embedded
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		index := append(append([]int(nil), prefix...), i)
		tag := f.Tag.Get("json")
		name, opts, _ := strings.Cut(tag, ",")
		if tag == "-" {
			continue
		}
		if f.Anonymous && name == "" {
			et := f.Type
			if et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct && (f.IsExported() || f.Type.Kind() != reflect.Pointer) {
				later = append(later, embedded{et, index})
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		fm := &fieldMeta{name: name, index: index, typ: f.Type, tagged: name != "", omitEmpty: hasOption(opts, "omitempty")}
		if name == "" {
			fm.name = f.Name
		}
		if hasOption(opts, "string") {
			meta.useJSON = true
		}
		if meta.byName[fm.name] != nil {
			continue // shadowed by a shallower field
		}
		meta.fields = append(meta.fields, fm)
		meta.byName[fm.name] = fm
		if fold := strings.ToLower(fm.name); meta.byFold[fold] == nil {
			meta.byFold[fold] = fm
		}
		if fm.tagged {
			meta.applyTags(f, fm)
		}
	}
	// Embedded structs come last so that outer fields win, as in Go itself.
	for _, e := range later {
		meta.collect(e.t, e.index, seen)
	}
}

func (meta *modelMeta) applyTags(f reflect.StructField, fm *fieldMeta) {
	switch fm.name {
	case "id":
		meta.hasID = true
	case "created_at", "updated_at":
		meta.timestamps = true
	case "deleted_at":
		meta.softDelete = true
	}
	tag := f.Tag.Get("orm")
	if tag == "" {
		return
	}
	rel := &relationMeta{
		fieldName: f.Name,
		jsonName:  fm.name,
		fieldType: f.Type,
		elemType:  relatedElemType(f.Type),
		index:     fm.index,
	}
	for _, part := range strings.Split(tag, ",") {
		key, value, _ := strings.Cut(strings.TrimSpace(part), ":")
		switch key {
		case "fillable":
			meta.fillable[fm.name] = true
		case "guarded":
			meta.guarded[fm.name] = true
		case "link":
			meta.links[fm.name] = true
		case "has_many":
			rel.kind = relHasMany
		case "has_one":
			rel.kind = relHasOne
		case "belongs_to":
			rel.kind = relBelongsTo
		case "fetch":
			rel.kind = relFetch
		case "graph":
			rel.kind = relGraph
		case "table":
			rel.table = value
		case "fk":
			rel.fk = value
		case "edge":
			rel.edge = value
		case "in":
			rel.inbound = true
		}
	}
	if rel.kind == relNone {
		return
	}
	meta.relations = append(meta.relations, rel)
	meta.relByName[f.Name] = rel
	meta.relByName[fm.name] = rel
	meta.relJSON[fm.name] = true
}

func hasOption(opts, want string) bool {
	for opts != "" {
		var o string
		o, opts, _ = strings.Cut(opts, ",")
		if o == want {
			return true
		}
	}
	return false
}

func relatedElemType(ft reflect.Type) reflect.Type {
	if ft.Kind() == reflect.Slice {
		ft = ft.Elem()
	}
	if ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	return ft
}

func (meta *modelMeta) relationByType(t reflect.Type) (*relationMeta, error) {
	var matches []*relationMeta
	for _, rel := range meta.relations {
		if rel.fieldType == t {
			matches = append(matches, rel)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("surrealgoorm: no relation field of type %s", t)
	case 1:
		return matches[0], nil
	default:
		names := make([]string, len(matches))
		for i, rel := range matches {
			names[i] = rel.fieldName
		}
		return nil, fmt.Errorf("surrealgoorm: ambiguous relation type %s (fields %s); use WithField", t, strings.Join(names, ", "))
	}
}

func (meta *modelMeta) relationByName(name string) (*relationMeta, error) {
	rel, ok := meta.relByName[name]
	if !ok {
		return nil, fmt.Errorf("surrealgoorm: unknown relation %q", name)
	}
	return rel, nil
}

// validate reports a relation tag that is missing something it needs.
func (rel *relationMeta) validate() error {
	switch rel.kind {
	case relHasMany, relHasOne, relBelongsTo:
		if rel.table == "" || rel.fk == "" {
			return fmt.Errorf("surrealgoorm: relation %q requires table and fk tags", rel.fieldName)
		}
	case relGraph:
		if !validIdentifier(rel.table) || !validIdentifier(rel.edge) {
			return fmt.Errorf("surrealgoorm: relation %q requires table and edge tags", rel.fieldName)
		}
	}
	return nil
}

// structValue follows pointers down to a struct, reporting false on nil.
func structValue(v any) (reflect.Value, bool) {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, false
		}
		rv = rv.Elem()
	}
	return rv, rv.Kind() == reflect.Struct
}

// readField returns the value at index, or an invalid value when it sits
// behind a nil embedded pointer.
func readField(rv reflect.Value, index []int) reflect.Value {
	for i, x := range index {
		if i > 0 && rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				return reflect.Value{}
			}
			rv = rv.Elem()
		}
		rv = rv.Field(x)
	}
	return rv
}

// writeField is like readField but allocates nil embedded pointers.
func writeField(rv reflect.Value, index []int) reflect.Value {
	for i, x := range index {
		if i > 0 && rv.Kind() == reflect.Pointer {
			if rv.IsNil() {
				rv.Set(reflect.New(rv.Type().Elem()))
			}
			rv = rv.Elem()
		}
		rv = rv.Field(x)
	}
	return rv
}

// namedField looks up a tagged field of the struct behind v.
func namedField(v any, name string, write bool) reflect.Value {
	rv, ok := structValue(v)
	if !ok {
		return reflect.Value{}
	}
	fm := reflectMeta(rv.Type()).byName[name]
	if fm == nil || !fm.tagged {
		return reflect.Value{}
	}
	if write {
		return writeField(rv, fm.index)
	}
	return readField(rv, fm.index)
}

// fieldType returns the type of a field with any pointer removed.
func (meta *modelMeta) fieldType(name string) reflect.Type {
	fm := meta.byName[name]
	if fm == nil {
		return nil
	}
	if fm.typ.Kind() == reflect.Pointer {
		return fm.typ.Elem()
	}
	return fm.typ
}
