package store

import (
	"context"
	"database/sql"
	"sync"
)

// queueReader prepares only the fixed sqlc scheduler reads on the reader
// pool. Each call still sees current rows. The pool owns the statements and
// closes them with its connections. Never share these with a transaction.
type queueReader struct {
	*sql.DB
	statements sync.Map // generated query text -> *sql.Stmt
}

func (r *queueReader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	cached, ok := r.statements.Load(query)
	if !ok {
		stmt, err := r.PrepareContext(ctx, query)
		if err != nil {
			return nil, err
		}
		// Do not hold a cache lock while waiting for a reader connection.
		var loaded bool
		cached, loaded = r.statements.LoadOrStore(query, stmt)
		if loaded {
			_ = stmt.Close()
		}
	}
	return cached.(*sql.Stmt).QueryContext(ctx, args...)
}
