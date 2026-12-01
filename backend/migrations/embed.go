// Package migrations embeds the SQL migration files.
package migrations

import "embed"

// FS holds the NNNN_name.sql files applied by store.Migrate.
//
//go:embed *.sql
var FS embed.FS
