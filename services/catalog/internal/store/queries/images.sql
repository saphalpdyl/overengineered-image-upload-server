-- name: InsertImage :one
INSERT INTO images (id, blob_digest, size_bytes, content_type, original_filename)
VALUES (@id, @blob_digest, @size_bytes, @content_type, @original_filename)
RETURNING *;

-- name: GetImage :one
SELECT * FROM images WHERE id = @id;

-- name: GetImageForUpdate :one
SELECT * FROM images WHERE id = @id FOR UPDATE;

-- name: TouchImage :one
UPDATE images SET updated_at = now() WHERE id = @id RETURNING *;

-- name: CompleteProcessing :one
UPDATE images
SET status           = @status,
    width            = sqlc.narg('width'),
    height           = sqlc.narg('height'),
    thumbnail_digest = sqlc.narg('thumbnail_digest'),
    processing_error = sqlc.narg('processing_error'),
    updated_at       = now()
WHERE id = @id
RETURNING *;

-- name: ListImages :many
-- tag_keys and tag_values are parallel arrays; every pair must match.
SELECT i.*
FROM images i
WHERE (sqlc.narg('blob_digest')::text IS NULL OR i.blob_digest = sqlc.narg('blob_digest')::text)
  AND (
        cardinality(@tag_keys::text[]) = 0
        OR (
            SELECT count(*)
            FROM image_tags t
            JOIN (SELECT unnest(@tag_keys::text[]) AS key, unnest(@tag_values::text[]) AS value) AS f
              ON t.key = f.key AND t.value = f.value
            WHERE t.image_id = i.id
        ) = cardinality(@tag_keys::text[])
  )
ORDER BY i.created_at DESC, i.id DESC
LIMIT @lim OFFSET @off;
