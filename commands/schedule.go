package commands

import (
	"context"

	"go.laravel.com/schedule"
)

// Schedule is empty: periodic work runs as ticks in the workers
// (bootstrap/app.go), which need sub-minute intervals.
func Schedule(ctx context.Context, s *schedule.Schedule) {}
