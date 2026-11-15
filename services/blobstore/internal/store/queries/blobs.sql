-- name: InsertBlob :one
-- Returns no row if the digest already exists.
INSERT INTO blobs (digest, size_bytes, content_type, object_key)
VALUES (@digest, @size_bytes, @content_type, @object_key)
ON CONFLICT (digest) DO NOTHING
RETURNING *;

-- name: GetBlob :one
SELECT * FROM blobs WHERE digest = @digest;
