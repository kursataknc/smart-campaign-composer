package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Catalog lists the distinct values stored for the string fields the segment
// DSL compares exactly. It has the same fields as segment.Catalog, so callers
// convert with segment.Catalog(c); store cannot import segment because
// segment's in-package tests import store.
type Catalog struct {
	Cities, Languages, Categories []string
}

// LoadCatalog reads the distinct city, language and cart-event category
// values, sorted. The queries are fixed text; nothing is interpolated.
func LoadCatalog(ctx context.Context, pool *pgxpool.Pool) (Catalog, error) {
	var c Catalog
	for _, q := range []struct {
		dst *[]string
		sql string
	}{
		{&c.Cities, `SELECT DISTINCT city FROM users ORDER BY city`},
		{&c.Languages, `SELECT DISTINCT language FROM users ORDER BY language`},
		{&c.Categories, `SELECT DISTINCT category FROM cart_events ORDER BY category`},
	} {
		rows, err := pool.Query(ctx, q.sql)
		if err != nil {
			return Catalog{}, fmt.Errorf("store: load catalog: %w", err)
		}
		vals, err := scanStrings(rows)
		if err != nil {
			return Catalog{}, fmt.Errorf("store: load catalog: %w", err)
		}
		*q.dst = vals
	}
	return c, nil
}

func scanStrings(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close()
}) ([]string, error) {
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
