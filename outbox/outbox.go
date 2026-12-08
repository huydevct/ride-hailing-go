// Package outbox implements the transactional outbox and the inbox (ADR-008).
//
// A state change and the event announcing it are written in one Postgres
// transaction. A relay, ticking in every queue worker, claims unpublished
// rows, pushes them to the queue and only then marks them published, so a
// crash can repeat an event but never lose one. Consumers dedupe repeats
// through the inbox table.
package outbox

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// Record writes an event. Call it with the transaction's ctx.
func Record(ctx context.Context, aggregateType string, aggregateID int64, eventType string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s payload: %w", eventType, err)
	}

	event := models.OutboxEvent{
		AggregateType: aggregateType,
		AggregateID:   aggregateID,
		Type:          eventType,
		Payload:       data,
		CreatedAt:     date.Now(ctx),
	}

	return model.Create(ctx, &event)
}

// ClaimFor is how long a relay owns the events it claimed. If it dies before
// marking them published, another relay picks them up after this.
const ClaimFor = 30 * time.Second

// Relay publishes up to batch unpublished events through deliver and returns
// how many it published. It works in three steps so that a crash can repeat
// an event but never lose one:
//
//  1. claim: in a short transaction, lock unclaimed rows with FOR UPDATE
//     SKIP LOCKED (concurrent relays get disjoint rows) and lease them;
//  2. deliver: push each event to the queue;
//  3. mark the delivered events published.
func Relay(ctx context.Context, batch int, deliver func(ctx context.Context, event models.OutboxEvent) error) (int, error) {
	events, err := claim(ctx, batch)
	if err != nil || len(events) == 0 {
		return 0, err
	}

	ids := make([]any, 0, len(events))
	for _, event := range events {
		if err := deliver(ctx, event); err != nil {
			err = fmt.Errorf("deliver event %d: %w", event.ID, err)

			return len(ids), errors.Join(err, markPublished(ctx, ids))
		}
		ids = append(ids, event.ID)
	}

	return len(ids), markPublished(ctx, ids)
}

func claim(ctx context.Context, batch int) ([]models.OutboxEvent, error) {
	return db.TransactionValue(ctx, func(ctx context.Context) ([]models.OutboxEvent, error) {
		now := date.Now(ctx)
		events, err := model.Query[models.OutboxEvent]().
			WhereNull("published_at").
			WhereGroup(func(q *model.Builder[models.OutboxEvent]) *model.Builder[models.OutboxEvent] {
				return q.WhereNull("claimed_until").OrWhereLt("claimed_until", now)
			}).
			OrderBy("id").
			Limit(batch).
			LockForUpdate().
			SkipLocked().
			Get(ctx)
		if err != nil || len(events) == 0 {
			return events, err
		}

		_, err = model.Query[models.OutboxEvent]().
			WhereIn("id", model.Keys(events)).
			Update(ctx, db.Values{"claimed_until": now.Add(ClaimFor)})

		return events, err
	})
}

func markPublished(ctx context.Context, ids []any) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := model.Query[models.OutboxEvent]().WhereIn("id", ids).Update(ctx, db.Values{"published_at": date.Now(ctx)})

	return err
}

// Once runs handle the first time consumer sees eventID, inside a transaction
// that also records the event in the inbox. A repeat delivery is skipped.
func Once(ctx context.Context, consumer string, eventID int64, handle func(ctx context.Context) error) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		inserted, err := db.Table("inbox_events").InsertOrIgnore(ctx, db.Values{
			"consumer":     consumer,
			"event_id":     eventID,
			"processed_at": date.Now(ctx),
		})
		if err != nil || inserted == 0 {
			return err
		}

		return handle(ctx)
	})
}
