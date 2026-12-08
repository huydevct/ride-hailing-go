// Package pricing quotes fares: ETA v1 (ADR-010) and surge per H3 cell (ADR-009).
package pricing

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/redis"

	"app/services"
	"app/support/geo"
)

// ErrQuoteNotFound reports a quote that expired or never existed.
var ErrQuoteNotFound = errors.New("pricing: quote not found or expired")

type Quote struct {
	ID         string    `json:"id"`
	RiderID    int64     `json:"rider_id"`
	Pickup     geo.Point `json:"pickup"`
	Dropoff    geo.Point `json:"dropoff"`
	PickupCell string    `json:"pickup_cell"`
	DistanceM  int64     `json:"distance_m"`
	DurationS  int64     `json:"duration_s"`
	Surge      float64   `json:"surge"`
	Fare       int64     `json:"fare"`
	Currency   string    `json:"currency"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// NewQuote prices a ride and keeps the quote for a few minutes, so the rider
// pays what they were shown even if surge moves before they confirm.
func NewQuote(ctx context.Context, riderID int64, pickup, dropoff geo.Point) (Quote, error) {
	cfg := services.From(ctx).Pricing

	cell, err := geo.Cell(pickup, cfg.H3Resolution)
	if err != nil {
		return Quote{}, err
	}
	surge, err := SurgeAt(ctx, cell)
	if err != nil {
		return Quote{}, err
	}

	km := geo.RoadKm(pickup, dropoff)
	seconds := geo.ETASeconds(pickup, dropoff)
	quote := Quote{
		ID:         uuid.NewString(),
		RiderID:    riderID,
		Pickup:     pickup,
		Dropoff:    dropoff,
		PickupCell: cell,
		DistanceM:  int64(math.Round(km * 1000)),
		DurationS:  int64(seconds),
		Surge:      surge,
		Fare:       Fare(cfg, km, float64(seconds)/60, surge),
		Currency:   "VND",
		ExpiresAt:  date.Now(ctx).Add(cfg.QuoteTTL),
	}

	data, err := json.Marshal(quote)
	if err != nil {
		return Quote{}, err
	}
	if err := redis.From(ctx).Set(ctx, quoteKey(ctx, quote.ID), data, cfg.QuoteTTL).Err(); err != nil {
		return Quote{}, fmt.Errorf("store quote: %w", err)
	}

	return quote, nil
}

// FindQuote returns a rider's unexpired quote.
func FindQuote(ctx context.Context, id string, riderID int64) (Quote, error) {
	data, err := redis.From(ctx).Get(ctx, quoteKey(ctx, id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return Quote{}, ErrQuoteNotFound
	}
	if err != nil {
		return Quote{}, err
	}

	var quote Quote
	if err := json.Unmarshal(data, &quote); err != nil {
		return Quote{}, err
	}
	if quote.RiderID != riderID {
		return Quote{}, ErrQuoteNotFound
	}

	return quote, nil
}

// Fare is base + distance + time, times surge, never below the minimum,
// rounded up to the nearest 1,000 VND.
func Fare(cfg services.Pricing, km, minutes, surge float64) int64 {
	raw := float64(cfg.BaseFare) + km*float64(cfg.PerKm) + minutes*float64(cfg.PerMinute)
	fare := max(raw*surge, float64(cfg.MinimumFare))

	return int64(math.Ceil(fare/1000) * 1000)
}

func quoteKey(ctx context.Context, id string) string {
	return prefix(ctx) + ":quote:" + id
}

func prefix(ctx context.Context) string {
	return fmt.Sprintf("rh:{%s}", services.From(ctx).City)
}
