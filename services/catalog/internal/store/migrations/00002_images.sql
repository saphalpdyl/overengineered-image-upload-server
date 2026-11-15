-- +goose Up
CREATE TYPE processing_status AS ENUM ('pending', 'ready', 'failed');

-- An image record is the API resource. It points at a blob in the blobstore
-- service (separate database, so no foreign key). Many records may point at
-- the same blob.
CREATE TABLE images (
    id                uuid              PRIMARY KEY,
    blob_digest       text              NOT NULL,
    size_bytes        bigint            NOT NULL,
    content_type      text              NOT NULL,
    original_filename text              NOT NULL DEFAULT '',
    status            processing_status NOT NULL DEFAULT 'pending',
    width             integer,
    height            integer,
    thumbnail_digest  text,
    processing_error  text,
    created_at        timestamptz       NOT NULL DEFAULT now(),
    updated_at        timestamptz       NOT NULL DEFAULT now()
);

CREATE INDEX images_blob_digest_idx ON images (blob_digest);
CREATE INDEX images_created_at_idx  ON images (created_at DESC, id DESC);

-- Tags belong to a record, not to the blob it references.
CREATE TABLE image_tags (
    image_id uuid NOT NULL REFERENCES images (id) ON DELETE CASCADE,
    key      text NOT NULL,
    value    text NOT NULL,
    PRIMARY KEY (image_id, key)
);

CREATE INDEX image_tags_key_value_idx ON image_tags (key, value);

-- +goose Down
DROP TABLE image_tags;
DROP TABLE images;
DROP TYPE processing_status;
