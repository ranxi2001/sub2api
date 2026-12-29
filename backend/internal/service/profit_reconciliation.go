package service

import (
	"fmt"
	"math"
	"sort"
	"strconv"
)

const (
	reconciliationSuspect  = 0.01
	reconciliationMismatch = 0.02
	reconciliationEpsilon  = 1e-9
	burnMinimumDays        = 3
	burnFactor             = 3
)

type ReconciliationUsage struct {
	Group, Channel, Account                    int64
	GroupName, ChannelName, AccountName, Model string
	Requests                                   int64
	Revenue, Standard, Cost                    float64
	Declared, Reported                         *float64
	Tokens                                     [3]int64
}

type ReconciliationWallet struct {
	Channel        int64
	Name, Currency string
	Amount         *float64
	HistoryDays    int
	Average        float64
}

// Segments always follow input, cache read, output order. Only independent
// upstream observations belong here. A total cannot be apportioned to segments.
type ReconciliationEvidence struct {
	Tokens  [3]*int64
	Charges [3]*float64
}

type ReconciliationSegment struct {
	Expected    *float64 `json:"expected"`
	Actual      *float64 `json:"actual"`
	Deviation   *float64 `json:"deviation"`
	Tokens      int64    `json:"tokens"`
	TokenRatio  *float64 `json:"token_ratio"`
	TokenStatus string   `json:"token_status"`
}

type ReconciliationRow struct {
	Dimension          string                  `json:"dimension"`
	Key                string                  `json:"dimension_key"`
	Name               string                  `json:"dimension_name"`
	Requests           int64                   `json:"requests"`
	Revenue            float64                 `json:"revenue"`
	Standard           float64                 `json:"standard"`
	Cost               float64                 `json:"expected_cost"`
	Profit             float64                 `json:"profit"`
	Margin             *float64                `json:"margin"`
	Actual             *float64                `json:"actual"`
	Currency           string                  `json:"currency,omitempty"`
	Deviation          *float64                `json:"deviation"`
	Status             string                  `json:"status"`
	Reason             string                  `json:"reason,omitempty"`
	Unlinked           bool                    `json:"unlinked,omitempty"`
	Unrecorded         bool                    `json:"unrecorded_suspect,omitempty"`
	Burn               *bool                   `json:"burn_anomaly"`
	Declared           *float64                `json:"declared_multiplier"`
	Effective          *float64                `json:"actual_multiplier"`
	PriceDeviation     *float64                `json:"price_deviation"`
	PriceStatus        string                  `json:"price_status,omitempty"`
	PriceCheck         string                  `json:"price_check,omitempty"`
	Segments           []ReconciliationSegment `json:"segments,omitempty"`
	declaredCost       float64
	missingDeclaration bool
	reported           float64
	incomplete         bool
	model              string
}

func reconNumber(n float64) *float64 { return &n }

func reconDelta(actual, expected float64) float64 {
	return math.Abs(actual-expected) / math.Max(expected, reconciliationEpsilon)
}

// Ignore representation noise at exact percent boundaries.
func reconExceeds(delta, limit float64) bool { return delta > limit+1e-12 }

func (r *ReconciliationRow) add(u ReconciliationUsage) {
	r.Requests += u.Requests
	r.Revenue += u.Revenue
	r.Standard += u.Standard
	r.Cost += u.Cost
	if u.Declared == nil {
		r.missingDeclaration = true
	} else {
		r.declaredCost += u.Standard * *u.Declared
	}
	if u.Reported == nil {
		r.incomplete = true
	} else {
		r.reported += *u.Reported
	}
}

func (r *ReconciliationRow) checkMultiplier() {
	r.PriceCheck, r.PriceStatus = "unavailable", "unavailable"
	if r.Actual == nil {
		return
	}
	r.PriceCheck = "aggregate_only"
	if r.Standard <= 0 {
		return
	}
	r.Effective = reconNumber(*r.Actual / r.Standard)
	if r.Declared == nil {
		return
	}
	r.PriceDeviation = reconNumber(reconDelta(*r.Effective, *r.Declared))
	r.PriceStatus = "ok"
	if reconExceeds(*r.PriceDeviation, reconciliationSuspect) {
		r.PriceStatus = "price_suspect"
	}
}

func (r *ReconciliationRow) checkWallet(w ReconciliationWallet) {
	r.Actual, r.Currency = w.Amount, w.Currency
	if r.Standard > 0 && !r.missingDeclaration {
		r.Declared = reconNumber(r.declaredCost / r.Standard)
	}
	r.checkMultiplier()
	if r.Actual == nil {
		r.Status, r.Reason = "unavailable", "upstream_unavailable"
		return
	}
	r.Deviation = reconNumber(reconDelta(*r.Actual, r.Cost))
	if reconExceeds(*r.Deviation, reconciliationMismatch) {
		r.Status = "mismatch"
		r.Unrecorded = *r.Actual > r.Cost
	}
	if w.HistoryDays >= burnMinimumDays {
		burn := *r.Actual > burnFactor*w.Average
		r.Burn = &burn
	}
}

func (r *ReconciliationRow) checkPrice(p *ModelPricing, e ReconciliationEvidence) {
	if !r.incomplete {
		r.Actual = reconNumber(r.reported)
	}
	r.checkMultiplier()
	r.Status = r.PriceStatus
	for i := range r.Segments {
		s := &r.Segments[i]
		if p != nil && r.Declared != nil {
			rates := [3]float64{p.InputPricePerToken, p.CacheReadPricePerToken, p.OutputPricePerToken}
			s.Expected = reconNumber(rates[i] * *r.Declared)
		}
		s.TokenStatus = "unavailable"
		if e.Tokens[i] == nil {
			continue
		}
		n := float64(*e.Tokens[i])
		if s.Tokens > 0 {
			s.TokenRatio = reconNumber(n / float64(s.Tokens))
			d := math.Abs(*s.TokenRatio - 1)
			s.TokenStatus = "ok"
			if reconExceeds(d, reconciliationMismatch) {
				s.TokenStatus = "mismatch"
				r.Status = "mismatch"
			} else if reconExceeds(d, reconciliationSuspect) {
				s.TokenStatus = "price_suspect"
				if r.Status != "mismatch" {
					r.Status = "price_suspect"
				}
			}
		}
		if n <= 0 || e.Charges[i] == nil {
			continue
		}
		r.PriceCheck = "segmented"
		s.Actual = reconNumber(*e.Charges[i] / n)
		if s.Expected == nil {
			continue
		}
		s.Deviation = reconNumber(reconDelta(*s.Actual, *s.Expected))
		if r.PriceStatus == "unavailable" {
			r.PriceStatus = "ok"
		}
		if reconExceeds(*s.Deviation, reconciliationSuspect) {
			r.PriceStatus = "price_suspect"
		}
		if r.Status != "mismatch" && r.Status != "price_suspect" {
			r.Status = r.PriceStatus
		}
	}
}

type ReconciliationInput struct {
	Usage    []ReconciliationUsage
	Wallets  []ReconciliationWallet
	Evidence map[string]ReconciliationEvidence
}

func reconcileProfit(in ReconciliationInput, billing *BillingService) []ReconciliationRow {
	rows := map[string]*ReconciliationRow{}
	get := func(dim, key, name string) *ReconciliationRow {
		id := dim + ":" + key
		if rows[id] == nil {
			rows[id] = &ReconciliationRow{Dimension: dim, Key: key, Name: name, Status: "ok"}
		}
		return rows[id]
	}
	wallets := map[string]ReconciliationWallet{}
	for _, w := range in.Wallets {
		key := fmt.Sprintf("channel:%d", w.Channel)
		wallets[key] = w
		if w.Amount != nil {
			get("wallet", key, w.Name)
		}
	}
	for _, u := range in.Usage {
		get("group", strconv.FormatInt(u.Group, 10), u.GroupName).add(u)
		key, name := fmt.Sprintf("channel:%d", u.Channel), u.ChannelName
		if u.Channel == 0 {
			key, name = fmt.Sprintf("account:%d", u.Account), u.AccountName
		}
		w := get("wallet", key, name)
		w.Unlinked = u.Channel == 0
		w.add(u)
		p := get("price", fmt.Sprintf("%d:%s", u.Account, u.Model), fmt.Sprintf("%s #%d · %s", u.AccountName, u.Account, u.Model))
		p.model, p.Declared = u.Model, u.Declared
		p.add(u)
		if p.Segments == nil {
			p.Segments = make([]ReconciliationSegment, 3)
		}
		for i, n := range u.Tokens {
			p.Segments[i].Tokens += n
		}
	}
	prices := make(map[string]*ModelPricing)
	out := make([]ReconciliationRow, 0, len(rows))
	for _, r := range rows {
		r.Profit = r.Revenue - r.Cost
		if r.Revenue != 0 {
			r.Margin = reconNumber(r.Profit / r.Revenue)
		}
		switch r.Dimension {
		case "group":
			if r.Profit < 0 {
				r.Status = "negative"
			}
		case "wallet":
			r.checkWallet(wallets[r.Key])
		case "price":
			p, seen := prices[r.model]
			if billing != nil && !seen {
				p, _ = billing.GetModelPricing(r.model)
				prices[r.model] = p
			}
			r.checkPrice(p, in.Evidence[r.Key])
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dimension+out[i].Key < out[j].Dimension+out[j].Key })
	return out
}
