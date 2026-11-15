-- +goose Up
-- One row per unique content. The digest is the identity.
CREATE TABLE blobs (
    digest       text        PRIMARY KEY,
    size_bytes   bigint      NOT NULL,
    content_type text        NOT NULL,
    object_key   text        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE blobs;
