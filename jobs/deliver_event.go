package jobs

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/queue"

	"app/dispatch"
	"app/models"
	"app/outbox"
	"app/rides"
)

// DeliverEvent carries one outbox event to its consumers: it queues the next
// dispatch round and pushes realtime updates to riders and drivers. The inbox
// makes a repeated delivery a no-op (ADR-008).
type DeliverEvent struct {
	EventID     int64          `json:"event_id"`
	Type        string         `json:"type"`
	AggregateID int64          `json:"aggregate_id"`
	Payload     jsontext.Value `json:"payload"`
}

func (DeliverEvent) JobName() string { return "events.deliver" }

func (DeliverEvent) JobOptions() queue.Options {
	return queue.Options{Tries: 5, Backoff: []time.Duration{time.Second, 5 * time.Second}}
}

// Deliver is the relay's hook: it turns an outbox row into a queued job.
func Deliver(ctx context.Context, event models.OutboxEvent) error {
	_, err := queue.Dispatch(ctx, DeliverEvent{
		EventID:     event.ID,
		Type:        event.Type,
		AggregateID: event.AggregateID,
		Payload:     jsontext.Value(event.Payload),
	})

	return err
}

func (j DeliverEvent) Handle(ctx context.Context) error {
	return outbox.Once(ctx, "delivery", j.EventID, func(ctx context.Context) error {
		switch {
		case strings.HasPrefix(j.Type, "trip."):
			return j.tripChanged(ctx)
		case j.Type == "offer.created":
			return j.offerMade(ctx)
		case strings.HasPrefix(j.Type, "offer."):
			return j.offerAnswered(ctx)
		}

		return nil
	})
}

func (j DeliverEvent) tripChanged(ctx context.Context) error {
	var change rides.TripChanged
	if err := json.Unmarshal(j.Payload, &change); err != nil {
		return queue.Fail(fmt.Errorf("decode %s: %w", j.Type, err))
	}

	needsDriver := change.To == models.TripRequested ||
		(change.To == models.TripMatching && change.From != models.TripRequested)
	if needsDriver {
		if _, err := queue.Dispatch(ctx, dispatch.MatchTrip{TripID: change.TripID}); err != nil {
			return err
		}
	}

	// This job is already the asynchronous consumer, so it publishes directly
	// rather than queueing one more job per message. Clients order updates by
	// version and drop older ones, since workers may deliver two events of one
	// trip out of order...
	if err := broadcast.SendNow(ctx, TripChannel(change.TripID), "trip.updated", change); err != nil {
		return err
	}
	if change.DriverID != nil {
		return broadcast.SendNow(ctx, DriverChannel(*change.DriverID), "trip.updated", change)
	}

	return nil
}

func (j DeliverEvent) offerMade(ctx context.Context) error {
	var offer dispatch.OfferMade
	if err := json.Unmarshal(j.Payload, &offer); err != nil {
		return queue.Fail(fmt.Errorf("decode %s: %w", j.Type, err))
	}

	return broadcast.SendNow(ctx, DriverChannel(offer.DriverID), "offer.created", offer)
}

func (j DeliverEvent) offerAnswered(ctx context.Context) error {
	var answered dispatch.OfferAnswered
	if err := json.Unmarshal(j.Payload, &answered); err != nil {
		return queue.Fail(fmt.Errorf("decode %s: %w", j.Type, err))
	}

	if _, err := queue.Dispatch(ctx, dispatch.MatchTrip{TripID: answered.TripID}); err != nil {
		return err
	}

	return broadcast.SendNow(ctx, DriverChannel(answered.DriverID), "offer.closed", answered)
}

// TripChannel is where a trip's rider (and driver) hear about it.
func TripChannel(tripID int64) broadcast.Channel {
	return broadcast.Private(fmt.Sprintf("trips.%d", tripID))
}

// DriverChannel is where a driver receives offers.
func DriverChannel(driverID int64) broadcast.Channel {
	return broadcast.Private(fmt.Sprintf("drivers.%d", driverID))
}
