package store

import (
	"context"
	"database/sql"
	"sync"
)

// preparedReader caches a bounded set of fixed sqlc reads on the reader
// pool. Each call still sees current rows. The pool owns the statements and
// closes them with its connections. Never share these with a transaction.
type preparedReader struct {
	*sql.DB
	statements sync.Map // generated query text -> *sql.Stmt
}

func (r *preparedReader) statement(ctx context.Context, query string) (*sql.Stmt, error) {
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
	return cached.(*sql.Stmt), nil
}

func (r *preparedReader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	stmt, err := r.statement(ctx, query)
	if err != nil {
		return nil, err
	}
	return stmt.QueryContext(ctx, args...)
}

func (r *preparedReader) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	stmt, err := r.statement(ctx, query)
	if err != nil {
		// sqlc expects Scan to report errors. Let database/sql construct
		// the Row on the ordinary read path if preparation failed.
		return r.DB.QueryRowContext(ctx, query, args...)
	}
	return stmt.QueryRowContext(ctx, args...)
}
