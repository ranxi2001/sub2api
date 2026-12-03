// Package modeltrace adapts the pinned lm-detector offline scorer to the admin API.
package modeltrace

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/pkg/modeltrace/internal/lmfpd"
	"math"
	"sort"
	"sync"
)

const SourceCommit = "59ce13d1d206f29d980a9c2f8e494d7dee36402a"
const Algorithm = "lm-detector-shared-detector-v2"

//go:embed data/unified_bank.json
var bankJSON []byte

//go:embed data/shared_detector.bin
var detectorBytes []byte

//go:embed data/manifest.json
var manifestJSON []byte

type Metadata struct {
	SourceCommit     string   `json:"source_commit"`
	SourceRepository string   `json:"source_repository"`
	SHA256           string   `json:"sha256"`
	DetectorSHA256   string   `json:"detector_sha256"`
	BuiltAt          string   `json:"built_at"`
	Algorithm        string   `json:"algorithm"`
	Models           []string `json:"models"`
}
type Challenge = lmfpd.Challenge
type Output = lmfpd.Output

type Candidate struct {
	Model       string   `json:"model"`
	Family      string   `json:"family"`
	Probability *float64 `json:"probability"`
}
type Analysis struct {
	Prediction        string      `json:"prediction"`
	Probability       *float64    `json:"probability"`
	ProbabilityStatus string      `json:"probability_status"`
	Decision          string      `json:"decision"`
	UsedOutputs       int         `json:"used_outputs"`
	Candidates        []Candidate `json:"candidates"`
	Families          []Candidate `json:"families"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type loadedDetector struct {
	detector *lmfpd.Detector
	metadata Metadata
}

var loadDetector = sync.OnceValues(func() (*loadedDetector, error) {
	var manifest struct {
		SourceCommit     string `json:"source_commit"`
		SourceRepository string `json:"source_repository"`
		BankSHA256       string `json:"bank_sha256"`
		DetectorSHA256   string `json:"detector_sha256"`
		Models           int    `json:"models"`
	}
	var bank struct {
		BuiltAt string `json:"built_at"`
		Models  []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(manifestJSON, &manifest); err != nil {
		return nil, err
	}
	if manifest.SourceCommit != SourceCommit || digest(bankJSON) != manifest.BankSHA256 || digest(detectorBytes) != manifest.DetectorSHA256 {
		return nil, fmt.Errorf("embedded lm-detector data checksum mismatch")
	}
	if err := json.Unmarshal(bankJSON, &bank); err != nil {
		return nil, err
	}
	if len(bank.Models) != manifest.Models {
		return nil, fmt.Errorf("embedded lm-detector model count mismatch")
	}
	detector, err := lmfpd.New(bankJSON, detectorBytes)
	if err != nil {
		return nil, err
	}
	models := make([]string, len(bank.Models))
	for i, m := range bank.Models {
		models[i] = m.ID
	}
	return &loadedDetector{detector: detector, metadata: Metadata{SourceCommit: SourceCommit, SourceRepository: manifest.SourceRepository, SHA256: manifest.BankSHA256,
		DetectorSHA256: manifest.DetectorSHA256, BuiltAt: bank.BuiltAt, Algorithm: Algorithm, Models: models}}, nil
})

func BankMetadata() (Metadata, error) {
	loaded, err := loadDetector()
	if err != nil {
		return Metadata{}, err
	}
	metadata := loaded.metadata
	metadata.Models = append([]string(nil), metadata.Models...)
	return metadata, err
}
func ParseNumbers(text string) []int   { return lmfpd.ParseNumbers(text) }
func MinimumNumbers(expected int) int  { return max(80, int(math.Ceil(float64(expected)*.55))) }
func Challenges() ([]Challenge, error) { return lmfpd.GenerateChallenges(3) }

// Analyze keeps the admin result shape. One or two answers have rankings but no
// calibrated probabilities; sequence rejection never receives candidates.
func Analyze(outputs []Output) (*Analysis, error) {
	loaded, err := loadDetector()
	if err != nil {
		return nil, err
	}
	a, err := loaded.detector.Analyze(outputs, false)
	if err != nil {
		return nil, err
	}
	if a.UsedOutputs == 0 {
		return nil, fmt.Errorf("no valid lm-detector outputs")
	}
	result := &Analysis{Prediction: a.Prediction, Probability: a.Probability, ProbabilityStatus: a.ProbabilityStatus,
		Decision: a.Decision, UsedOutputs: a.UsedOutputs, Candidates: []Candidate{}, Families: []Candidate{}}
	families := make(map[string]float64)
	for _, c := range a.Results {
		result.Candidates = append(result.Candidates, Candidate{Model: c.Model, Family: c.Family, Probability: c.Probability})
		if c.Probability != nil {
			families[c.Family] += *c.Probability
		}
	}
	for family, p := range families {
		result.Families = append(result.Families, Candidate{Family: family, Probability: &p})
	}
	sort.Slice(result.Families, func(i, j int) bool {
		if *result.Families[i].Probability == *result.Families[j].Probability {
			return result.Families[i].Family < result.Families[j].Family
		}
		return *result.Families[i].Probability > *result.Families[j].Probability
	})
	return result, nil
}
