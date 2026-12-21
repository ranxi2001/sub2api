package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/modeltrace"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/tidwall/gjson"
)

func poolControlEffort(r *PoolQualityRule) string {
	if r == nil || strings.TrimSpace(r.ControlEffort) == "" {
		return "high"
	}
	return strings.ToLower(strings.TrimSpace(r.ControlEffort))
}
func poolTargetEffort(r *PoolQualityRule) string {
	if r == nil || strings.TrimSpace(r.TargetEffort) == "" {
		return "disabled"
	}
	return strings.ToLower(strings.TrimSpace(r.TargetEffort))
}
func poolRuleEfforts(r *PoolQualityRule) (string, string) {
	return poolControlEffort(r), poolTargetEffort(r)
}
func poolValidEffort(e string) bool {
	return slices.Contains([]string{"minimal", "low", "medium", "high", "xhigh", "disabled"}, e)
}

func poolDefaultRule() *PoolQualityRule {
	return &PoolQualityRule{Model: "gpt-6.3-astra", Mode: "observe", Interval: 30, Rest: 15, Failures: 2, Passes: 2, DailyLimit: 100, TraceModel: "gpt-6-luna", TraceInterval: 1440}
}

func (h *PoolHealth) record(now time.Time, status, detail string) {
	h.Status, h.Detail = status, detail
	h.History = poolHistory(h.History, PoolEvent{now, status, detail})
}
func (h *PoolHealth) apply(r *PoolQualityRule, now time.Time, status, detail string) {
	h.CheckedAt = &now
	switch status {
	case "unsupported":
		h.Passes = 0
		h.Failures++
		if r.Enabled && r.Mode != "observe" && h.Failures >= r.Failures {
			h.Isolated = true
			rest := now.Add(time.Duration(r.Rest) * time.Minute)
			if r.Rest > 0 {
				h.NextAt = &rest
				h.RestUntil = &rest
			}
			detail += "；已隔离，等待复测"
		}
	case "passed":
		h.Failures = 0
		h.Passes++
		if h.Isolated && r.Enabled && h.Passes >= r.Passes {
			h.Isolated = false
			h.RestUntil = nil
			detail += "；已解除本规则隔离"
		}
	default:
		// Inconclusive observations cannot create or lift a hold.
		h.Failures = 0
		h.Passes = 0
	}
	h.record(now, status, detail)
}

func poolProbeBody(model, effort string) []byte {
	payload := map[string]any{"model": model, "stream": true, "store": false, "input": "Reply only OK", "max_output_tokens": 256, "reasoning": map[string]any{"effort": effort}}
	body, _ := json.Marshal(payload)
	return body
}

// A valid comparison requires a complete successful control and a narrow,
// parameter-specific denial. Arbitrary 4xx, generic unsupported_model and
// truncated streams are not evidence of a Persistent capability regression.
func poolProbeOutcome(code int, body []byte) string {
	return poolProbeOutcomeForEffort(code, body, "disabled", true)
}
func poolProbeOutcomeForEffort(code int, body []byte, target string, persistentAlias bool) string {
	if code == 400 || code == 422 {
		param := strings.ToLower(gjson.GetBytes(body, "error.param").String())
		msg := strings.ToLower(gjson.GetBytes(body, "error.message").String())
		if (param == "reasoning.effort" || param == "reasoning_effort" || strings.Contains(msg, "reasoning.effort")) &&
			(poolEffortMentioned(msg, target) || persistentAlias && target == "disabled" && poolEffortMentioned(msg, "persistent")) &&
			(strings.Contains(msg, "not supported") || strings.Contains(msg, "unsupported") || strings.Contains(msg, "does not support") || strings.Contains(msg, "不支持")) {
			return "unsupported"
		}
	}
	if code != 200 {
		return "unknown"
	}
	completed := false
	for _, line := range bytes.Split(body, []byte("\n")) {
		data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok {
			continue
		}
		data = bytes.TrimSpace(data)
		if bytes.Equal(data, []byte("[DONE]")) {
			continue
		}
		if !gjson.ValidBytes(data) {
			return "unknown"
		}
		ev := gjson.ParseBytes(data)
		switch ev.Get("type").String() {
		case "error", "response.failed", "response.incomplete":
			return "unknown"
		case "response.completed":
			if ev.Get("response.status").String() != "completed" || ev.Get("response.error").Exists() && ev.Get("response.error").Type != gjson.Null {
				return "unknown"
			}
			for _, item := range ev.Get("response.output").Array() {
				for _, content := range item.Get("content").Array() {
					if content.Get("type").String() == "output_text" && strings.TrimSpace(content.Get("text").String()) != "" {
						completed = true
					}
				}
			}
		}
	}
	if completed {
		return "passed"
	}
	return "unknown"
}

func poolEffortMentioned(message, effort string) bool {
	return regexp.MustCompile(`(^|[\s\x27"=:(])` + regexp.QuoteMeta(effort) + `([\s\x27",.:)]|$)`).MatchString(message)
}

func (s *UpstreamBillingProbeService) poolProbeRequest(ctx context.Context, a *Account, body []byte, effort string, persistentAlias bool) string {
	target, base, err := s.billingProbeTarget(a)
	if err != nil {
		return "unknown"
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, buildOpenAIEndpointURL(base, "/v1/responses"), bytes.NewReader(body))
	if err != nil {
		return "unknown"
	}
	req.Header.Set("Authorization", "Bearer "+target.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	a.ApplyHeaderOverridesWithContext(req.Context(), req.Header)
	if req.Header.Get("Authorization") != "Bearer "+target.apiKey {
		return "unknown"
	}
	client := s.accountTestService
	var resp *http.Response
	if client.tlsFPProfileService != nil {
		resp, err = client.httpUpstream.DoWithTLS(req, target.proxyURL, a.ID, a.Concurrency, client.tlsFPProfileService.ResolveTLSProfile(a))
	} else {
		resp, err = client.httpUpstream.DoWithTLS(req, target.proxyURL, a.ID, a.Concurrency, nil)
	}
	if err != nil || resp == nil || resp.Body == nil {
		return "unknown"
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	closeErr := resp.Body.Close()
	if err != nil || closeErr != nil || len(data) > 1<<20 {
		return "unknown"
	}
	return poolProbeOutcomeForEffort(resp.StatusCode, data, effort, persistentAlias)
}

func (s *UpstreamBillingProbeService) poolTrace(ctx context.Context, a *Account, model string) string {
	t := s.accountTestService
	if _, loaded := t.modelTraceAccounts.LoadOrStore(a.ID, struct{}{}); loaded {
		return "已有指纹任务，跳过"
	}
	defer t.modelTraceAccounts.Delete(a.ID)
	bank, err := modeltrace.BankMetadata()
	if err != nil {
		return "指纹库不可用"
	}
	challenges, err := modeltrace.Challenges()
	if err != nil {
		return "指纹任务创建失败"
	}
	result := ModelTraceResult{Bank: bank, RequestedModel: model, CreatedAt: s.now()}
	err = runModelTraceSamples(ctx, challenges, func(c context.Context, q modeltrace.Challenge) ModelTraceSample {
		return t.runModelTraceSample(c, a.ID, model, "", q)
	}, func(sample ModelTraceSample) { result.Samples = append(result.Samples, sample) })
	if err != nil {
		return "指纹检测未完成"
	}
	completeModelTraceResult(&result)
	if result.Analysis == nil || result.Status != "complete" {
		return "指纹样本不足或无法归因，不触发处置"
	}
	prefix := ""
	if !slices.Contains(bank.Models, a.GetMappedModel(model)) {
		prefix = "目标未收录，"
	}
	if result.Disagreement {
		prefix += "样本分歧，"
	}
	return fmt.Sprintf("%s · %s候选倾向 %s，%d/3 份有效 · 库 %.12s，仅供参考", model, prefix, result.Analysis.Prediction, result.Analysis.UsedOutputs, bank.SHA256)
}

func poolPolicyCheck(ctx context.Context, admin AdminService, a *Account, r *PoolQualityRule) error {
	if a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || !openai_compat.ShouldUseResponsesAPI(openAIAccountForModelProtocol(a, r.Model).Extra) {
		return poolInvalid("对照需要支持 Responses 的 OpenAI API Key")
	}
	control, target := poolRuleEfforts(r)
	if !poolValidEffort(control) || !poolValidEffort(target) || control == target {
		return poolInvalid("对照和目标推理档位无效或相同")
	}
	if r.Mode == "persistent" && (target != "disabled" || openai.GPT63ModelID(a.GetMappedModel(r.Model)) != "gpt-6.3-astra") {
		return poolInvalid("目标档位隔离目前仅支持 Astra Persistent；其他组合请选择观察或模型隔离")
	}
	groups := r.GroupIDs
	if len(groups) == 0 {
		groups = a.GroupIDs
	}
	for _, id := range groups {
		if !slices.Contains(a.GroupIDs, id) {
			return poolInvalid("本站分组绑定已变化，请更新检测规则")
		}
		g, err := admin.GetGroup(ctx, id)
		if err != nil {
			return err
		}
		if g == nil {
			return poolInvalid("本站分组不可用")
		}
		if !g.ModelAllowlist.Allows(r.Model) {
			return poolInvalid("本站分组模型白名单阻止该模型，未请求上游")
		}
		for _, effort := range []string{control, target} {
			// The public model may be subject to different policy rules than its mapped target.
			for _, model := range []string{r.Model, a.GetMappedModel(r.Model)} {
				body := poolProbeBody(model, effort)
				_, changed, e := ApplyOpenAIReasoningEffortPolicy(body, g.MaxReasoningEffort, g.ReasoningEffortMappings, g.MaxReasoningEffortOverLimit, model)
				if e != nil || changed {
					return poolInvalid("本站分组会改写或拒绝对照参数，未请求上游")
				}
			}
		}
	}
	return nil
}

func (s *UpstreamBillingProbeService) CheckPool(ctx context.Context, p *UpstreamPool, id int64, action string, admin AdminService, slots *ConcurrencyService, scheduled bool) error {
	l := p.Line(id)
	if l == nil || !slices.Contains([]string{"probe", "trace", "release"}, action) {
		return poolInvalid("线路或检测动作无效")
	}
	a, err := s.accountRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	h := &l.Health
	r := l.Rule
	if r == nil {
		r = poolDefaultRule()
	}
	persist := func(c context.Context) error {
		return s.writePool(c, p, func(tx context.Context, repo poolRepo) error {
			return repo.SetUpstreamPoolFields(tx, id, p.ID, l.fields(p, a))
		})
	}
	if action == "release" {
		if scheduled {
			return poolInvalid("不支持定时手动恢复")
		}
		h.Isolated = false
		h.RestUntil = nil
		h.Passes = 0
		h.Failures = 0
		h.record(now, "released", "管理员解除本规则的隔离")
		return persist(ctx)
	}
	if !supportedPoolLine(a, p) || !a.IsSchedulable() || s.accountTestService == nil {
		return poolInvalid("该账号未启用、存在保护限制或凭据类型不支持")
	}
	if action == "probe" && h.RestUntil != nil && now.Before(*h.RestUntil) {
		return poolInvalid("静置期内不发起复测")
	}
	if scheduled && (action == "probe" && !r.Enabled || action == "trace" && !r.TraceEnabled) {
		return poolInvalid("定时任务已停用")
	}
	for _, g := range r.GroupIDs {
		if !slices.Contains(a.GroupIDs, g) {
			return poolInvalid("本站分组绑定已变化")
		}
	}
	n := 2
	model := r.Model
	if action == "trace" {
		n = 3
		model = r.TraceModel
		if _, err = modelTraceEnvironmentForAccount(a, model); err != nil {
			return err
		}
	} else if err = poolPolicyCheck(ctx, admin, a, r); err != nil {
		return err
	}
	if strings.TrimSpace(model) == "" || !a.IsModelSupported(model) || a.IsQualityModelIsolated(model) || a.hasQualityModelCooldown(model) {
		return poolInvalid("模型未开放或有其他质量限制")
	}
	if h.Day != now.Format("2006-01-02") {
		h.Day = now.Format("2006-01-02")
		h.RequestsToday = 0
	}
	if h.RequestsToday+n > r.DailyLimit {
		return poolInvalid("已达到今日主动检测请求预算")
	}
	release, ok, e := s.tryAcquireLeaderLock(ctx, fmt.Sprintf("sub2api:pool-check:%d", id))
	if e != nil {
		return e
	}
	if !ok {
		return poolInvalid("该线路已有检测任务")
	}
	defer release()
	slot, err := slots.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil {
		return err
	}
	if slot == nil || !slot.Acquired {
		return poolInvalid("共享或线路并发已满，检测延后")
	}
	if slot.ReleaseFunc != nil {
		defer slot.ReleaseFunc()
	}
	// Reserve the entire worst-case request count durably before spending.
	// A crash can overcount a failed round, but can never refund paid calls.
	h.RequestsToday += n
	if action == "trace" {
		next := now.Add(time.Duration(r.TraceInterval) * time.Minute)
		h.NextTrace = &next
	} else {
		next := now.Add(time.Duration(r.Interval) * time.Minute)
		h.NextAt = &next
	}
	if err = s.writePool(ctx, p, nil); err != nil {
		return err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	if action == "trace" {
		h.Trace = s.poolTrace(checkCtx, a, model)
		h.History = poolHistory(h.History, PoolEvent{s.now().UTC(), "trace", h.Trace})
	} else {
		actual := a.GetMappedModel(model)
		status, detail := "unknown", "普通模式未完整成功，不能判断目标模式"
		control, target := poolRuleEfforts(r)
		isAstra := openai.GPT63ModelID(actual) == "gpt-6.3-astra"
		if s.poolProbeRequest(checkCtx, a, poolProbeBody(actual, control), control, isAstra) == "passed" {
			status = s.poolProbeRequest(checkCtx, a, poolProbeBody(actual, target), target, isAstra)
			detail = map[string]string{"passed": "两次请求完整完成；不证明上游实际执行模式或模型身份", "unknown": "目标请求未明确完成或存在网络、限流问题", "unsupported": "对照档位通过，目标推理档位明确不支持"}[status]
		}
		h.apply(r, s.now().UTC(), status, detail)
	}
	finalCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer stop()
	current, e := s.accountRepo.GetByID(finalCtx, id)
	if e != nil {
		return e
	}
	if !supportedPoolLine(current, p) || current.GetCredential("api_key") != a.GetCredential("api_key") || current.GetMappedModel(model) != a.GetMappedModel(model) {
		return ErrUpstreamPoolConflict
	}
	return persist(finalCtx)
}
