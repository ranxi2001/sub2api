package service

import (
	"testing"
	"time"
)

func TestWeeklyTarget(t *testing.T) {
	n := time.Now().UTC()
	r := n.Add(2 * time.Hour)
	a := WeeklyAccount{Reset: r.Format(time.RFC3339Nano), Updated: n.Format(time.RFC3339Nano)}
	for _, tc := range []struct {
		v    string
		want int
	}{{"0", 2}, {"74.99", 2}, {"75", 1}, {"100", 1}, {"NaN", 0}, {"", 0}, {"101", 0}, {"-1", 0}} {
		s := WeeklyState{WeeklyConfig: WeeklyConfig{Threshold: 75, Enabled: true}}
		a.Used = tc.v
		if s.Target(a, n) != tc.want {
			t.Fatal(tc)
		}
		if tc.want == 1 {
			a.Used = "32"
			if s.Target(a, n) != 1 || s.Target(a, r) != 2 || s.Until != nil {
				t.Fatal("window")
			}
		}
	}
	s := WeeklyState{WeeklyConfig: WeeklyConfig{Threshold: 75, Enabled: true}}
	a.Used = "85"
	a.Updated = n.Add(-25 * time.Hour).Format(time.RFC3339)
	if s.Target(a, n) != 0 {
		t.Fatal("stale")
	}
	s.Enabled = false
	a.Updated = n.Format(time.RFC3339)
	if s.Target(a, n) != 0 {
		t.Fatal("disabled")
	}
}
