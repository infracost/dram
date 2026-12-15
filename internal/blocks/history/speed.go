package history

import (
	"math"
	"time"

	"github.com/infracost/dram/internal/collected"
)

// minSpeedCalls is how many timed calls the speed fit needs.
const minSpeedCalls = 30

// Speed is how long the person's own model calls took, fitted from the
// window's calls: seconds per token of input sent uncached and of input
// read from the cache.
type Speed struct {
	Uncached, Cached float64
	Calls            int
}

// fitSpeed fits how long a call takes from its tokens, over every timed call
// of the sessions' prompts. It has no calls when there are too few, or when
// uncached input does not take longer than cached.
func fitSpeed(sessions []*Session) Speed {
	rows, ys := [][]float64{}, []float64{}
	for _, s := range sessions {
		for _, t := range s.Turns {
			for _, u := range t.Parsed.Usage {
				took, ok := callTime(t.Parsed, u)
				if !ok || u.Tokens.InputTokens == nil {
					continue
				}
				cached, output := deref(u.Tokens.CachedInputTokens), deref(u.Tokens.OutputTokens)
				// In thousands of tokens, so the fit's sums stay in range.
				rows = append(rows, []float64{1, float64(max(*u.Tokens.InputTokens-cached, 0)) / 1000, float64(cached) / 1000, float64(output) / 1000})
				ys = append(ys, took.Seconds())
			}
		}
	}
	if len(rows) < minSpeedCalls {
		return Speed{}
	}
	b, ok := leastSquares(rows, ys)
	if !ok || b[1] <= math.Max(b[2], 0) {
		return Speed{}
	}
	return Speed{Uncached: b[1] / 1000, Cached: math.Max(b[2], 0) / 1000, Calls: len(rows)}
}

// callTime is how long a call took: from the last thing in its turn it
// waited on (the prompt, a tool's result or the call before it) to its
// answer. It is false past maxWait or when the order is unclear.
func callTime(t *ParsedTurn, u *collected.Usage) (time.Duration, bool) {
	start := t.At
	for _, e := range t.Events {
		if (e.Role == "tool_result" || e.Role == "user") && e.Timestamp.Before(u.Timestamp) && e.Timestamp.After(start) {
			start = e.Timestamp
		}
	}
	for _, p := range t.Usage {
		if p.Timestamp.Before(u.Timestamp) && p.Timestamp.After(start) {
			start = p.Timestamp
		}
	}
	took := u.Timestamp.Sub(start)
	return took, took > 0 && took <= MaxWait
}

func deref(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

// leastSquares solves for the coefficients that best fit ys from rows, by
// the normal equations. A column that is all zero, such as output tokens
// none of the calls recorded, gets 0. It is false when the intercept has
// no solution.
func leastSquares(rows [][]float64, ys []float64) ([]float64, bool) {
	n := len(rows[0])
	a := make([][]float64, n)
	for i := range a {
		a[i] = make([]float64, n+1)
	}
	for r, row := range rows {
		for i := range n {
			for j := range n {
				a[i][j] += row[i] * row[j]
			}
			a[i][n] += row[i] * ys[r]
		}
	}
	for col := range n {
		pivot := col
		for r := col + 1; r < n; r++ {
			if math.Abs(a[r][col]) > math.Abs(a[pivot][col]) {
				pivot = r
			}
		}
		if math.Abs(a[pivot][col]) < 1e-12 {
			if col == 0 {
				return nil, false
			}
			continue
		}
		a[col], a[pivot] = a[pivot], a[col]
		for r := range n {
			if r != col {
				f := a[r][col] / a[col][col]
				for c := col; c <= n; c++ {
					a[r][c] -= f * a[col][c]
				}
			}
		}
	}
	out := make([]float64, n)
	for i := range n {
		if math.Abs(a[i][i]) >= 1e-12 {
			out[i] = a[i][n] / a[i][i]
		}
	}
	return out, true
}
