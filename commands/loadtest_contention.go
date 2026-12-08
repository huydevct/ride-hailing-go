package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/fleet"
	"app/identity"
	"app/models"
	"app/simulator"
)

// LoadtestContention fires many ride requests at once at fewer drivers, all
// competing for the same neighbourhood, and then checks that no driver was
// ever held for two trips (ADR-004).
type LoadtestContention struct {
	url      string
	riders   int
	drivers  int
	radiusKm float64
	wait     time.Duration
	delay    time.Duration
}

func (*LoadtestContention) Name() string { return "loadtest:contention" }
func (*LoadtestContention) Description() string {
	return "Request many trips at once against fewer drivers and check nobody is double-assigned"
}

func (l *LoadtestContention) Flags(flags *flag.FlagSet) {
	flags.StringVar(&l.url, "url", "http://127.0.0.1:8090", "Base URL of the running server")
	flags.IntVar(&l.riders, "riders", 5000, "Riders requesting at the same moment")
	flags.IntVar(&l.drivers, "drivers", 1000, "Available drivers")
	flags.Float64Var(&l.radiusKm, "radius", 2, "Radius around Hoàn Kiếm everyone is placed in, in km")
	flags.DurationVar(&l.wait, "wait", 45*time.Second, "How long to let dispatch run before checking")
	flags.DurationVar(&l.delay, "accept-delay", 0, "How long drivers think before accepting an offer")
}

func (l *LoadtestContention) Run(ctx context.Context, c *console.Console) error {
	center := simulator.Landmarks[0]
	rng := rand.New(rand.NewPCG(42, 42))
	stamp := time.Now().UnixNano() % 1_000_000_000

	c.Line(fmt.Sprintf("creating %d riders and %d drivers ...", l.riders, l.drivers))
	riders, drivers, err := l.cast(ctx, stamp)
	if err != nil {
		return err
	}

	for _, d := range drivers {
		if _, err := fleet.GoOnline(ctx, d.ID, d.Rating, 0.9); err != nil {
			return err
		}
		p := simulator.Around(rng, center, l.radiusKm)
		if _, err := fleet.UpdateLocation(ctx, d.ID, fleet.Location{Point: p, Timestamp: date.Now(ctx).UnixMilli()}); err != nil {
			return err
		}
	}

	botCtx, stopBots := context.WithCancel(ctx)
	defer stopBots()
	var accepted, conflicts, acceptErrors atomic.Int64
	var bots sync.WaitGroup
	for _, d := range drivers {
		api, err := app(ctx, l.url, identity.RoleDriver, d.ID)
		if err != nil {
			return err
		}
		bots.Go(func() {
			acceptOffers(botCtx, simulator.DriverApp{API: api}, l.delay, &accepted, &conflicts, &acceptErrors)
		})
	}

	c.Line(fmt.Sprintf("%d riders request at once ...", l.riders))
	var requested, refused atomic.Int64
	var firstErr atomic.Value
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, rider := range riders {
		pickup := simulator.Around(rand.New(rand.NewPCG(uint64(i), 1)), center, l.radiusKm)
		dropoff := simulator.Landmarks[1+i%(len(simulator.Landmarks)-1)]
		api, err := app(ctx, l.url, identity.RoleRider, rider.ID)
		if err != nil {
			return err
		}
		wg.Go(func() {
			<-start
			r := simulator.RiderApp{API: api}
			q, err := r.Quote(ctx, pickup, dropoff)
			if err == nil {
				_, err = r.Request(ctx, q.ID, fmt.Sprintf("contention-%d", rider.ID))
			}
			if err != nil {
				refused.Add(1)
				firstErr.CompareAndSwap(nil, err.Error())

				return
			}
			requested.Add(1)
		})
	}
	began := time.Now()
	close(start)
	wg.Wait()
	c.Line(fmt.Sprintf("  %d requests accepted in %s, %d refused", requested.Load(), time.Since(began).Round(time.Millisecond), refused.Load()))
	if e := firstErr.Load(); e != nil {
		c.Warn(fmt.Sprintf("  first refusal: %v", e))
	}

	c.Line(fmt.Sprintf("letting dispatch run for %s ...", l.wait))
	time.Sleep(l.wait)
	stopBots()
	bots.Wait()

	return l.report(ctx, c, riders, accepted.Load(), conflicts.Load(), acceptErrors.Load())
}

func (l *LoadtestContention) cast(ctx context.Context, stamp int64) ([]models.Rider, []models.Driver, error) {
	riders := make([]models.Rider, l.riders)
	for i := range riders {
		riders[i] = models.Rider{Name: fmt.Sprintf("Load rider %d", i), Phone: fmt.Sprintf("r%d-%d", stamp, i)}
	}
	drivers := make([]models.Driver, l.drivers)
	for i := range drivers {
		drivers[i] = models.Driver{
			Name: fmt.Sprintf("Load driver %d", i), Phone: fmt.Sprintf("d%d-%d", stamp, i),
			VehiclePlate: fmt.Sprintf("LT-%d-%d", stamp, i), Rating: 4.8,
		}
	}

	for start := 0; start < len(riders); start += 1000 {
		if err := model.CreateMany(ctx, riders[start:min(start+1000, len(riders))]); err != nil {
			return nil, nil, err
		}
	}
	for start := 0; start < len(drivers); start += 1000 {
		if err := model.CreateMany(ctx, drivers[start:min(start+1000, len(drivers))]); err != nil {
			return nil, nil, err
		}
	}

	return riders, drivers, nil
}

func acceptOffers(ctx context.Context, driver simulator.DriverApp, delay time.Duration, accepted, conflicts, failed *atomic.Int64) {
	for ctx.Err() == nil {
		time.Sleep(time.Duration(200+rand.IntN(200)) * time.Millisecond)
		offers, err := driver.Offers(ctx)
		if err != nil || len(offers) == 0 {
			continue
		}
		for _, offer := range offers {
			time.Sleep(delay)
			_, err := driver.Accept(ctx, offer.ID)
			var status *simulator.StatusError
			switch {
			case err == nil:
				accepted.Add(1)
			case errors.As(err, &status) && status.Status == 409:
				conflicts.Add(1)
			case ctx.Err() == nil:
				failed.Add(1)
			}
		}
	}
}

type driverOverlap struct {
	DriverID int64 `db:"driver_id"`
	Trips    int64 `db:"trips"`
}

func (l *LoadtestContention) report(ctx context.Context, c *console.Console, riders []models.Rider, accepted, conflicts, failed int64) error {
	ids := model.Keys(riders)

	type statusCount struct {
		Status string `db:"status"`
		Count  int64  `db:"count"`
	}
	var counts []statusCount
	err := db.Table("trips").Select("status").SelectRaw("count(*) AS count").WhereIn("rider_id", ids).GroupBy("status").GetInto(ctx, &counts)
	if err != nil {
		return err
	}
	c.Line("\ntrips by status:")
	for _, s := range counts {
		c.Line(fmt.Sprintf("  %-16s %d", s.Status, s.Count))
	}
	c.Line(fmt.Sprintf("offers accepted %d, refused with 409 %d, other errors %d", accepted, conflicts, failed))

	// Two active trips for one driver: the partial unique index makes this
	// impossible, so it must be 0 by construction...
	doubleTrips, err := db.Select[driverOverlap](ctx, `
		SELECT driver_id, count(*) AS trips FROM trips
		WHERE driver_id IS NOT NULL AND status IN ('driver_assigned', 'driver_arrived', 'in_progress')
		GROUP BY driver_id HAVING count(*) > 1`)
	if err != nil {
		return err
	}

	// ... the real test is the reservation layer: no driver may ever hold two
	// offers whose lifetimes overlap, for different trips.
	overlapping, err := db.Select[driverOverlap](ctx, `
		SELECT a.driver_id, count(*) AS trips FROM trip_offers a
		JOIN trip_offers b ON a.driver_id = b.driver_id AND a.id < b.id AND a.trip_id <> b.trip_id
		WHERE tstzrange(a.created_at, coalesce(a.responded_at, a.expires_at)) &&
		      tstzrange(b.created_at, coalesce(b.responded_at, b.expires_at))
		  AND a.status <> 'cancelled' AND b.status <> 'cancelled'
		GROUP BY a.driver_id`)
	if err != nil {
		return err
	}

	latency, err := db.Select[float64](ctx, `
		SELECT extract(epoch FROM assigned_at - requested_at) FROM trips
		WHERE assigned_at IS NOT NULL AND rider_id = ANY(?) ORDER BY 1`, int64s(ids))
	if err != nil {
		return err
	}
	durations := make([]time.Duration, len(latency))
	for i, s := range latency {
		durations[i] = time.Duration(s * float64(time.Second))
	}

	c.Line(fmt.Sprintf("request → assigned: %s", simulator.Summarize(durations)))
	c.Line(fmt.Sprintf("drivers with 2+ active trips:        %d", len(doubleTrips)))
	c.Line(fmt.Sprintf("drivers with overlapping offers:     %d", len(overlapping)))
	if len(doubleTrips) > 0 || len(overlapping) > 0 {
		return errors.New("a driver was held for two trips at once")
	}
	c.Successf("No driver was double-assigned.")

	return nil
}

func int64s(ids []any) []int64 {
	out := make([]int64, len(ids))
	for i, id := range ids {
		out[i] = id.(int64)
	}

	return out
}
