package commands

import (
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"go.laravel.com/console"

	"app/identity"
	"app/simulator"
	"app/support/geo"
)

// LoadtestLocation opens one socket per simulated driver and streams
// positions, measuring accepted updates per second and acknowledgement
// latency (ADR-001, ADR-011). Drivers need no database rows: the socket only
// verifies the JWT.
type LoadtestLocation struct {
	url      string
	drivers  int
	interval time.Duration
	duration time.Duration
	firstID  int64
}

func (*LoadtestLocation) Name() string { return "loadtest:location" }
func (*LoadtestLocation) Description() string {
	return "Stream driver positions over WebSockets and measure throughput and latency"
}

func (l *LoadtestLocation) Flags(flags *flag.FlagSet) {
	flags.StringVar(&l.url, "url", "http://127.0.0.1:8090", "Base URL of the running server")
	flags.IntVar(&l.drivers, "drivers", 10000, "Simulated drivers, one socket each")
	flags.DurationVar(&l.interval, "interval", time.Second, "Time between one driver's updates")
	flags.DurationVar(&l.duration, "duration", 30*time.Second, "How long to stream")
	flags.Int64Var(&l.firstID, "first-id", 10_000_000, "Driver ID of the first simulated driver")
}

func (l *LoadtestLocation) Run(ctx context.Context, c *console.Console) error {
	c.Line(fmt.Sprintf("connecting %d drivers to %s ...", l.drivers, l.url))

	sockets := make([]*simulator.Socket, l.drivers)
	var dialErrors atomic.Int64
	var wg sync.WaitGroup
	sem := make(chan struct{}, 500)
	for i := range sockets {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			token, err := identity.Issue(ctx, identity.RoleDriver, l.firstID+int64(i), time.Hour)
			if err == nil {
				sockets[i], err = simulator.Dial(ctx, l.url, token)
			}
			if err != nil && dialErrors.Add(1) == 1 {
				c.Warn("first dial error: " + err.Error())
			}
		})
	}
	wg.Wait()
	if n := dialErrors.Load(); n > 0 {
		c.Warn(fmt.Sprintf("%d sockets failed to connect", n))
	}

	c.Line(fmt.Sprintf("streaming every %s for %s ...", l.interval, l.duration))
	var (
		mu        sync.Mutex
		latencies []time.Duration
		results   sync.Map
		sent      atomic.Int64
		failed    atomic.Int64
	)
	runCtx, cancel := context.WithTimeout(ctx, l.duration)
	defer cancel()
	started := time.Now()

	for i, socket := range sockets {
		if socket == nil {
			continue
		}
		wg.Go(func() {
			defer socket.Close()
			rng := rand.New(rand.NewPCG(uint64(i), 7))
			p := simulator.RandomPoint(rng)
			target := simulator.Landmarks[rng.IntN(len(simulator.Landmarks))]
			local := make([]time.Duration, 0, int(l.duration/l.interval)+1)

			// Spread the first updates over one interval so drivers don't send in lockstep...
			time.Sleep(time.Duration(rng.Int64N(int64(l.interval))))
			ticker := time.NewTicker(l.interval)
			defer ticker.Stop()
			for {
				var arrived bool
				p, arrived = simulator.Move(p, target, 30, l.interval)
				if arrived {
					target = simulator.Landmarks[rng.IntN(len(simulator.Landmarks))]
				}

				t0 := time.Now()
				ack, err := socket.Send(runCtx, p, geo.Bearing(p, target), t0)
				if err != nil {
					if runCtx.Err() == nil && failed.Add(1) == 1 {
						c.Warn("first socket error: " + err.Error())
					}
					break
				}
				local = append(local, time.Since(t0))
				sent.Add(1)
				counter, _ := results.LoadOrStore(ack.Result, new(atomic.Int64))
				counter.(*atomic.Int64).Add(1)

				select {
				case <-runCtx.Done():
				case <-ticker.C:
					continue
				}
				break
			}

			mu.Lock()
			latencies = append(latencies, local...)
			mu.Unlock()
		})
	}
	wg.Wait()
	elapsed := time.Since(started)

	c.Line("")
	c.Line(fmt.Sprintf("updates:      %d in %s = %.0f updates/s", sent.Load(), elapsed.Round(time.Millisecond), float64(sent.Load())/elapsed.Seconds()))
	results.Range(func(k, v any) bool {
		c.Line(fmt.Sprintf("  %-10s  %d", k, v.(*atomic.Int64).Load()))
		return true
	})
	c.Line(fmt.Sprintf("ack latency:  %s", simulator.Summarize(latencies)))
	c.Line(fmt.Sprintf("socket errors: %d", failed.Load()))

	return nil
}
