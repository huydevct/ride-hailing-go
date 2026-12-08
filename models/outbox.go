package models

import (
	"encoding/json"
	"time"
)

// OutboxEvent is written in the same transaction as the state change it announces (ADR-008).
type OutboxEvent struct {
	ID            int64           `json:"id"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   int64           `json:"aggregate_id"`
	Type          string          `json:"type"`
	Payload       json.RawMessage `json:"payload"`
	CreatedAt     time.Time       `json:"created_at"`
	ClaimedUntil  *time.Time      `json:"claimed_until"`
	PublishedAt   *time.Time      `json:"published_at"`
}

type IdempotencyKey struct {
	ID          int64     `json:"id"`
	RiderID     int64     `json:"rider_id"`
	Key         string    `json:"key"`
	RequestHash string    `json:"request_hash"`
	TripID      int64     `json:"trip_id"`
	CreatedAt   time.Time `json:"created_at"`
}
