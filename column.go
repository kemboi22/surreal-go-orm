package surrealgoorm

type Column struct {
	Name         string
	Type         string
	IsUnique     bool
	DefaultValue any
	Optional     bool

	indexed     bool
	defaultExpr string
	assert      string
	readOnly    bool
}

// Unique adds a unique index on the column.
func (c *Column) Unique() *Column {
	c.IsUnique = true
	return c
}

// Index adds a plain index on the column.
func (c *Column) Index() *Column {
	c.indexed = true
	return c
}

// Default sets a literal default value.
func (c *Column) Default(v any) *Column {
	c.DefaultValue = v
	return c
}

// DefaultRaw sets a SurrealQL expression as the default, e.g. "time::now()".
func (c *Column) DefaultRaw(expr string) *Column {
	c.defaultExpr = expr
	return c
}

// Nullable allows the column to be left out.
func (c *Column) Nullable() *Column {
	c.Optional = true
	return c
}

// Assert adds a validation expression; $value is the incoming value.
//
//	t.String("email").Assert("string::is_email($value)")
func (c *Column) Assert(expr string) *Column {
	c.assert = expr
	return c
}

// ReadOnly prevents the column from changing after creation.
func (c *Column) ReadOnly() *Column {
	c.readOnly = true
	return c
}
