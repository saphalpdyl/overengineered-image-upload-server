-- +goose Up
-- EXIF metadata, filled in by the processor. NULL means the file does not
-- contain that information (or has not been processed yet; see status).
--
-- taken_at is `timestamp` (no zone) on purpose: EXIF records the camera's
-- wall-clock time without a zone, so storing it as timestamptz would
-- invent an instant. The offset is kept separately when the file has one.
ALTER TABLE images
    ADD COLUMN taken_at                    timestamp,
    ADD COLUMN taken_at_utc_offset_minutes integer
        CHECK (taken_at_utc_offset_minutes BETWEEN -840 AND 840),
    ADD COLUMN latitude                    double precision
        CHECK (latitude BETWEEN -90 AND 90),
    ADD COLUMN longitude                   double precision
        CHECK (longitude BETWEEN -180 AND 180),
    ADD CONSTRAINT images_offset_needs_time
        CHECK (taken_at_utc_offset_minutes IS NULL OR taken_at IS NOT NULL),
    ADD CONSTRAINT images_location_complete
        CHECK ((latitude IS NULL) = (longitude IS NULL));

CREATE INDEX images_taken_at_idx ON images (taken_at) WHERE taken_at IS NOT NULL;
CREATE INDEX images_location_idx ON images (latitude, longitude) WHERE latitude IS NOT NULL;

-- +goose Down
DROP INDEX images_location_idx;
DROP INDEX images_taken_at_idx;
ALTER TABLE images
    DROP CONSTRAINT images_location_complete,
    DROP CONSTRAINT images_offset_needs_time,
    DROP COLUMN longitude,
    DROP COLUMN latitude,
    DROP COLUMN taken_at_utc_offset_minutes,
    DROP COLUMN taken_at;
