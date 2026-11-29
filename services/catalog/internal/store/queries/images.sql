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

-- name: DeleteImage :execrows
-- Tags go with it (ON DELETE CASCADE). The blob lives in the blobstore's
-- database and is deliberately left alone.
DELETE FROM images WHERE id = @id;

-- name: CompleteProcessing :one
UPDATE images
SET status           = @status,
    width            = sqlc.narg('width'),
    height           = sqlc.narg('height'),
    thumbnail_digest = sqlc.narg('thumbnail_digest'),
    processing_error = sqlc.narg('processing_error'),
    taken_at         = sqlc.narg('taken_at'),
    taken_at_utc_offset_minutes = sqlc.narg('taken_at_utc_offset_minutes'),
    latitude         = sqlc.narg('latitude'),
    longitude        = sqlc.narg('longitude'),
    updated_at       = now()
WHERE id = @id
RETURNING *;

-- name: ListImages :many
-- tag_keys and tag_values are parallel arrays; every pair must match.
-- Every NULL filter is ignored. A bbox with min_lon > max_lon wraps
-- around the antimeridian.
SELECT i.*
FROM images i
WHERE (sqlc.narg('blob_digest')::text IS NULL OR i.blob_digest = sqlc.narg('blob_digest')::text)
  AND (sqlc.narg('taken_from')::timestamp IS NULL OR i.taken_at >= sqlc.narg('taken_from')::timestamp)
  AND (sqlc.narg('taken_before')::timestamp IS NULL OR i.taken_at < sqlc.narg('taken_before')::timestamp)
  AND (sqlc.narg('has_location')::boolean IS NULL OR (i.latitude IS NOT NULL) = sqlc.narg('has_location')::boolean)
  AND (
        sqlc.narg('min_lat')::double precision IS NULL
        OR (
            i.latitude BETWEEN sqlc.narg('min_lat')::double precision AND sqlc.narg('max_lat')::double precision
            AND CASE
                WHEN sqlc.narg('min_lon')::double precision <= sqlc.narg('max_lon')::double precision
                    THEN i.longitude BETWEEN sqlc.narg('min_lon')::double precision AND sqlc.narg('max_lon')::double precision
                ELSE i.longitude >= sqlc.narg('min_lon')::double precision OR i.longitude <= sqlc.narg('max_lon')::double precision
            END
        )
  )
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
