package commands

import (
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"time"

	"go.laravel.com/console"

	"app/dispatch"
	"app/fleet"
	"app/simulator"
	"app/support/geo"
)

// MatchingCompare replays the same batches with greedy (v1) and Hungarian
// batch matching (v2) and compares total pickup time (ADR-006). Each round
// is a 2-second window: the requests that arrived in it and the drivers free
// at that moment, around a busy hub.
type MatchingCompare struct {
	rounds   int
	riders   int
	drivers  int
	radiusKm float64
	seed     uint64
}

func (*MatchingCompare) Name() string { return "matching:compare" }
func (*MatchingCompare) Description() string {
	return "Compare greedy and batch (Hungarian) matching on simulated windows"
}

func (m *MatchingCompare) Flags(flags *flag.FlagSet) {
	flags.IntVar(&m.rounds, "rounds", 200, "Batches to simulate")
	flags.IntVar(&m.riders, "riders", 30, "Requests per 2-second window")
	flags.IntVar(&m.drivers, "drivers", 40, "Free drivers per window")
	flags.Float64Var(&m.radiusKm, "radius", 2.5, "Radius around the hub, in km")
	flags.Uint64Var(&m.seed, "seed", 1, "Random seed")
}

func (m *MatchingCompare) Run(ctx context.Context, c *console.Console) error {
	rng := rand.New(rand.NewPCG(m.seed, m.seed))
	var greedyTotal, optimalTotal float64
	var greedyMatched, optimalMatched int
	var optimalTime time.Duration

	for range m.rounds {
		hub := simulator.Landmarks[rng.IntN(len(simulator.Landmarks))]
		riders := make([]geo.Point, m.riders)
		for i := range riders {
			riders[i] = simulator.Around(rng, hub, m.radiusKm)
		}
		drivers := make([]fleet.Candidate, m.drivers)
		for i := range drivers {
			p := simulator.Around(rng, hub, m.radiusKm*1.2)
			drivers[i] = fleet.Candidate{DriverID: int64(i), Point: p, Heading: rng.Float64() * 360, Rating: 4.5 + rng.Float64()*0.5, AcceptanceRate: 0.7 + rng.Float64()*0.3}
		}

		// Cost is pickup ETA in seconds; drivers beyond 3 km are out of reach,
		// as in the live dispatcher's widest ring.
		cost := make([][]float64, len(riders))
		for r, pickup := range riders {
			cost[r] = make([]float64, len(drivers))
			for d, driver := range drivers {
				driver.DistanceKm = geo.DistanceKm(driver.Point, pickup)
				if driver.DistanceKm > 3 {
					cost[r][d] = dispatch.Unreachable

					continue
				}
				cost[r][d] = float64(dispatch.Score(driver, pickup).ETASeconds)
			}
		}

		g, gm := dispatch.TotalCost(cost, dispatch.Greedy(cost))
		t0 := time.Now()
		o, om := dispatch.TotalCost(cost, dispatch.Optimal(cost))
		optimalTime += time.Since(t0)

		greedyTotal, greedyMatched = greedyTotal+g, greedyMatched+gm
		optimalTotal, optimalMatched = optimalTotal+o, optimalMatched+om
	}

	requests := m.rounds * m.riders
	c.Line(fmt.Sprintf("%d windows × %d requests, %d free drivers each, within %.1f km of a hub\n", m.rounds, m.riders, m.drivers, m.radiusKm))
	c.Line(fmt.Sprintf("%-22s %-12s %-22s", "strategy", "matched", "avg pickup ETA"))
	c.Line(fmt.Sprintf("%-22s %-12s %-22s", "greedy (v1)", pct(greedyMatched, requests), seconds(greedyTotal/float64(greedyMatched))))
	c.Line(fmt.Sprintf("%-22s %-12s %-22s", "batch Hungarian (v2)", pct(optimalMatched, requests), seconds(optimalTotal/float64(optimalMatched))))
	c.Line(fmt.Sprintf("\naverage pickup ETA: %.1f%% lower with batch matching", 100*(1-(optimalTotal/float64(optimalMatched))/(greedyTotal/float64(greedyMatched)))))
	c.Line(fmt.Sprintf("Hungarian solve time: %s per window", (optimalTime / time.Duration(m.rounds)).Round(time.Microsecond)))

	return nil
}

func pct(n, total int) string { return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total)) }

func seconds(s float64) string { return fmt.Sprintf("%.0f s", s) }
