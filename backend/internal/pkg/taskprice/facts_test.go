package taskprice

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func testProfile() Profile {
	return Profile{Models: []string{"video"}, Expression: `v1: u("seconds")`, Fields: []Field{{Key: "seconds", Type: "number", Unit: "second", RequestPath: "input.duration", ResponsePath: "usage.duration", Divide: 1000, MaxSeconds: 60}}}
}

func TestEstimateCompleteSnapshot(t *testing.T) {
	p := testProfile()
	s, err := Estimate(p, []byte(`{"input":{"duration":12000},"private":"never save"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Amount != 12 || s.Facts["seconds"] != float64(12) {
		t.Fatalf("unexpected estimate: %+v", s)
	}
	s.SettlementRate = 0.14
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "never save") {
		t.Fatal("snapshot retained request")
	}
	var restored Snapshot
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	completed, err := Complete(&restored, []byte(`{"usage":{"duration":18000},"private":"never save"}`))
	if err != nil {
		t.Fatal(err)
	}
	if completed.SettlementRate != 0.14 || completed.Amount != 18 || completed.Facts["seconds"] != float64(18) || s.Amount != 12 {
		t.Fatalf("unexpected completion: %+v", completed)
	}
	retained, err := Complete(&restored, []byte(`{}`))
	if err != nil || retained.Amount != 12 {
		t.Fatalf("missing response should retain estimate: %+v %v", retained, err)
	}
	restored.Amount = 0
	if _, err := Complete(&restored, []byte(`{}`)); err == nil {
		t.Fatal("accepted tampered snapshot")
	}
}

func TestEstimateStrictValues(t *testing.T) {
	p := testProfile()
	for _, tc := range []struct {
		name, request string
		ok            bool
		amount        float64
	}{
		{"zero", `{"input":{"duration":0}}`, true, 0},
		{"max", `{"input":{"duration":60000}}`, true, 60},
		{"above max", `{"input":{"duration":60001}}`, false, 0},
		{"negative", `{"input":{"duration":-1}}`, false, 0},
		{"string", `{"input":{"duration":"2"}}`, false, 0},
		{"boolean", `{"input":{"duration":false}}`, false, 0},
		{"null", `{"input":{"duration":null}}`, false, 0},
		{"missing", `{}`, false, 0},
		{"malformed", `{`, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Estimate(p, []byte(tc.request))
			if (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
			if tc.ok && s.Amount != tc.amount {
				t.Fatalf("amount %v", s.Amount)
			}
		})
	}
}

func TestFieldTypesAndArrayPaths(t *testing.T) {
	p := Profile{Expression: `v1: u("n")`, Fields: []Field{
		{Key: "n", Type: "number", RequestPath: "items.#.tokens"},
		{Key: "enabled", Type: "boolean", RequestPath: "enabled", Default: true},
		{Key: "mode", Type: "enum", Values: []string{"fast", "slow"}, RequestPath: "mode", Default: "fast"},
	}}
	s, err := Estimate(p, []byte(`{"items":[{"tokens":2},{"tokens":3}],"enabled":false,"mode":"slow"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Amount != 5 || s.Facts["enabled"] != false || s.Facts["mode"] != "slow" {
		t.Fatalf("%+v", s)
	}
	for _, input := range []string{`{"items":[{"tokens":2},{}]}`, `{"items":[],"enabled":"false"}`, `{"items":[],"mode":"FAST"}`} {
		if _, err := Estimate(p, []byte(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	p.Fields[0].RequestPath = "items.#"
	s, err = Estimate(p, []byte(`{"items":[{},{}]}`))
	if err != nil || s.Amount != 2 {
		t.Fatalf("count: %+v %v", s, err)
	}
}

func TestValidateAndSelect(t *testing.T) {
	p := testProfile()
	p.Currency = "CNY"
	fallback := p
	fallback.Models = nil
	if err := Validate([]Profile{fallback, p}); err != nil {
		t.Fatal(err)
	}
	profiles := []Profile{fallback, p}
	if Select(profiles, "video") != &profiles[1] || Select(profiles, "other") != &profiles[0] {
		t.Fatal("incorrect model selection")
	}
	if Select([]Profile{p}, "other") != nil {
		t.Fatal("unexpected model match")
	}
	for _, mutate := range []func(*Profile){
		func(p *Profile) { p.Currency = "EUR" },
		func(p *Profile) { p.Fields[0].Type = "bad" },
		func(p *Profile) { p.Fields[0].RequestPath = "items.#(x)" },
		func(p *Profile) { p.Fields[0].Divide = -1 },
		func(p *Profile) { p.Fields[0].Default = "1" },
		func(p *Profile) { p.Fields = append(p.Fields, p.Fields[0]) },
		func(p *Profile) { p.Expression = `v1: u("missing")` },
	} {
		q := testProfile()
		mutate(&q)
		if err := Validate([]Profile{q}); err == nil {
			t.Fatalf("accepted invalid profile: %+v", q)
		}
	}
	if err := Validate([]Profile{p, p}); err == nil {
		t.Fatal("accepted duplicate model")
	}
}

func TestSourceFallbackAndResponseValidation(t *testing.T) {
	p := testProfile()
	p.Fields[0].RequestDivide = 10
	p.Fields[0].Default = float64(0)
	s, err := Estimate(p, []byte(`{}`))
	if err != nil || s.Amount != 0 {
		t.Fatalf("zero default: %+v %v", s, err)
	}
	s, err = Estimate(p, []byte(`{"input":{"duration":120}}`))
	if err != nil || s.Amount != 12 {
		t.Fatalf("request divisor: %+v %v", s, err)
	}
	zero, err := Complete(s, []byte(`{"usage":{"duration":0}}`))
	if err != nil || zero.Amount != 0 {
		t.Fatalf("zero response: %+v %v", zero, err)
	}
	for _, body := range []string{`{"usage":{"duration":"0"}}`, `{"usage":{"duration":null}}`, `{"usage":{"duration":61000}}`, `{`} {
		if _, err := Complete(s, []byte(body)); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
	p.Fields[0].Default = nil
	p.Fields[0].RequestPath = ""
	if _, err := Estimate(p, []byte(`{}`)); err == nil {
		t.Fatal("response-only field produced free estimate")
	}
}

func TestTaskPriceSaveSmokeAndRuntimeUseDifferentFacts(t *testing.T) {
	profile := testProfile()
	profile.Expression = `tier("seconds", 12 / u("seconds"))`
	if err := Validate([]Profile{profile}); err == nil || !strings.Contains(err.Error(), "zero") {
		t.Fatalf("Validate() = %v, want smoke error for zero seconds", err)
	}
	if _, err := Estimate(profile, []byte(`{"input":{"duration":0}}`)); err == nil || !strings.Contains(err.Error(), "zero") {
		t.Fatalf("Estimate(zero seconds) = %v, want evaluation error", err)
	}
	snapshot, err := Estimate(profile, []byte(`{"input":{"duration":2000}}`))
	if err != nil || snapshot == nil || snapshot.Amount != 6 || snapshot.Tier != "seconds" {
		t.Fatalf("Estimate(two seconds) = (%+v, %v), want six with matching tier", snapshot, err)
	}
	for _, tc := range []struct {
		name, body string
		amount     float64
	}{
		{"absent reading", `{}`, 6},
		{"same reading", `{"usage":{"duration":2000}}`, 6},
		{"changed reading", `{"usage":{"duration":4000}}`, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			completed, err := Complete(snapshot, []byte(tc.body))
			if err != nil || completed == nil || completed.Amount != tc.amount || completed.Tier != "seconds" {
				t.Fatalf("Complete() = (%+v, %v), want %v with matching tier", completed, err, tc.amount)
			}
		})
	}
	if _, err := Complete(snapshot, []byte(`{"usage":{"duration":0}}`)); err == nil || !strings.Contains(err.Error(), "zero") {
		t.Fatalf("Complete(zero seconds) = %v, want evaluation error", err)
	}
}

func TestTaskPriceRuntimeKeepsStaticValidation(t *testing.T) {
	request := []byte(`{"input":{"duration":2000}}`)
	for _, mutate := range []func(*Profile){
		func(p *Profile) { p.Fields[0].ResponsePath = "usage.[invalid]" },
		func(p *Profile) { p.Expression = `true ? 2 : u("undeclared")` },
	} {
		profile := testProfile()
		good, err := Estimate(profile, request)
		if err != nil {
			t.Fatal(err)
		}
		mutate(&profile)
		if _, err := Estimate(profile, request); err == nil {
			t.Errorf("Estimate() accepted invalid profile: %+v", profile)
		}
		good.Profile = profile
		if _, err := Complete(good, []byte(`{}`)); err == nil {
			t.Errorf("Complete() accepted invalid snapshot profile: %+v", profile)
		}
	}
}

func TestTaskPriceDeclaredUnitLimits(t *testing.T) {
	for _, tc := range []struct {
		name, unit string
		maxSeconds int
		limit      float64
	}{
		{"count", "count", 0, 128},
		{"default seconds", "second", 0, 3600},
		{"configured seconds", "second", 5_529_600, 5_529_600},
		{"token", "token", 0, 2_147_483_647},
		{"credit", "credit", 0, 2_147_483_647},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := testProfile()
			field := &profile.Fields[0]
			field.Unit, field.MaxSeconds, field.Divide = tc.unit, tc.maxSeconds, 2
			request := func(n float64) []byte {
				return fmt.Appendf(nil, `{"input":{"duration":%.1f}}`, 2*n)
			}
			response := func(n float64) []byte {
				return fmt.Appendf(nil, `{"usage":{"duration":%.1f}}`, 2*n)
			}
			snapshot, err := Estimate(profile, request(tc.limit))
			if err != nil || snapshot == nil || snapshot.Amount != tc.limit {
				t.Fatalf("Estimate(limit) = (%+v, %v), want %v", snapshot, err, tc.limit)
			}
			completed, err := Complete(snapshot, response(tc.limit-0.5))
			if err != nil || completed == nil || completed.Amount != tc.limit-0.5 {
				t.Fatalf("Complete(limit - 0.5) = (%+v, %v), want %v", completed, err, tc.limit-0.5)
			}
			if _, err := Estimate(profile, request(tc.limit+0.5)); err == nil {
				t.Error("Estimate() accepted an above-limit reading")
			}
			if _, err := Complete(snapshot, response(tc.limit+0.5)); err == nil {
				t.Error("Complete() accepted an above-limit reading")
			}
			field.Default = tc.limit + 0.5
			if err := Validate([]Profile{profile}); err == nil {
				t.Error("Validate() accepted an above-limit default")
			}
		})
	}
	profile := testProfile()
	profile.Fields[0].MaxSeconds = 5_529_601
	if err := Validate([]Profile{profile}); err == nil {
		t.Error("Validate() accepted an above-limit max_seconds")
	}
	profile.Fields[0].Unit, profile.Fields[0].MaxSeconds = "", 0
	snapshot, err := Estimate(profile, []byte(`{"input":{"duration":5000000}}`))
	if err != nil || snapshot == nil || snapshot.Amount != 5000 {
		t.Fatalf("Estimate(unitless) = (%+v, %v), want 5000", snapshot, err)
	}
}
