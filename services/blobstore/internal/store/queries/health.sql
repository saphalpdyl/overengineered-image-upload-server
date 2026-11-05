-- name: Ping :one
-- Used by readiness checks. Add real queries alongside this file and run
-- `make sqlc-gen`.
SELECT 1::int AS ok;
