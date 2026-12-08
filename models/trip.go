package models

import (
	"slices"
	"time"
)

type TripStatus string

const (
	TripRequested      TripStatus = "requested"
	TripMatching       TripStatus = "matching"
	TripDriverAssigned TripStatus = "driver_assigned"
	TripDriverArrived  TripStatus = "driver_arrived"
	TripInProgress     TripStatus = "in_progress"
	TripCompleted      TripStatus = "completed"
	TripCancelled      TripStatus = "cancelled"
)

// tripTransitions is the trip state machine (ADR-007). A driver cancelling
// before pickup sends the trip back to matching rather than ending it...
var tripTransitions = map[TripStatus][]TripStatus{
	TripRequested:      {TripMatching, TripCancelled},
	TripMatching:       {TripDriverAssigned, TripCancelled},
	TripDriverAssigned: {TripDriverArrived, TripMatching, TripCancelled},
	TripDriverArrived:  {TripInProgress, TripMatching, TripCancelled},
	TripInProgress:     {TripCompleted},
}

func (s TripStatus) CanBecome(next TripStatus) bool {
	return slices.Contains(tripTransitions[s], next)
}

func (s TripStatus) IsFinal() bool {
	return s == TripCompleted || s == TripCancelled
}

// HasDriver reports whether a driver is attached to the trip in this state.
func (s TripStatus) HasDriver() bool {
	return s == TripDriverAssigned || s == TripDriverArrived || s == TripInProgress
}

type HoldStatus string

const (
	HoldHeld     HoldStatus = "held"
	HoldReleased HoldStatus = "released"
	HoldCaptured HoldStatus = "captured"
)

type Trip struct {
	ID       int64      `json:"id"`
	RiderID  int64      `json:"rider_id"`
	DriverID *int64     `json:"driver_id"`
	City     string     `json:"city"`
	Status   TripStatus `json:"status"`
	Version  int64      `json:"version" db:",default"`

	PickupLat   float64 `json:"pickup_lat"`
	PickupLng   float64 `json:"pickup_lng"`
	DropoffLat  float64 `json:"dropoff_lat"`
	DropoffLng  float64 `json:"dropoff_lng"`
	PickupCell  string  `json:"pickup_cell"`
	DistanceM   int64   `json:"distance_m"`
	DurationS   int64   `json:"duration_s"`
	Surge       float64 `json:"surge"`
	Fare        int64   `json:"fare"`
	Currency    string  `json:"currency" db:",default"`
	OffersCount int64   `json:"offers_count" db:",default"`

	HoldStatus      HoldStatus `json:"hold_status"`
	CancellationFee int64      `json:"cancellation_fee" db:",default"`
	CancelledBy     *string    `json:"cancelled_by"`
	CancelReason    *string    `json:"cancel_reason"`

	RequestedAt time.Time  `json:"requested_at"`
	AssignedAt  *time.Time `json:"assigned_at"`
	ArrivedAt   *time.Time `json:"arrived_at"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
	CancelledAt *time.Time `json:"cancelled_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type TripEvent struct {
	ID         int64     `json:"id"`
	TripID     int64     `json:"trip_id"`
	FromStatus *string   `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	Actor      string    `json:"actor"`
	Note       *string   `json:"note"`
	CreatedAt  time.Time `json:"created_at"`
}
