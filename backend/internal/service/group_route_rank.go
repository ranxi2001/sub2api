package service

import "math"

// Adapted from kiss-kedaya/sub2api 69f3ce387bc22a575bdf0d3866cc35902c18a01a.
const routeScoreResolution = 0.02

// rankRouteGroups orders groups by score, highest first. Scores within
// routeScoreResolution of the best remaining one are a tie, and the tie goes to the
// group the owner listed first. It never drops a group.
func rankRouteGroups(groupIDs []int64, scores map[int64]float64) []int64 {
	remaining := append([]int64(nil), groupIDs...)
	out := make([]int64, 0, len(groupIDs))
	for len(remaining) > 0 {
		best := math.Inf(-1)
		for _, id := range remaining {
			if scores[id] > best {
				best = scores[id]
			}
		}
		pick := 0
		for i, id := range remaining {
			if scores[id] >= best-routeScoreResolution {
				pick = i
				break
			}
		}
		out = append(out, remaining[pick])
		remaining = append(remaining[:pick], remaining[pick+1:]...)
	}
	return out
}
