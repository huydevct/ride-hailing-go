package models

import (
	"context"
	"time"

	"go.laravel.com/auth"
)

type Driver struct {
	ID             int64     `json:"id"`
	Name           string    `json:"name"`
	Phone          string    `json:"phone"`
	VehiclePlate   string    `json:"vehicle_plate"`
	VehicleType    string    `json:"vehicle_type" db:",default"`
	Rating         float64   `json:"rating" db:",default"`
	OffersReceived int64     `json:"offers_received" db:",default"`
	OffersAccepted int64     `json:"offers_accepted" db:",default"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// AcceptanceRate smooths the ratio with a prior of 8/10 so new drivers aren't punished for one decline...
func (d Driver) AcceptanceRate() float64 {
	return float64(d.OffersAccepted+8) / float64(d.OffersReceived+10)
}

func CurrentDriver(ctx context.Context) *Driver {
	return auth.User[Driver](ctx)
}
