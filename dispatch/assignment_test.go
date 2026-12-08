package dispatch

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestOptimalMatchesBruteForceOnRandomMatrices(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))

	for range 300 {
		riders, drivers := 1+rng.IntN(6), 1+rng.IntN(6)
		cost := randomCost(rng, riders, drivers)

		got, gotMatched := TotalCost(cost, Optimal(cost))
		want, wantMatched := bruteForce(cost)
		if gotMatched != wantMatched || math.Abs(got-want) > 1e-9 {
			t.Fatalf("cost %v: optimal gave %.2f (%d matched), brute force %.2f (%d matched)", cost, got, gotMatched, want, wantMatched)
		}
	}
}

func TestOptimalNeverAssignsADriverTwice(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	cost := randomCost(rng, 40, 25)

	seen := map[int]bool{}
	for _, d := range Optimal(cost) {
		if d < 0 {
			continue
		}
		if seen[d] {
			t.Fatalf("driver %d assigned twice", d)
		}
		seen[d] = true
	}
	if len(seen) != 25 {
		t.Fatalf("expected every driver used, got %d", len(seen))
	}
}

func TestOptimalBeatsGreedyWhenGreedyIsShortSighted(t *testing.T) {
	// Rider 0 grabs driver 0 (cost 1), leaving rider 1 with driver 1 (cost 100).
	// Optimal gives rider 0 driver 1 (cost 2) and rider 1 driver 0 (cost 2).
	cost := [][]float64{
		{1, 2},
		{2, 100},
	}

	greedy, _ := TotalCost(cost, Greedy(cost))
	optimal, _ := TotalCost(cost, Optimal(cost))
	if greedy != 101 || optimal != 4 {
		t.Fatalf("greedy %.0f, optimal %.0f; want 101 and 4", greedy, optimal)
	}
}

func TestUnreachablePairsAreNeverMatched(t *testing.T) {
	inf := Unreachable
	cost := [][]float64{
		{inf, inf},
		{5, inf},
	}

	assigned := Optimal(cost)
	if assigned[0] != -1 || assigned[1] != 0 {
		t.Fatalf("got %v, want [-1 0]", assigned)
	}
}

func randomCost(rng *rand.Rand, riders, drivers int) [][]float64 {
	cost := make([][]float64, riders)
	for r := range cost {
		cost[r] = make([]float64, drivers)
		for d := range cost[r] {
			cost[r][d] = float64(rng.IntN(600))
			if rng.IntN(10) == 0 {
				cost[r][d] = Unreachable
			}
		}
	}

	return cost
}

// bruteForce tries every assignment, maximizing matches first, then minimizing cost.
func bruteForce(cost [][]float64) (float64, int) {
	best, bestMatched := math.Inf(1), -1
	used := make([]bool, len(cost[0]))

	var walk func(r int, total float64, matched int)
	walk = func(r int, total float64, matched int) {
		if r == len(cost) {
			if matched > bestMatched || (matched == bestMatched && total < best) {
				best, bestMatched = total, matched
			}

			return
		}
		walk(r+1, total, matched)
		for d, c := range cost[r] {
			if !used[d] && !math.IsInf(c, 1) {
				used[d] = true
				walk(r+1, total+c, matched+1)
				used[d] = false
			}
		}
	}
	walk(0, 0, 0)

	if bestMatched == 0 {
		best = 0
	}

	return best, bestMatched
}
