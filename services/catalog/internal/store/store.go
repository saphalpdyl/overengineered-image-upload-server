// Package store holds the service's schema (migrations/), SQL (queries/) and
// the sqlc-generated data access code (sqlcdb/, via `make sqlc-gen`).
package store

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS
