package models

import "time"

type OfferStatus string

const (
	OfferPending   OfferStatus = "pending"
	OfferAccepted  OfferStatus = "accepted"
	OfferDeclined  OfferStatus = "declined"
	OfferExpired   OfferStatus = "expired"
	OfferCancelled OfferStatus = "cancelled"
)

// Offer is one dispatch attempt: a trip proposed to a single reserved driver.
type Offer struct {
	ID          int64       `json:"id"`
	TripID      int64       `json:"trip_id"`
	DriverID    int64       `json:"driver_id"`
	Status      OfferStatus `json:"status"`
	Fence       int64       `json:"fence"`
	ETASeconds  int64       `json:"eta_seconds"`
	DistanceM   int64       `json:"distance_m"`
	Score       float64     `json:"score"`
	ExpiresAt   time.Time   `json:"expires_at"`
	RespondedAt *time.Time  `json:"responded_at"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

func (Offer) TableName() string { return "trip_offers" }
