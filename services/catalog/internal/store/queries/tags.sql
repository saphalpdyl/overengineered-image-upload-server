-- name: ListTagsForImage :many
SELECT key, value FROM image_tags WHERE image_id = @image_id ORDER BY key;

-- name: ListTagsForImages :many
SELECT image_id, key, value FROM image_tags WHERE image_id = ANY(@image_ids::uuid[]);

-- name: UpsertTags :exec
INSERT INTO image_tags (image_id, key, value)
SELECT @image_id::uuid, unnest(@keys::text[]), unnest(@vals::text[])
ON CONFLICT (image_id, key) DO UPDATE SET value = EXCLUDED.value;

-- name: DeleteTags :exec
DELETE FROM image_tags WHERE image_id = @image_id AND key = ANY(@keys::text[]);
