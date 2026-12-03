package modeltrace

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPinnedBankMetadata(t *testing.T) {
	metadata, err := BankMetadata()
	if err != nil {
		t.Fatal(err)
	}
	if metadata.SHA256 != "b7231b406e29fe48d938f651d01f202e4f20b22a2ffa8548a97c92ebd335dc16" || metadata.DetectorSHA256 != "cb82e71c137b41d31f3cad761801278b8f0b201d9837d094eabcd07568ab4187" || metadata.SourceCommit != SourceCommit || len(metadata.Models) != 80 {
		t.Fatal("embedded snapshot mismatch")
	}
	for _, id := range []string{"claude-fable-5.2", "glm-5.4", "kimi-k3.1-pro", "gpt-6.2-astra"} {
		if !slices.Contains(metadata.Models, id) {
			t.Fatalf("missing %s", id)
		}
	}
	metadata.Models[0] = "mutated"
	again, _ := BankMetadata()
	if again.Models[0] == "mutated" {
		t.Fatal("metadata aliases shared state")
	}
}

func TestLongestNumberRunAndAcceptanceBoundary(t *testing.T) {
	for _, tt := range []struct {
		text string
		want []int
	}{
		{"requested 300 numbers: 1, 2, 355, 356, 0, 17 explanation 9, 8", []int{1, 2, 355, 17}},
		{"甲 1 2 乙 3 4", []int{1, 2}},
		{"999999999999999999999999999999999 355 0 356", []int{355}},
		{"refused", nil},
	} {
		if got := ParseNumbers(tt.text); !slices.Equal(got, tt.want) {
			t.Fatalf("ParseNumbers(%q)=%v", tt.text, got)
		}
	}
	if MinimumNumbers(300) != 165 || MinimumNumbers(0) != 80 || MinimumNumbers(301) != 166 {
		t.Fatal("validity threshold")
	}
	if _, err := Analyze([]Output{{Text: strings.Repeat("17,", 164), ExpectedCount: 300}}); err == nil {
		t.Fatal("short output accepted")
	}
	if _, err := Analyze([]Output{{Text: strings.Repeat("17,", 165), ExpectedCount: 300}}); err != nil {
		t.Fatal(err)
	}
}

func TestThreeIndependentChallenges(t *testing.T) {
	challenges, err := Challenges()
	if err != nil {
		t.Fatal(err)
	}
	if len(challenges) != 3 {
		t.Fatal("expected three challenges")
	}
	lengths, ids := map[int]bool{}, map[string]bool{}
	for _, c := range challenges {
		if c.ExpectedCount < 292 || c.ExpectedCount > 332 || lengths[c.ExpectedCount] || ids[c.ID] {
			t.Fatal("duplicate or out-of-range challenge")
		}
		if !strings.Contains(c.Prompt, "355") || !strings.Contains(c.Prompt, "Python") || strings.Contains(c.Prompt, "HTML") {
			t.Fatal("invalid multilingual challenge")
		}
		lengths[c.ExpectedCount], ids[c.ID] = true, true
	}
}

type parityCase struct {
	Name     string   `json:"name"`
	Outputs  []Output `json:"outputs"`
	Expected struct {
		Prediction  string      `json:"prediction"`
		Probability *float64    `json:"probability"`
		Decision    string      `json:"decision"`
		Results     []Candidate `json:"results"`
	} `json:"expected"`
}

func parityCases(t *testing.T) []parityCase {
	t.Helper()
	data, err := os.ReadFile("testdata/lm-detector-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		SourceCommit string       `json:"source_commit"`
		Cases        []parityCase `json:"cases"`
	}
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.SourceCommit != SourceCommit || len(f.Cases) < 7 {
		t.Fatal("incomplete parity fixture")
	}
	return f.Cases
}
func equalProbability(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return !math.IsNaN(*a) && math.Abs(*a-*b) < 1e-6
}
func TestPinnedPythonSDKParity(t *testing.T) {
	// Public training answers check implementation parity, not independent accuracy.
	for _, tt := range parityCases(t) {
		t.Run(tt.Name, func(t *testing.T) {
			a, err := Analyze(tt.Outputs)
			if err != nil {
				t.Fatal(err)
			}
			if a.Prediction != tt.Expected.Prediction || a.Decision != tt.Expected.Decision || !equalProbability(a.Probability, tt.Expected.Probability) || len(a.Candidates) != len(tt.Expected.Results) {
				t.Fatalf("unexpected attribution: %+v", a)
			}
			for i, c := range a.Candidates {
				want := tt.Expected.Results[i]
				if c.Model != want.Model || !equalProbability(c.Probability, want.Probability) {
					t.Fatalf("candidate %d differs: %+v / %+v", i, c, want)
				}
			}
			if a.Probability == nil {
				if len(a.Families) != 0 {
					t.Fatal("uncalibrated family probabilities")
				}
				return
			}
			total := 0.0
			for _, c := range a.Families {
				total += *c.Probability
			}
			if math.Abs(total-1) > 1e-12 {
				t.Fatal("family probabilities must sum to one")
			}
		})
	}
}
func TestExtraNumbersAreNotScored(t *testing.T) {
	outputs := parityCases(t)[0].Outputs
	original, err := Analyze(outputs)
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range outputs {
		numbers := ParseNumbers(o.Text)
		if len(numbers) < o.ExpectedCount {
			t.Fatal("fixture is too short")
		}
		var b strings.Builder
		for _, n := range numbers[:o.ExpectedCount] {
			fmtValue, _ := json.Marshal(n)
			_, _ = b.Write(fmtValue)
			_ = b.WriteByte(',')
		}
		outputs[i].Text = b.String() + strings.Repeat("17,", 1000)
	}
	capped, err := Analyze(outputs)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, capped) {
		t.Fatal("extra numbers changed ranking")
	}
}
