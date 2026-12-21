package service

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
)

// These settings affect acquisition cost ranking only. They do not grant
// models, change downstream bills, or weaken account-level safety checks.
type PoolScheduling struct {
	WindowMinutes        int     `json:"window_minutes"`
	MinSamples           int     `json:"min_samples"`
	MinSuccessPercent    float64 `json:"min_success_percent"`
	MaxTTFTMs            int     `json:"max_ttft_ms"`
	ExpectedOutputTokens int     `json:"expected_output_tokens"`
	QuoteTTLMinutes      int     `json:"quote_ttl_minutes"`
}

func poolSchedulingDefaults() PoolScheduling {
	return PoolScheduling{WindowMinutes: 10, MinSamples: 5, MinSuccessPercent: 90, MaxTTFTMs: 15000, ExpectedOutputTokens: 1024, QuoteTTLMinutes: 30}
}
func (s PoolScheduling) valid() bool {
	return s.WindowMinutes >= 1 && s.WindowMinutes <= priorityAttemptMaxMinutes && s.MinSamples >= 1 && s.MinSamples <= 1_000_000 &&
		s.MinSuccessPercent >= 0 && s.MinSuccessPercent <= 100 && s.MaxTTFTMs >= 0 && s.MaxTTFTMs <= 3600000 &&
		s.ExpectedOutputTokens > 0 && s.ExpectedOutputTokens <= 10_000_000 && s.QuoteTTLMinutes >= 1 && s.QuoteTTLMinutes <= 1440
}
func poolSchedulingFor(a *Account) PoolScheduling {
	if a != nil {
		switch p := a.Extra["upstream_pool_scheduling"].(type) {
		case PoolScheduling:
			if p.valid() {
				return p
			}
		case map[string]any:
			percent, ok := resolveAccountExtraNumber(p, "min_success_percent")
			v := PoolScheduling{
				WindowMinutes: parseExtraInt(p["window_minutes"]), MinSamples: parseExtraInt(p["min_samples"]),
				MinSuccessPercent: percent, MaxTTFTMs: parseExtraInt(p["max_ttft_ms"]),
				ExpectedOutputTokens: parseExtraInt(p["expected_output_tokens"]), QuoteTTLMinutes: parseExtraInt(p["quote_ttl_minutes"]),
			}
			if ok && v.valid() {
				return v
			}
		}
	}
	return poolSchedulingDefaults()
}

type PoolModelRoute struct {
	Model            string   `json:"model"`
	Protocol         string   `json:"protocol"`
	Pricing          string   `json:"pricing"`
	Currency         string   `json:"currency,omitempty"`
	PerRequest       *float64 `json:"per_request,omitempty"`
	InputPerMillion  *float64 `json:"input_per_million,omitempty"`
	OutputPerMillion *float64 `json:"output_per_million,omitempty"`
}

func validatePoolRoutes(routes []PoolModelRoute) error {
	if len(routes) > 512 {
		return poolInvalid("每条线路最多配置 512 个模型")
	}
	seen := map[string]bool{}
	validPrice := func(v *float64) bool { return v != nil && *v >= 0 && *v <= 1e9 && !math.IsNaN(*v) }
	for i := range routes {
		r := &routes[i]
		r.Model = strings.TrimSpace(r.Model)
		if r.Model == "" || len(r.Model) > 180 || strings.ContainsAny(r.Model, "*\r\n\x00") || seen[r.Model] {
			return poolInvalid("模型 ID 缺失、重复或包含通配符")
		}
		seen[r.Model] = true
		if r.Protocol == "" {
			r.Protocol = "inherit"
		}
		if r.Pricing == "" {
			r.Pricing = "inherit"
		}
		if r.Protocol != "inherit" && r.Protocol != "chat_completions" && r.Protocol != "responses" {
			return poolInvalid("未知的模型上游协议")
		}
		if r.Pricing != "inherit" && r.Currency != "CNY" && r.Currency != "USD" {
			return poolInvalid("请选择相同口径的人民币或美元价格")
		}
		switch r.Pricing {
		case "inherit":
			r.Currency, r.PerRequest, r.InputPerMillion, r.OutputPerMillion = "", nil, nil, nil
		case "per_request":
			if !validPrice(r.PerRequest) || *r.PerRequest <= 0 {
				return poolInvalid("每次请求的采购价必须为正数")
			}
			r.InputPerMillion, r.OutputPerMillion = nil, nil
		case "per_token":
			if !validPrice(r.InputPerMillion) || !validPrice(r.OutputPerMillion) || *r.InputPerMillion+*r.OutputPerMillion <= 0 {
				return poolInvalid("请明确填写每百万输入和输出 Token 的采购价，至少一项大于 0")
			}
			r.PerRequest = nil
		default:
			return poolInvalid("未知的模型采购计价方式")
		}
	}
	return nil
}
func (l *UpstreamLine) routeFields() map[string]any {
	entries := make(map[string]any, len(l.ModelRoutes))
	for _, r := range l.ModelRoutes {
		x := map[string]any{"protocol": r.Protocol, "pricing": r.Pricing, "currency": r.Currency}
		if r.PerRequest != nil {
			x["per_request"] = *r.PerRequest
		}
		if r.InputPerMillion != nil {
			x["input_per_million"] = *r.InputPerMillion
		}
		if r.OutputPerMillion != nil {
			x["output_per_million"] = *r.OutputPerMillion
		}
		entries[r.Model] = x
	}
	return entries
}
func upstreamModelRoute(a *Account, model string) map[string]any {
	if !IsUpstreamPoolAccount(a) {
		return nil
	}
	settings, _ := a.Extra["upstream_model_routes"].(map[string]any)
	if len(settings) == 0 {
		return nil
	}
	v, _ := settings[a.GetMappedModel(model)].(map[string]any)
	if v == nil {
		v, _ = settings[model].(map[string]any)
	}
	return v
}
func upstreamRouteProtocol(a *Account, model string) string {
	s, _ := upstreamModelRoute(a, model)["protocol"].(string)
	if s == "chat_completions" || s == "responses" {
		return s
	}
	return "inherit"
}
func upstreamRouteSampleProtocol(a *Account, model string) string {
	if s := upstreamRouteProtocol(a, model); s != "inherit" {
		return s
	}
	return ""
}

type poolEstimateKey struct{}
type poolEstimate struct{ input, output, limit int }

// Count locally at most once per request, only when a candidate has an
// absolute price. The estimate excludes cache discounts and does not leave
// the request. Omit unknown continuation/media costs from comparisons.
func withPoolEstimate(ctx context.Context, body []byte) context.Context {
	if len(body) == 0 {
		return ctx
	}
	estimate := sync.OnceValue(func() poolEstimate {
		if len(body) > 2<<20 {
			return poolEstimate{}
		}
		root := gjson.ParseBytes(body)
		if !root.IsObject() || root.Get("previous_response_id").String() != "" || root.Get("conversation").Exists() {
			return poolEstimate{}
		}
		for _, tag := range []string{`"input_image"`, `"image_url"`, `"input_audio"`, `"input_file"`, `"file_id"`, `"video_url"`} {
			if strings.Contains(root.Raw, tag) {
				return poolEstimate{}
			}
		}
		var req openAIInputTokensCountRequest
		if json.Unmarshal(body, &req) != nil {
			return poolEstimate{}
		}
		if len(req.Input) == 0 {
			req.Input = json.RawMessage(root.Get("messages").Raw)
		}
		if len(req.Input) == 0 {
			return poolEstimate{}
		}
		n, e := estimateOpenAIInputTokens(req)
		if e != nil || n <= 0 {
			return poolEstimate{}
		}
		out := poolEstimate{input: n}
		for _, key := range []string{"max_output_tokens", "max_completion_tokens", "max_tokens"} {
			if n := root.Get(key).Int(); n > 0 && n <= 10_000_000 {
				out.limit = int(n)
				break
			}
		}
		return out
	})
	return context.WithValue(ctx, poolEstimateKey{}, estimate)
}
func WithPoolPreviewEstimate(ctx context.Context, input, output int) context.Context {
	return context.WithValue(ctx, poolEstimateKey{}, func() poolEstimate { return poolEstimate{input: input, output: output} })
}
func poolRouteCost(ctx context.Context, a *Account, model string, now time.Time, settings PoolScheduling, out *UpstreamCostDecision) {
	route := upstreamModelRoute(a, model)
	out.UpstreamProtocol = upstreamRouteProtocol(a, model)
	mode, _ := route["pricing"].(string)
	if mode == "" || mode == "inherit" {
		if cost, source, ok := upstreamModelCost(a, model, now); ok {
			out.Cost, out.CostSource, out.CostUnit = &cost, source, "multiplier"
		}
		return
	}
	out.CostUnit, _ = route["currency"].(string)
	if out.CostUnit != "CNY" && out.CostUnit != "USD" {
		return
	}
	if estimate, ok := ctx.Value(poolEstimateKey{}).(func() poolEstimate); ok {
		e := estimate()
		out.EstimatedInputTokens = e.input
		out.EstimatedOutputTokens = e.output
		if out.EstimatedOutputTokens < 1 {
			out.EstimatedOutputTokens = settings.ExpectedOutputTokens
		}
		if e.limit > 0 {
			out.EstimatedOutputTokens = min(out.EstimatedOutputTokens, e.limit)
		}
	}
	switch mode {
	case "per_request":
		if rate, ok := resolveAccountExtraNumber(route, "per_request"); ok && rate > 0 && rate <= 1e9 {
			out.Cost, out.CostSource = &rate, mode
		}
	case "per_token":
		input, inOk := resolveAccountExtraNumber(route, "input_per_million")
		output, outOk := resolveAccountExtraNumber(route, "output_per_million")
		if !inOk || !outOk || input < 0 || output < 0 || input > 1e9 || output > 1e9 || input+output <= 0 || out.EstimatedInputTokens <= 0 || out.EstimatedOutputTokens <= 0 {
			return
		}
		cost := (input*float64(out.EstimatedInputTokens) + output*float64(out.EstimatedOutputTokens)) / 1e6
		if cost > 0 && !math.IsInf(cost, 0) {
			out.Cost, out.CostSource = &cost, mode
		}
	}
}

// Use the same model, monetary unit and usage assumption for a price comparison.
// A different unit never competes with a multiplier or an unknown price.
type poolCostKey struct {
	model, unit   string
	input, output int
}

func (e UpstreamCostDecision) comparisonKey() poolCostKey {
	return poolCostKey{e.Model, e.CostUnit, e.EstimatedInputTokens, e.EstimatedOutputTokens}
}
