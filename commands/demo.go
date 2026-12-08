package commands

import (
	"context"
	"flag"
	"fmt"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/model"

	"app/database/factories"
	"app/identity"
	"app/models"
	"app/simulator"
	"app/support/geo"
)

// Demo plays the README scenario against a running server and worker: one
// rider, three drivers; the nearest declines, the second accepts and drives
// the trip to completion.
type Demo struct {
	url string
}

func (*Demo) Name() string        { return "demo" }
func (*Demo) Description() string { return "Play a rider and three drivers against the running system" }

func (d *Demo) Flags(flags *flag.FlagSet) {
	flags.StringVar(&d.url, "url", "http://127.0.0.1:8090", "Base URL of the running server")
}

func (d *Demo) Run(ctx context.Context, c *console.Console) error {
	start := time.Now()
	say := func(format string, args ...any) {
		c.Line(fmt.Sprintf("[%6.2fs] ", time.Since(start).Seconds()) + fmt.Sprintf(format, args...))
	}

	pickup := geo.Point{Lat: 21.0285, Lng: 105.8542}
	dropoff := geo.Point{Lat: 21.0368, Lng: 105.8349}

	rider, err := factories.Rider.Create(ctx)
	if err != nil {
		return err
	}
	riderApp, err := app(ctx, d.url, identity.RoleRider, rider.ID)
	if err != nil {
		return err
	}

	drivers := make([]simulator.DriverApp, 3)
	for i, meters := range []float64{150, 400, 900} {
		driver, err := factories.Driver.Create(ctx)
		if err != nil {
			return err
		}
		api, err := app(ctx, d.url, identity.RoleDriver, driver.ID)
		if err != nil {
			return err
		}
		drivers[i] = simulator.DriverApp{API: api}

		at := geo.Point{Lat: pickup.Lat + meters/111_200, Lng: pickup.Lng}
		if err := drivers[i].GoOnline(ctx); err != nil {
			return err
		}
		if err := drivers[i].Do(ctx, "POST", "/api/v1/driver/locations", map[string]any{"lat": at.Lat, "lng": at.Lng, "heading": 180}, nil); err != nil {
			return err
		}
		say("driver %d (#%d) online %.0f m north of the pickup", i+1, driver.ID, meters)
	}

	r := simulator.RiderApp{API: riderApp}
	quote, err := r.Quote(ctx, pickup, dropoff)
	if err != nil {
		return err
	}
	say("rider #%d quoted %d VND (surge ×%.1f)", rider.ID, quote.Fare, quote.Surge)

	trip, err := r.Request(ctx, quote.ID, fmt.Sprintf("demo-%d", time.Now().UnixNano()))
	if err != nil {
		return err
	}
	requested := time.Now()
	say("trip #%d requested", trip.ID)

	offer, err := waitForOffer(ctx, drivers[0])
	if err != nil {
		return err
	}
	say("driver 1 got offer #%d after %s, declines", offer.ID, time.Since(requested).Round(time.Millisecond))
	if err := drivers[0].Decline(ctx, offer.ID); err != nil {
		return err
	}

	offer, err = waitForOffer(ctx, drivers[1])
	if err != nil {
		return err
	}
	say("driver 2 got offer #%d (ETA %ds), accepts", offer.ID, offer.ETASeconds)
	if _, err := drivers[1].Accept(ctx, offer.ID); err != nil {
		return err
	}
	say("trip assigned %s after the request", time.Since(requested).Round(time.Millisecond))

	for _, step := range []string{"arrival", "start", "completion"} {
		time.Sleep(500 * time.Millisecond)
		trip, err = drivers[1].Advance(ctx, trip.ID, step)
		if err != nil {
			return err
		}
		say("driver 2 → %s (trip is %s)", step, trip.Status)
	}

	events, err := model.Query[models.TripEvent]().WhereEq("trip_id", trip.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return err
	}
	c.Line("\ntrip_events:")
	for _, e := range events {
		from := "∅"
		if e.FromStatus != nil {
			from = *e.FromStatus
		}
		c.Line(fmt.Sprintf("  %-16s → %-16s by %s", from, e.ToStatus, e.Actor))
	}
	c.Successf("Trip #%d completed, fare %d VND captured.", trip.ID, trip.Fare)

	return nil
}

func waitForOffer(ctx context.Context, driver simulator.DriverApp) (models.Offer, error) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		offers, err := driver.Offers(ctx)
		if err != nil {
			return models.Offer{}, err
		}
		if len(offers) > 0 {
			return offers[0], nil
		}
		time.Sleep(50 * time.Millisecond)
	}

	return models.Offer{}, fmt.Errorf("no offer within 15s; is the queue worker running?")
}

func app(ctx context.Context, url string, role identity.Role, id int64) (*simulator.API, error) {
	token, err := identity.Issue(ctx, role, id, 24*time.Hour)
	if err != nil {
		return nil, err
	}

	return simulator.NewAPI(url, token), nil
}
