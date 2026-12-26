package surrealgoorm

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/surrealdb/surrealdb.go/pkg/models"
)

var (
	identifierRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	columnRe     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*|\[[0-9]+\]|\[\*\]|\.\*)*$`)
	operatorRe   = regexp.MustCompile(`^([A-Za-z]+( [A-Za-z]+)?|[=!?*<>@~+∋∌⊇⊃⊅⊉∈∉⊆⊂⊄⊈]{1,3}|@[0-9]+(,(AND|OR))?@|<\|[0-9A-Za-z, ]+\|>)$`)
)

// reserved lists the words SurrealDB 4 misreads when they start an expression.
// The literals are the dangerous ones: "WHERE none = 7" parses, but compares
// the literal instead of the field.
var reserved = map[string]bool{
	"none": true, "null": true, "true": true, "false": true,
	"alter": true, "begin": true, "break": true, "cancel": true, "commit": true,
	"continue": true, "create": true, "define": true, "delete": true,
	"explain": true, "for": true, "function": true, "if": true, "info": true,
	"insert": true, "let": true, "rand": true, "rebuild": true, "relate": true,
	"remove": true, "return": true, "select": true, "sleep": true,
	"throw": true, "update": true, "upsert": true,
}

// validIdentifier reports whether name is a plain SurrealDB identifier. Names
// are interpolated into queries (they cannot be bound as parameters), so
// everything else is rejected.
func validIdentifier(name string) bool {
	return identifierRe.MatchString(name)
}

// quoteColumn validates a field path such as "name", "address.city" or
// "tags[0]" and escapes a leading reserved word.
func quoteColumn(column string) (string, error) {
	if !columnRe.MatchString(column) {
		return "", fmt.Errorf("surrealgoorm: invalid column %q", column)
	}
	end := strings.IndexAny(column, ".[")
	if end < 0 {
		end = len(column)
	}
	if reserved[strings.ToLower(column[:end])] {
		return "`" + column[:end] + "`" + column[end:], nil
	}
	return column, nil
}

// parseRecordID parses the text form of a record id ("user:abc", "user:42",
// "user:⟨a-b⟩"). It is the inverse of models.RecordID.String for string and
// integer keys.
func parseRecordID(s string) (models.RecordID, bool) {
	table, key, ok := strings.Cut(s, ":")
	if !ok || key == "" || !validIdentifier(table) {
		return models.RecordID{}, false
	}
	for _, q := range [][2]string{{"⟨", "⟩"}, {"`", "`"}} {
		if inner, ok := strings.CutPrefix(key, q[0]); ok {
			if inner, ok = strings.CutSuffix(inner, q[1]); ok {
				inner = strings.NewReplacer(`\\`, `\`, `\`+q[1], q[1]).Replace(inner)
				return models.NewRecordID(table, inner), true
			}
		}
	}
	if n, err := strconv.ParseInt(key, 10, 64); err == nil && strconv.FormatInt(n, 10) == key {
		return models.NewRecordID(table, n), true
	}
	return models.NewRecordID(table, key), true
}

func toRecordID(table string, id any) models.RecordID {
	switch v := id.(type) {
	case models.RecordID:
		return v
	case *models.RecordID:
		if v != nil {
			return *v
		}
	case string:
		if rid, ok := parseRecordID(v); ok {
			return rid
		}
	}
	return models.NewRecordID(table, id)
}
