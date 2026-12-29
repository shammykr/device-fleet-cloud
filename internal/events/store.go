// Package events reads the detection events the worker writes to Postgres.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Event is the detection result for one snapshot.
type Event struct {
	SnapshotID  string          `json:"snapshot_id"`
	DeviceID    string          `json:"device_id"`
	Type        string          `json:"type"`
	PersonCount int             `json:"person_count"`
	Detections  json.RawMessage `json:"detections"`
	UploadedAt  time.Time       `json:"uploaded_at"`
	ProcessedAt time.Time       `json:"processed_at"`
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// List returns a device's most recent events, newest first.
func (s *Store) List(ctx context.Context, deviceID string, limit int) ([]Event, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT snapshot_id::text, device_id, type, person_count, detections, uploaded_at, processed_at
		FROM events
		WHERE device_id = $1
		ORDER BY uploaded_at DESC
		LIMIT $2`, deviceID, limit)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	return list, nil
}
