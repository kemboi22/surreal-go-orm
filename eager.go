package surrealgoorm

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/surrealdb/surrealdb.go/pkg/models"
)

func (m Model[T]) eagerLoad(ctx context.Context, parents []T) error {
	if len(parents) == 0 || len(m.state.with) == 0 {
		return nil
	}
	values := make([]reflect.Value, len(parents))
	for i := range parents {
		values[i] = reflect.ValueOf(&parents[i]).Elem()
	}
	return loadRelations(ctx, m.client, m.table, values, m.state.with, m.state.nested)
}

// loadRelations fills the given relations on parents, which must be
// addressable structs of one type. It issues one query per relation, however
// many parents there are.
func loadRelations(ctx context.Context, client any, table string, parents []reflect.Value, rels []*relationMeta, nested map[string][]string) error {
	for _, rel := range rels {
		var err error
		switch rel.kind {
		case relFetch:
			// SurrealDB already expanded the links into the parent rows.
		case relHasMany, relHasOne:
			err = loadHasMany(ctx, client, table, parents, rel, nested[rel.fieldName])
		case relBelongsTo:
			err = loadBelongsTo(ctx, client, parents, rel, nested[rel.fieldName])
		case relGraph:
			err = loadGraph(ctx, client, table, parents, rel, nested[rel.fieldName])
		default:
			err = fmt.Errorf("unsupported relation kind")
		}
		if err != nil {
			return fmt.Errorf("surrealgoorm: loading relation %q: %w", rel.fieldName, err)
		}
	}
	return nil
}

// loadNested resolves dotted paths such as "Comments.Author" on children.
func loadNested(ctx context.Context, client any, table string, children []reflect.Value, elem reflect.Type, paths []string) error {
	if len(children) == 0 || len(paths) == 0 {
		return nil
	}
	meta := reflectMeta(elem)
	var rels []*relationMeta
	seen := map[*relationMeta]bool{}
	nested := map[string][]string{}
	for _, path := range paths {
		name, rest, _ := strings.Cut(path, ".")
		rel, err := meta.relationByName(name)
		if err != nil {
			return err
		}
		if !seen[rel] {
			seen[rel] = true
			rels = append(rels, rel)
		}
		if rest != "" {
			nested[rel.fieldName] = append(nested[rel.fieldName], rest)
		}
	}
	return loadRelations(ctx, client, table, children, rels, nested)
}

// parentIDs returns the distinct record ids of parents and each parent's key.
func parentIDs(table string, parents []reflect.Value) (ids []models.RecordID, keys []string) {
	keys = make([]string, len(parents))
	seen := make(map[string]bool, len(parents))
	for i, p := range parents {
		id, ok := getID(p.Addr().Interface())
		if !ok {
			continue
		}
		rid := toRecordID(table, id)
		keys[i] = rid.String()
		if !seen[keys[i]] {
			seen[keys[i]] = true
			ids = append(ids, rid)
		}
	}
	return ids, keys
}

func loadHasMany(ctx context.Context, client any, table string, parents []reflect.Value, rel *relationMeta, nested []string) error {
	ids, keys := parentIDs(table, parents)
	if len(ids) == 0 {
		return nil
	}
	fk, err := quoteColumn(rel.fk)
	if err != nil {
		return err
	}
	values := make([]any, 0, len(ids)*2)
	for _, id := range ids {
		values = appendKeyForms(values, id)
	}
	children, records, err := queryRelated(ctx, client, rel, fk, values)
	if err != nil {
		return err
	}
	if err := loadNested(ctx, client, rel.table, children, rel.elemType, nested); err != nil {
		return err
	}
	grouped := make(map[string][]reflect.Value, len(ids))
	for i, rec := range records {
		key := idKey(rec[rel.fk])
		grouped[key] = append(grouped[key], children[i])
	}
	return assignRelation(parents, keys, rel, grouped)
}

func loadBelongsTo(ctx context.Context, client any, parents []reflect.Value, rel *relationMeta, nested []string) error {
	keys := make([]string, len(parents))
	seen := make(map[string]bool, len(parents))
	var ids []any
	for i, p := range parents {
		fk, ok := fieldValue(p.Addr().Interface(), rel.fk)
		if !ok {
			continue
		}
		rid := toRecordID(rel.table, fk)
		keys[i] = rid.String()
		if !seen[keys[i]] {
			seen[keys[i]] = true
			ids = append(ids, rid)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	owners, records, err := queryRelated(ctx, client, rel, "id", ids)
	if err != nil {
		return err
	}
	if err := loadNested(ctx, client, rel.table, owners, rel.elemType, nested); err != nil {
		return err
	}
	byID := make(map[string][]reflect.Value, len(owners))
	for i, rec := range records {
		byID[idKey(rec["id"])] = owners[i : i+1]
	}
	return assignRelation(parents, keys, rel, byID)
}

func loadGraph(ctx context.Context, client any, table string, parents []reflect.Value, rel *relationMeta, nested []string) error {
	ids, keys := parentIDs(table, parents)
	if len(ids) == 0 {
		return nil
	}
	arrow := "->"
	if rel.inbound {
		arrow = "<-"
	}
	target := rel.table
	if reflectMeta(rel.elemType).softDelete {
		target = "(" + rel.table + " WHERE deleted_at IS NONE)"
	}
	sql := "SELECT id, " + arrow + rel.edge + arrow + target + ".* AS _rel FROM $ids"
	res, err := runQuery(ctx, client, sql, map[string]any{"ids": ids})
	if err != nil || len(res) == 0 {
		return err
	}
	grouped := make(map[string][]reflect.Value, len(ids))
	var all []reflect.Value
	for _, row := range res[0].Result {
		items, _ := row["_rel"].([]any)
		key := idKey(row["id"])
		for _, item := range items {
			rec, ok := item.(map[string]any)
			if !ok {
				continue // dangling edge
			}
			child, err := mapToRelated(rel.elemType, rec)
			if err != nil {
				return err
			}
			grouped[key] = append(grouped[key], child)
			all = append(all, child)
		}
	}
	if err := loadNested(ctx, client, rel.table, all, rel.elemType, nested); err != nil {
		return err
	}
	return assignRelation(parents, keys, rel, grouped)
}

func assignRelation(parents []reflect.Value, keys []string, rel *relationMeta, grouped map[string][]reflect.Value) error {
	for i, p := range parents {
		if keys[i] == "" {
			continue
		}
		if err := setRelationField(p.Addr().Interface(), rel, grouped[keys[i]]); err != nil {
			return err
		}
	}
	return nil
}

// queryRelated loads the related records whose column is one of keys, hiding
// soft-deleted ones. It returns the hydrated structs alongside the raw rows.
func queryRelated(ctx context.Context, client any, rel *relationMeta, column string, keys []any) ([]reflect.Value, []map[string]any, error) {
	sql := "SELECT * FROM " + rel.table + " WHERE " + column + " IN $keys"
	if reflectMeta(rel.elemType).softDelete {
		sql += " AND deleted_at IS NONE"
	}
	res, err := runQuery(ctx, client, sql, map[string]any{"keys": keys})
	if err != nil || len(res) == 0 {
		return nil, nil, err
	}
	records := res[0].Result
	items := make([]reflect.Value, len(records))
	for i, rec := range records {
		if items[i], err = mapToRelated(rel.elemType, rec); err != nil {
			return nil, nil, err
		}
	}
	return items, records, nil
}

// appendKeyForms adds both representations of a foreign key, so relations work
// whether the column stores a record link or its text form.
func appendKeyForms(keys []any, id models.RecordID) []any {
	return append(keys, id, id.String())
}

func mapToRelated(elemType reflect.Type, rec map[string]any) (reflect.Value, error) {
	ptr := reflect.New(elemType)
	if err := mapToStruct(rec, ptr.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return ptr.Elem(), nil
}

func setRelationField(parent any, rel *relationMeta, items []reflect.Value) error {
	rv, ok := structValue(parent)
	if !ok {
		return fmt.Errorf("surrealgoorm: nil parent when setting relation %q", rel.fieldName)
	}
	fv := writeField(rv, rel.index)
	if !fv.CanSet() {
		return fmt.Errorf("surrealgoorm: cannot set relation field %q", rel.fieldName)
	}
	if rel.fieldType.Kind() == reflect.Slice {
		slice := reflect.MakeSlice(rel.fieldType, len(items), len(items))
		for i, item := range items {
			slice.Index(i).Set(coerceRelatedValue(rel.fieldType.Elem(), item))
		}
		fv.Set(slice)
		return nil
	}
	if len(items) == 0 {
		fv.SetZero()
		return nil
	}
	fv.Set(coerceRelatedValue(rel.fieldType, items[0]))
	return nil
}

// coerceRelatedValue adapts a struct value to a T or *T destination.
func coerceRelatedValue(dst reflect.Type, item reflect.Value) reflect.Value {
	if dst.Kind() != reflect.Pointer {
		return item
	}
	ptr := reflect.New(dst.Elem())
	ptr.Elem().Set(item)
	return ptr
}

func idKey(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case models.RecordID:
		return t.String()
	case *models.RecordID:
		if t == nil {
			return ""
		}
		return t.String()
	default:
		return fmt.Sprint(t)
	}
}
