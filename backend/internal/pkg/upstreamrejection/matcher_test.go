package upstreamrejection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func testRule() Rule {
	return Rule{ID: 1, Version: 7, Enabled: true, Mode: MatchAll, StatusCodes: []int{403}}
}

func testObservation(status int, body string) Observation {
	// Entirely fabricated fixture data; SourceProvider exercises the input
	// contract and is not evidence of a live or authenticated provider response.
	return Observation{Source: SourceProvider, ResponseReceived: true,
		HTTPStatus: status, Body: []byte(body), BodyState: BodyComplete}
}

func mustMatcher(t *testing.T, rules ...Rule) *Matcher {
	t.Helper()
	m, err := New(rules)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMatcherConditionSemantics(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     MatchMode
		codes    []int
		ranges   []StatusRange
		keywords []string
		status   int
		body     string
		matched  bool
		codeHit  bool
		keyword  int
	}{
		{name: "exact", mode: MatchAll, codes: []int{403}, status: 403, matched: true, codeHit: true, keyword: -1},
		{name: "exact miss", mode: MatchAny, codes: []int{403}, status: 402},
		{name: "range lower", mode: MatchAll, ranges: []StatusRange{{500, 504}}, status: 500, matched: true, codeHit: true, keyword: -1},
		{name: "range upper", mode: MatchAll, ranges: []StatusRange{{500, 504}}, status: 504, matched: true, codeHit: true, keyword: -1},
		{name: "below range", mode: MatchAny, ranges: []StatusRange{{500, 504}}, status: 499},
		{name: "above range", mode: MatchAny, ranges: []StatusRange{{500, 504}}, status: 505},
		{name: "exact and ranges OR", mode: MatchAll, codes: []int{403}, ranges: []StatusRange{{500, 504}}, status: 502, matched: true, codeHit: true, keyword: -1},
		{name: "single value range", mode: MatchAll, ranges: []StatusRange{{403, 403}}, status: 403, matched: true, codeHit: true, keyword: -1},
		{name: "minimum error", mode: MatchAll, ranges: []StatusRange{{400, 599}}, status: 400, matched: true, codeHit: true, keyword: -1},
		{name: "maximum error", mode: MatchAll, ranges: []StatusRange{{400, 599}}, status: 599, matched: true, codeHit: true, keyword: -1},
		{name: "keyword only OR", mode: MatchAll, keywords: []string{"absent", "POLICY"}, status: 403, body: "a policy error", matched: true, keyword: 1},
		{name: "first keyword index", mode: MatchAny, keywords: []string{"error", "policy"}, status: 403, body: "policy error", matched: true, keyword: 0},
		{name: "unicode case", mode: MatchAny, keywords: []string{"ÉCHEC"}, status: 400, body: "échec", matched: true, keyword: 0},
		{name: "literal not regex", mode: MatchAny, keywords: []string{"err.*"}, status: 403, body: "error"},
		{name: "keyword whitespace preserved", mode: MatchAny, keywords: []string{" policy "}, status: 403, body: "policy"},
		{name: "all both", mode: MatchAll, codes: []int{403}, keywords: []string{"policy"}, status: 403, body: "POLICY", matched: true, codeHit: true, keyword: 0},
		{name: "all missing keyword", mode: MatchAll, codes: []int{403}, keywords: []string{"policy"}, status: 403, body: "other"},
		{name: "all missing code", mode: MatchAll, codes: []int{403}, keywords: []string{"policy"}, status: 500, body: "policy"},
		{name: "any status alone", mode: MatchAny, codes: []int{403}, keywords: []string{"policy"}, status: 403, body: "other", matched: true, codeHit: true, keyword: -1},
		{name: "any keyword alone", mode: MatchAny, codes: []int{403}, keywords: []string{"policy"}, status: 500, body: "policy", matched: true, keyword: 0},
		{name: "any neither", mode: MatchAny, codes: []int{403}, keywords: []string{"policy"}, status: 500, body: "other"},
		{name: "ordinary success", mode: MatchAny, keywords: []string{"policy"}, status: 200, body: "policy discussion"},
		{name: "SSE semantic status is not HTTP", mode: MatchAny, codes: []int{403}, keywords: []string{"policy"}, status: 200, body: `data: {"error":"policy","status":403}`},
		{name: "redirect", mode: MatchAny, keywords: []string{"policy"}, status: 302, body: "policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := testRule()
			rule.Mode, rule.StatusCodes, rule.StatusRanges, rule.Keywords = tc.mode, tc.codes, tc.ranges, tc.keywords
			got, ok, err := mustMatcher(t, rule).Match(testObservation(tc.status, tc.body))
			if err != nil || ok != tc.matched {
				t.Fatalf("matched=%v error=%v; want matched=%v", ok, err, tc.matched)
			}
			if !ok {
				if got != (Match{}) {
					t.Fatal("unmatched result must be empty")
				}
				return
			}
			want := Match{RuleID: 1, RuleVersion: 7, HTTPStatus: tc.status,
				BodyState: BodyComplete, StatusMatched: tc.codeHit, KeywordIndex: tc.keyword}
			if got != want {
				t.Fatalf("got %+v; want %+v", got, want)
			}
		})
	}
}

func TestMatcherProvenanceFailsClosed(t *testing.T) {
	rule := testRule()
	rule.Mode, rule.StatusCodes, rule.Keywords = MatchAny, []int{403, 502, 504}, []string{"policy"}
	m := mustMatcher(t, rule)
	for _, status := range []int{403, 502, 504} {
		for _, source := range []Source{SourceUnknown, SourceSynthetic, SourceProvider} {
			for _, received := range []bool{false, true} {
				in := testObservation(status, "policy")
				in.Source, in.ResponseReceived = source, received
				got, ok, err := m.Match(in)
				want := source == SourceProvider && received
				if err != nil || ok != want || (!ok && got != (Match{})) {
					t.Fatalf("status=%d source=%q received=%v: matched=%v error=%v", status, source, received, ok, err)
				}
			}
		}
	}
	if got, ok, err := m.Match(Observation{}); err != nil || ok || got != (Match{}) {
		t.Fatal("zero observation must not match")
	}
	// Untrusted/absent evidence is discarded before looking at apparent body
	// or status metadata. None of these values can manufacture eligibility.
	for _, source := range []Source{SourceUnknown, SourceSynthetic, SourceProvider} {
		in := Observation{Source: source, ResponseReceived: source != SourceProvider,
			HTTPStatus: -1, BodyState: "untrusted", Body: make([]byte, MaxBodyBytes+1)}
		if got, ok, err := m.Match(in); err != nil || ok || got != (Match{}) {
			t.Fatal("ineligible provenance must discard apparent evidence")
		}
	}
}

func TestMatcherIncompleteContent(t *testing.T) {
	for _, state := range []BodyState{BodyUnknown, BodyComplete, BodyTruncated, BodyReadError} {
		for _, mode := range []MatchMode{MatchAny, MatchAll} {
			for _, withStatus := range []bool{false, true} {
				rule := testRule()
				rule.Mode, rule.Keywords = mode, []string{"policy"}
				if !withStatus {
					rule.StatusCodes = nil
				}
				in := testObservation(403, "policy")
				in.BodyState = state
				got, ok, err := mustMatcher(t, rule).Match(in)
				want := state == BodyComplete || (withStatus && mode == MatchAny)
				if err != nil || ok != want {
					t.Fatalf("state=%q mode=%q status=%v: matched=%v error=%v", state, mode, withStatus, ok, err)
				}
				if ok && (got.BodyState != state || (state != BodyComplete && got.KeywordIndex != -1)) {
					t.Fatal("incomplete content must not produce keyword evidence")
				}
			}
		}
		// Status-only conditions remain independent of body integrity.
		in := testObservation(403, "")
		in.BodyState = state
		if got, ok, err := mustMatcher(t, testRule()).Match(in); err != nil || !ok || got.KeywordIndex != -1 {
			t.Fatal("status-only rule should match without content")
		}
	}
	rule := testRule()
	rule.Mode, rule.Keywords = MatchAny, []string{"policy"}
	for _, body := range []string{"", "policy\xff"} {
		in := testObservation(403, body)
		got, ok, err := mustMatcher(t, rule).Match(in)
		if err != nil || !ok || got.KeywordIndex != -1 || !got.StatusMatched {
			t.Fatal("empty/non-UTF-8 body must only provide status evidence")
		}
		rule.Mode = MatchAll
		if _, ok, err := mustMatcher(t, rule).Match(in); err != nil || ok {
			t.Fatal("all must not treat invalid text as keyword evidence")
		}
		rule.Mode = MatchAny
	}
}

func TestMatcherStableFirstEnabledRule(t *testing.T) {
	a, b, c, disabled := testRule(), testRule(), testRule(), testRule()
	a.ID, a.Priority = 9, 2
	b.ID, b.Priority = 4, 2
	c.ID, c.Priority = 8, 1
	disabled.ID, disabled.Priority, disabled.Enabled = 1, 0, false
	for _, rules := range [][]Rule{{a, b, disabled}, {disabled, b, a}, {b, a, disabled}} {
		m := mustMatcher(t, rules...)
		for i := 0; i < 3; i++ {
			got, ok, err := m.Match(testObservation(403, ""))
			if err != nil || !ok || got.RuleID != b.ID {
				t.Fatalf("same priority must select lowest enabled ID: %+v %v", got, err)
			}
		}
	}
	got, ok, err := mustMatcher(t, a, b, c, disabled).Match(testObservation(403, ""))
	if err != nil || !ok || got.RuleID != c.ID {
		t.Fatal("priority must precede ID")
	}
	c.StatusCodes = []int{500}
	got, ok, err = mustMatcher(t, c, a, b).Match(testObservation(403, ""))
	if err != nil || !ok || got.RuleID != b.ID {
		t.Fatal("earlier nonmatching rule must not stop selection")
	}
	for _, m := range []*Matcher{nil, {}, mustMatcher(t), mustMatcher(t, disabled)} {
		for _, in := range []Observation{testObservation(403, ""), {Source: "invalid"}} {
			if got, ok, err := m.Match(in); err != nil || ok || got != (Match{}) {
				t.Fatal("nil, zero, empty and disabled snapshots must match nothing without input processing")
			}
		}
	}
}

func TestNewRejectsInvalidRules(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Rule)
	}{
		{"zero ID", func(r *Rule) { r.ID = 0 }},
		{"negative ID", func(r *Rule) { r.ID = -1 }},
		{"zero version", func(r *Rule) { r.Version = 0 }},
		{"negative version", func(r *Rule) { r.Version = -1 }},
		{"negative priority", func(r *Rule) { r.Priority = -1 }},
		{"priority limit", func(r *Rule) { r.Priority = MaxPriority + 1 }},
		{"missing mode", func(r *Rule) { r.Mode = "" }},
		{"invalid mode", func(r *Rule) { r.Mode = "AND" }},
		{"no conditions", func(r *Rule) { r.StatusCodes = nil }},
		{"success status", func(r *Rule) { r.StatusCodes = []int{200} }},
		{"status below bound", func(r *Rule) { r.StatusCodes = []int{399} }},
		{"status above bound", func(r *Rule) { r.StatusCodes = []int{600} }},
		{"duplicate status", func(r *Rule) { r.StatusCodes = []int{403, 403} }},
		{"reversed range", func(r *Rule) { r.StatusRanges = []StatusRange{{504, 500}} }},
		{"range below bound", func(r *Rule) { r.StatusRanges = []StatusRange{{399, 400}} }},
		{"range above bound", func(r *Rule) { r.StatusRanges = []StatusRange{{599, 600}} }},
		{"shared range endpoint", func(r *Rule) { r.StatusRanges = []StatusRange{{500, 502}, {502, 504}} }},
		{"exact in range", func(r *Rule) { r.StatusRanges = []StatusRange{{400, 404}} }},
		{"too many codes", func(r *Rule) { r.StatusCodes = make([]int, MaxStatusConditions+1) }},
		{"too many ranges", func(r *Rule) { r.StatusRanges = make([]StatusRange, MaxStatusConditions+1) }},
		{"combined status limit", func(r *Rule) { r.StatusRanges = make([]StatusRange, MaxStatusConditions) }},
		{"empty keyword", func(r *Rule) { r.Keywords = []string{""} }},
		{"whitespace keyword", func(r *Rule) { r.Keywords = []string{" \t\n\u3000"} }},
		{"duplicate keyword", func(r *Rule) { r.Keywords = []string{"Policy", "POLICY"} }},
		{"invalid UTF-8 keyword", func(r *Rule) { r.Keywords = []string{"private-fixture\xff"} }},
		{"long keyword", func(r *Rule) { r.Keywords = []string{strings.Repeat("s", MaxKeywordBytes+1)} }},
		{"too many keywords", func(r *Rule) { r.Keywords = make([]string, MaxKeywords+1) }},
		{"invalid disabled rule", func(r *Rule) { r.Enabled, r.Mode = false, "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := testRule()
			tc.change(&rule)
			m, err := New([]Rule{rule})
			if err == nil || m != nil {
				t.Fatal("invalid snapshot must return an error and no matcher")
			}
			if strings.Contains(err.Error(), "private-fixture") {
				t.Fatal("validation error leaked keyword content")
			}
		})
	}
	rule := testRule()
	duplicate := rule
	duplicate.Enabled = false
	if m, err := New([]Rule{rule, duplicate}); err == nil || m != nil {
		t.Fatal("duplicate IDs, including disabled rules, must be rejected")
	}
	if m, err := New(make([]Rule, MaxRules+1)); err == nil || m != nil {
		t.Fatal("rule count must be bounded")
	}
	invalid := testRule()
	invalid.ID, invalid.Mode = 2, ""
	if m, err := New([]Rule{testRule(), invalid}); err == nil || m != nil {
		t.Fatal("invalid later rule must not leave a partially usable snapshot")
	}
}

func TestMatcherInputValidationAndBounds(t *testing.T) {
	m := mustMatcher(t, testRule())
	for _, change := range []func(*Observation){
		func(o *Observation) { o.Source = "unrecognized-private-fixture" },
		func(o *Observation) { o.HTTPStatus = 0 },
		func(o *Observation) { o.HTTPStatus = 99 },
		func(o *Observation) { o.HTTPStatus = 600 },
		func(o *Observation) { o.BodyState = "unrecognized-private-fixture" },
		func(o *Observation) { o.Body = bytes.Repeat([]byte("s"), MaxBodyBytes+1) },
	} {
		in := testObservation(403, "private-fixture")
		change(&in)
		got, ok, err := m.Match(in)
		if err == nil || ok || got != (Match{}) {
			t.Fatal("invalid input must return an error and no match")
		}
		if strings.Contains(err.Error(), "private-fixture") {
			t.Fatal("input validation error leaked content")
		}
	}
	rule := testRule()
	rule.StatusCodes, rule.Keywords = nil, []string{strings.Repeat("k", MaxKeywordBytes)}
	for i := 1; i < MaxKeywords; i++ {
		rule.Keywords = append(rule.Keywords, fmt.Sprintf("term-%d", i))
	}
	rule.Priority = MaxPriority
	in := testObservation(403, strings.Repeat("x", MaxBodyBytes-MaxKeywordBytes)+rule.Keywords[0])
	got, ok, err := mustMatcher(t, rule).Match(in)
	if err != nil || !ok || got.KeywordIndex != 0 {
		t.Fatal("maximum body/keyword sizes and tail match must be accepted")
	}
	rules := make([]Rule, MaxRules)
	for i := range rules {
		rules[i] = testRule()
		rules[i].ID = int64(i + 1)
		rules[i].StatusCodes = make([]int, MaxStatusConditions)
		for j := range rules[i].StatusCodes {
			rules[i].StatusCodes[j] = 400 + j
		}
	}
	m = mustMatcher(t, rules...)
	if got, ok, err := m.Match(testObservation(431, "")); err != nil || !ok || got.RuleID != 1 {
		t.Fatal("maximum rule/status counts must be accepted")
	}
}

func TestMatcherOwnsSnapshotAndDoesNotMutateInputs(t *testing.T) {
	rule := testRule()
	rule.StatusRanges, rule.Keywords = []StatusRange{{500, 504}}, []string{"POLICY", "absent"}
	other := testRule()
	other.ID, other.Priority = 2, 5
	rules := []Rule{other, rule}
	original := []Rule{other, rule}
	original[0].StatusCodes = append([]int(nil), other.StatusCodes...)
	original[1].StatusCodes = append([]int(nil), rule.StatusCodes...)
	original[1].StatusRanges = append([]StatusRange(nil), rule.StatusRanges...)
	original[1].Keywords = append([]string(nil), rule.Keywords...)
	m := mustMatcher(t, rules...)
	in := testObservation(502, "POLICY private-response-fixture")
	bodyBefore := append([]byte(nil), in.Body...)
	before, ok, err := m.Match(in)
	if err != nil || !ok || before.KeywordIndex != 0 {
		t.Fatal("fixture must match")
	}
	if !reflect.DeepEqual(rules, original) || !bytes.Equal(in.Body, bodyBefore) {
		t.Fatal("construction/matching must not sort or modify caller inputs")
	}
	rules[1].ID, rules[1].Version, rules[1].Enabled, rules[1].Priority = 99, 99, false, 99
	rules[1].StatusCodes[0] = 401
	rules[1].StatusRanges[0] = StatusRange{510, 511}
	rules[1].Keywords[0] = "changed"
	after, ok, err := m.Match(in)
	if err != nil || !ok || after != before {
		t.Fatal("caller rule mutation changed compiled snapshot")
	}
	// Results expose only fixed metadata. Check the field contract as well as
	// serialization so a future raw body/keyword field cannot silently leak.
	typ := reflect.TypeOf(before)
	allowed := map[string]bool{"RuleID": true, "RuleVersion": true, "HTTPStatus": true,
		"BodyState": true, "StatusMatched": true, "KeywordIndex": true}
	for i := 0; i < typ.NumField(); i++ {
		if !allowed[typ.Field(i).Name] {
			t.Fatalf("unexpected match output field %s", typ.Field(i).Name)
		}
	}
	raw, err := json.Marshal(before)
	if err != nil || bytes.Contains(raw, []byte("private-response-fixture")) || bytes.Contains(raw, []byte("POLICY")) {
		t.Fatal("match result must not include response or keyword text")
	}
	for i := range in.Body {
		in.Body[i] = 'x'
	}
	if before != after {
		t.Fatal("caller body mutation changed a previously returned result")
	}
}
