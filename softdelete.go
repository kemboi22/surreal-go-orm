package surrealgoorm

// WithTrashed includes soft-deleted records in the query.
func (m Model[T]) WithTrashed() *Model[T] {
	c := m.clone()
	c.state.trash = trashWith
	return c
}

// OnlyTrashed limits the query to soft-deleted records.
func (m Model[T]) OnlyTrashed() *Model[T] {
	c := m.clone()
	c.state.trash = trashOnly
	return c
}
