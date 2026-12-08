package dispatch

import "math"

// Batch matching (ADR-006, v2) collects the requests of a short window and
// assigns them all at once, minimizing the total pickup cost instead of
// letting each request grab its nearest driver. Greedy and Optimal take the
// same cost matrix, rows are riders and columns are drivers, and return for
// each rider the driver column assigned, or -1.

// Unreachable marks a rider–driver pair that must not be matched.
var Unreachable = math.Inf(1)

// Greedy is v1: riders in arrival order each take their cheapest free driver.
func Greedy(cost [][]float64) []int {
	assigned := make([]int, len(cost))
	taken := map[int]bool{}

	for r, row := range cost {
		assigned[r] = -1
		best := Unreachable
		for d, c := range row {
			if !taken[d] && c < best {
				best, assigned[r] = c, d
			}
		}
		if assigned[r] >= 0 {
			taken[assigned[r]] = true
		}
	}

	return assigned
}

// Optimal solves the assignment problem with the Hungarian algorithm
// (Kuhn–Munkres, O(n³)) on a square matrix padded with dummy rows or columns.
func Optimal(cost [][]float64) []int {
	rows := len(cost)
	if rows == 0 {
		return nil
	}
	cols := len(cost[0])
	n := max(rows, cols)

	// Pairs that can't be matched get a cost larger than any real total, so
	// the solver only uses them when it has no choice...
	big := 1.0
	for _, row := range cost {
		for _, c := range row {
			if !math.IsInf(c, 1) {
				big += c
			}
		}
	}

	a := make([][]float64, n+1)
	for i := range a {
		a[i] = make([]float64, n+1)
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= n; j++ {
			switch {
			case i > rows || j > cols:
				a[i][j] = 0
			case math.IsInf(cost[i-1][j-1], 1):
				a[i][j] = big
			default:
				a[i][j] = cost[i-1][j-1]
			}
		}
	}

	u := make([]float64, n+1)
	v := make([]float64, n+1)
	p := make([]int, n+1)
	way := make([]int, n+1)

	for i := 1; i <= n; i++ {
		p[0] = i
		j0 := 0
		minv := make([]float64, n+1)
		used := make([]bool, n+1)
		for j := range minv {
			minv[j] = math.Inf(1)
		}

		for {
			used[j0] = true
			i0, delta, j1 := p[j0], math.Inf(1), 0
			for j := 1; j <= n; j++ {
				if used[j] {
					continue
				}
				cur := a[i0][j] - u[i0] - v[j]
				if cur < minv[j] {
					minv[j], way[j] = cur, j0
				}
				if minv[j] < delta {
					delta, j1 = minv[j], j
				}
			}
			for j := 0; j <= n; j++ {
				if used[j] {
					u[p[j]] += delta
					v[j] -= delta
				} else {
					minv[j] -= delta
				}
			}
			j0 = j1
			if p[j0] == 0 {
				break
			}
		}

		for j0 != 0 {
			j1 := way[j0]
			p[j0] = p[j1]
			j0 = j1
		}
	}

	assigned := make([]int, rows)
	for i := range assigned {
		assigned[i] = -1
	}
	for j := 1; j <= n; j++ {
		i := p[j]
		if i >= 1 && i <= rows && j <= cols && !math.IsInf(cost[i-1][j-1], 1) {
			assigned[i-1] = j - 1
		}
	}

	return assigned
}

// TotalCost sums the cost of an assignment and counts matched riders.
func TotalCost(cost [][]float64, assigned []int) (total float64, matched int) {
	for r, d := range assigned {
		if d >= 0 {
			total += cost[r][d]
			matched++
		}
	}

	return total, matched
}
