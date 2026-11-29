package upstreamrejection

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// These are internal resource bounds, not administrator configuration policy.
const (
	MaxRules            = 128
	MaxStatusConditions = 32
	MaxKeywords         = 16
	MaxKeywordBytes     = 256
	MaxPriority         = 1_000_000
)

type MatchMode string

const (
	MatchAll MatchMode = "all" // AND between configured status/keyword categories
	MatchAny MatchMode = "any" // OR between configured status/keyword categories
)

// StatusRange is an inclusive interval of original HTTP error statuses.
type StatusRange struct {
	Min int
	Max int
}

// Rule is an internal rule snapshot with no monetary or persistence fields.
// StatusCodes and StatusRanges form one OR category. Keywords form another OR
// category of literal, case-insensitive substrings (strings.ToLower, no regex,
// tokenization or Unicode normalization). Mode is required even for one category.
type Rule struct {
	ID           int64
	Version      int64
	Enabled      bool
	Priority     int
	Mode         MatchMode
	StatusCodes  []int
	StatusRanges []StatusRange
	Keywords     []string
}

type compiledRule struct {
	id        int64
	version   int64
	priority  int
	mode      MatchMode
	hasStatus bool
	statuses  [200]bool // HTTP 400..599
	keywords  []string
}

// Matcher owns an immutable copy of enabled rules. Its zero/nil value matches
// nothing. Concurrent Match calls are safe if callers do not mutate their bodies.
type Matcher struct {
	rules []compiledRule
}

// Match contains only rule identity and condition metadata. It never includes
// response text, keyword text, byte offsets, or a billing/violation verdict.
type Match struct {
	RuleID        int64
	RuleVersion   int64
	HTTPStatus    int
	BodyState     BodyState
	StatusMatched bool
	// KeywordIndex is the first matching keyword's input index, or -1 when no
	// keyword matched (including incomplete/unknown/non-UTF-8 body evidence).
	KeywordIndex int
}

// New validates the entire snapshot, including disabled rules, and sorts a copy
// by ascending Priority then ascending ID. Cross-rule overlap is allowed and
// resolved by this total order, independently of input order. Duplicate IDs and
// overlapping/duplicate status conditions within one rule are rejected.
func New(rules []Rule) (*Matcher, error) {
	if len(rules) > MaxRules {
		return nil, errors.New("too many rejection rules")
	}
	m := &Matcher{}
	ids := make(map[int64]struct{}, len(rules))
	for i, rule := range rules {
		if _, exists := ids[rule.ID]; exists {
			return nil, fmt.Errorf("rule %d: duplicate ID", i)
		}
		ids[rule.ID] = struct{}{}
		compiled, err := compileRule(rule)
		if err != nil {
			// Do not echo caller-supplied keywords or response content.
			return nil, fmt.Errorf("rule %d: %w", i, err)
		}
		if rule.Enabled {
			m.rules = append(m.rules, compiled)
		}
	}
	sort.Slice(m.rules, func(i, j int) bool {
		if m.rules[i].priority != m.rules[j].priority {
			return m.rules[i].priority < m.rules[j].priority
		}
		return m.rules[i].id < m.rules[j].id
	})
	return m, nil
}

func compileRule(rule Rule) (compiledRule, error) {
	if rule.ID <= 0 || rule.Version <= 0 {
		return compiledRule{}, errors.New("positive ID and version are required")
	}
	if rule.Priority < 0 || rule.Priority > MaxPriority {
		return compiledRule{}, errors.New("priority is outside supported bounds")
	}
	if rule.Mode != MatchAll && rule.Mode != MatchAny {
		return compiledRule{}, errors.New("explicit all/any match mode is required")
	}
	if len(rule.StatusCodes) > MaxStatusConditions ||
		len(rule.StatusRanges) > MaxStatusConditions ||
		len(rule.StatusCodes)+len(rule.StatusRanges) > MaxStatusConditions {
		return compiledRule{}, errors.New("too many status conditions")
	}
	if len(rule.Keywords) > MaxKeywords {
		return compiledRule{}, errors.New("too many keywords")
	}
	cr := compiledRule{
		id: rule.ID, version: rule.Version, priority: rule.Priority, mode: rule.Mode,
		hasStatus: len(rule.StatusCodes)+len(rule.StatusRanges) > 0,
	}
	if !cr.hasStatus && len(rule.Keywords) == 0 {
		return compiledRule{}, errors.New("at least one status or keyword condition is required")
	}
	for _, code := range rule.StatusCodes {
		if code < 400 || code > 599 {
			return compiledRule{}, errors.New("status conditions must be in HTTP 400..599")
		}
		if cr.statuses[code-400] {
			return compiledRule{}, errors.New("overlapping status conditions")
		}
		cr.statuses[code-400] = true
	}
	for _, interval := range rule.StatusRanges {
		if interval.Min < 400 || interval.Max > 599 || interval.Min > interval.Max {
			return compiledRule{}, errors.New("invalid inclusive status range")
		}
		for code := interval.Min; code <= interval.Max; code++ {
			if cr.statuses[code-400] {
				return compiledRule{}, errors.New("overlapping status conditions")
			}
			cr.statuses[code-400] = true
		}
	}
	for _, keyword := range rule.Keywords {
		if len(keyword) > MaxKeywordBytes || !utf8.ValidString(keyword) || strings.TrimSpace(keyword) == "" {
			return compiledRule{}, errors.New("keywords must be nonblank bounded UTF-8 text")
		}
		lower := strings.ToLower(keyword)
		for _, existing := range cr.keywords {
			if lower == existing {
				return compiledRule{}, errors.New("duplicate case-insensitive keyword")
			}
		}
		cr.keywords = append(cr.keywords, lower)
	}
	return cr, nil
}

// Match selects at most one rule for one observation. Unknown/synthetic sources,
// absent responses and HTTP <400 never match. Status conditions can match even
// with incomplete content; keywords require a complete UTF-8 HTTP error body.
// It does not aggregate attempts or authorize any request-level action.
func (m *Matcher) Match(in Observation) (Match, bool, error) {
	if m == nil || len(m.rules) == 0 {
		return Match{}, false, nil
	}
	e, err := normalizeEvidence(in)
	if err != nil || !e.eligible {
		return Match{}, false, err
	}
	var bodyLower string
	bodyPrepared := false
	for _, rule := range m.rules {
		statusMatched := rule.hasStatus && rule.statuses[e.status-400]
		if rule.mode == MatchAll && rule.hasStatus && !statusMatched {
			continue
		}
		keywordIndex := -1
		if len(rule.keywords) > 0 && e.keywordsAllowed {
			if !bodyPrepared {
				bodyLower = strings.ToLower(string(in.Body))
				bodyPrepared = true
			}
			for i, keyword := range rule.keywords {
				if strings.Contains(bodyLower, keyword) {
					keywordIndex = i
					break
				}
			}
		}
		matched := statusMatched || keywordIndex >= 0
		if rule.mode == MatchAll {
			matched = (!rule.hasStatus || statusMatched) && (len(rule.keywords) == 0 || keywordIndex >= 0)
		}
		if matched {
			return Match{
				RuleID: rule.id, RuleVersion: rule.version,
				HTTPStatus: e.status, BodyState: e.bodyState,
				StatusMatched: statusMatched, KeywordIndex: keywordIndex,
			}, true, nil
		}
	}
	return Match{}, false, nil
}
