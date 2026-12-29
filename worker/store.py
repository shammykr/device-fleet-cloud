"""Postgres storage for detection events."""

import psycopg
from psycopg.types.json import Jsonb


class EventStore:
    def __init__(self, url: str):
        self._conn = psycopg.connect(url, autocommit=True)

    def exists(self, snapshot_id: str) -> bool:
        row = self._conn.execute(
            "SELECT 1 FROM events WHERE snapshot_id = %s", (snapshot_id,)
        ).fetchone()
        return row is not None

    def add(self, job: dict, detections: list[dict]) -> bool:
        """Insert the event. Returns False if this snapshot already has one.

        The primary key on snapshot_id decides, so two workers handling the same
        message at the same time still produce a single event.
        """
        cur = self._conn.execute(
            """
            INSERT INTO events (snapshot_id, device_id, type, person_count, detections, uploaded_at)
            VALUES (%s, %s, %s, %s, %s, %s)
            ON CONFLICT (snapshot_id) DO NOTHING
            """,
            (
                job["snapshot_id"],
                job["device_id"],
                "person_detected" if detections else "no_person",
                len(detections),
                Jsonb(detections),
                job["uploaded_at"],
            ),
        )
        return cur.rowcount == 1
