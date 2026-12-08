package commands

import (
	"context"
	"flag"
	"fmt"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/simulator"
)

// ReportDispatch prints the dispatch SLIs from the trips table (ADR-005):
// time to assignment, offers per trip, and how trips ended.
type ReportDispatch struct {
	since time.Duration
}

func (*ReportDispatch) Name() string { return "report:dispatch" }
func (*ReportDispatch) Description() string {
	return "Report match latency and success rate from recent trips"
}

func (r *ReportDispatch) Flags(flags *flag.FlagSet) {
	flags.DurationVar(&r.since, "since", time.Hour, "How far back to look")
}

func (r *ReportDispatch) Run(ctx context.Context, c *console.Console) error {
	from := date.Now(ctx).Add(-r.since)

	latency, err := db.Select[float64](ctx, `SELECT extract(epoch FROM assigned_at - requested_at) FROM trips WHERE requested_at >= ? AND assigned_at IS NOT NULL`, from)
	if err != nil {
		return err
	}
	toOffer, err := db.Select[float64](ctx, `
		SELECT extract(epoch FROM min(o.created_at) - t.requested_at) FROM trips t JOIN trip_offers o ON o.trip_id = t.id
		WHERE t.requested_at >= ? GROUP BY t.id, t.requested_at`, from)
	if err != nil {
		return err
	}

	type outcome struct {
		Status string  `db:"status"`
		Reason *string `db:"cancel_reason"`
		Count  int     `db:"count"`
		Offers float64 `db:"offers"`
	}
	outcomes, err := db.Select[outcome](ctx, `
		SELECT status, cancel_reason, count(*) AS count, avg(offers_count)::float8 AS offers
		FROM trips WHERE requested_at >= ? GROUP BY status, cancel_reason ORDER BY count DESC`, from)
	if err != nil {
		return err
	}

	c.Line(fmt.Sprintf("trips requested in the last %s\n", r.since))
	c.Line(fmt.Sprintf("request → first offer:  %s", simulator.Summarize(durations(toOffer))))
	c.Line(fmt.Sprintf("request → assigned:     %s\n", simulator.Summarize(durations(latency))))
	for _, o := range outcomes {
		reason := ""
		if o.Reason != nil {
			reason = " (" + *o.Reason + ")"
		}
		c.Line(fmt.Sprintf("  %-16s %6d  avg %.2f offers%s", o.Status, o.Count, o.Offers, reason))
	}

	return nil
}

func durations(seconds []float64) []time.Duration {
	out := make([]time.Duration, len(seconds))
	for i, s := range seconds {
		out[i] = time.Duration(s * float64(time.Second))
	}

	return out
}
