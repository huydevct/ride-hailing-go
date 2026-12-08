package models

import (
	"context"
	"time"

	"go.laravel.com/auth"
)

type Rider struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Phone     string    `json:"phone"`
	Rating    float64   `json:"rating" db:",default"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func CurrentRider(ctx context.Context) *Rider {
	return auth.User[Rider](ctx)
}
