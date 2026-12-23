// Package emailguard implements shared admission control for verification mail.
package emailguard

import "fmt"

// Policy is one version-independent settings value. Missing fields
// inherit defaults on read, or the previous values on a partial admin update.
type Policy struct {
	Enabled          bool `json:"enabled"`
	WindowMinutes    int  `json:"window_minutes"`
	IPMax            int  `json:"ip_max"`
	UserMax          int  `json:"user_max"`
	EmailMax         int  `json:"email_max"`
	IPDistinctMax    int  `json:"ip_distinct_max"`
	UserDistinctMax  int  `json:"user_distinct_max"`
	CooldownSeconds  int  `json:"cooldown_seconds"`
	UserBlockMinutes int  `json:"user_block_minutes"`
	SharedPerMinute  int  `json:"shared_per_minute"`
	ReservePerMinute int  `json:"reserve_per_minute"`
}

func DefaultPolicy() Policy {
	return Policy{
		WindowMinutes: 10, IPMax: 20, UserMax: 8, EmailMax: 4,
		IPDistinctMax: 8, UserDistinctMax: 4, CooldownSeconds: 60, UserBlockMinutes: 15,
		SharedPerMinute: 60, ReservePerMinute: 5,
	}
}

func (p Policy) Validate() error {
	for _, x := range []struct {
		name            string
		value, min, max int
	}{
		{"window_minutes", p.WindowMinutes, 1, 60},
		{"ip_max", p.IPMax, 1, 10000}, {"user_max", p.UserMax, 1, 1000}, {"email_max", p.EmailMax, 1, 1000},
		{"ip_distinct_max", p.IPDistinctMax, 1, 10000}, {"user_distinct_max", p.UserDistinctMax, 2, 1000},
		{"cooldown_seconds", p.CooldownSeconds, 60, 3600}, {"user_block_minutes", p.UserBlockMinutes, 1, 1440},
		{"shared_per_minute", p.SharedPerMinute, 1, 10000}, {"reserve_per_minute", p.ReservePerMinute, 1, 1000},
	} {
		if x.value < x.min || x.value > x.max {
			return fmt.Errorf("email_code_protection.%s must be %d-%d", x.name, x.min, x.max)
		}
	}
	return nil
}
