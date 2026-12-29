CREATE TABLE events (
    snapshot_id  uuid PRIMARY KEY, -- one event per snapshot, which makes redelivery safe
    device_id    text        NOT NULL,
    type         text        NOT NULL CHECK (type IN ('person_detected', 'no_person')),
    person_count integer     NOT NULL,
    detections   jsonb       NOT NULL,
    uploaded_at  timestamptz NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX events_device_uploaded ON events (device_id, uploaded_at DESC);
