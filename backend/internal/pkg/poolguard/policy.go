// Package poolguard observes upstream outcomes without changing the request or response.
package poolguard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
)

const CredentialKey = "pool_error_guard"
const StateKey = "pool_error_guard_state"

// Policy is per-account. Absence preserves the historical pool-mode behavior.
type Policy struct {
	Enabled       bool    `json:"enabled"`
	Threshold     float64 `json:"threshold_percent"`
	WindowMinutes int     `json:"window_minutes"`
	MinSamples    int64   `json:"min_samples"`
}

func Parse(raw any) (Policy, error) {
	var p Policy
	if raw == nil {
		return p, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("invalid pool error-rate policy")
	}
	if !p.Enabled {
		return p, nil
	}
	if math.IsNaN(p.Threshold) || math.IsInf(p.Threshold, 0) || p.Threshold <= 0 || p.Threshold > 100 || math.Abs(math.Round(p.Threshold*100)-p.Threshold*100) > 1e-8 {
		return p, fmt.Errorf("pool error threshold must be 0.01–100 percent with at most two decimal places")
	}
	if p.WindowMinutes < 1 || p.WindowMinutes > 60 || p.MinSamples < 2 || p.MinSamples > 10000 {
		return p, fmt.Errorf("pool error window must be 1–60 minutes and minimum samples 2–10000")
	}
	return p, nil
}

// Fingerprint binds observations to the policy and explicit recovery generation.
// Only non-secret policy data is hashed; credential values never enter telemetry.
func (p Policy) Fingerprint(generation string) string {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(append(append(b, '\n'), []byte(generation)...))
	return hex.EncodeToString(sum[:16])
}

type Evidence struct {
	Total    int64 `json:"total"`
	Failures int64 `json:"failures"`
	Ready    bool  `json:"ready"`
	StartMS  int64 `json:"start_ms"`
	EndMS    int64 `json:"end_ms"`
}

func (p Policy) Breached(e Evidence) bool {
	return p.Enabled && e.Ready && e.Total >= p.MinSamples && e.Failures >= 0 && e.Failures <= e.Total &&
		e.Failures*10000 >= int64(math.Round(p.Threshold*100))*e.Total
}
