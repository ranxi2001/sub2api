package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/sjson"
)

// CustomAPIPath is where customers call custom interfaces. What follows is the
// vendor's own path, so nothing in it says what kind of request this is.
const CustomAPIPath = "/apis/"

func IsCustomAPIPath(path string) bool { return strings.HasPrefix(path, CustomAPIPath) }

// CustomAPICapability is what an account must have enabled to serve a custom
// interface.
func CustomAPICapability(id string) OpenAIEndpointCapability {
	return OpenAIEndpointCapability(customAPICapabilityPrefix + id)
}

const customAPICapabilityPrefix = "custom:"

func customAPIOfCapability(capability OpenAIEndpointCapability) (string, bool) {
	id, found := strings.CutPrefix(string(capability), customAPICapabilityPrefix)
	return id, found && customAPIID.MatchString(id)
}

// CustomAPIRequest is one call to the upstream.
type CustomAPIRequest struct {
	Match       *CustomAPIMatch
	Parts       map[string]string
	TaskID      string
	Query       url.Values
	Body        []byte
	ContentType string
	Accept      string
	// The model that the customer pays for and the one that is sent.
	Model, UpstreamModel string
}

// AboutTask makes the call that asks how a task is going, as the gateway does
// by itself.
func (a *CustomAPIRoute) AboutTask(taskID string, parts map[string]string) (CustomAPIRequest, error) {
	out := CustomAPIRequest{Match: &CustomAPIMatch{Query: true, TaskID: taskID, call: a.query}, Parts: parts, TaskID: taskID, Accept: "application/json"}
	if a.query == nil {
		return out, errors.New("custom interface has no query address")
	}
	if len(a.query.Body) > 0 {
		out.Body, out.ContentType = a.query.Body, "application/json"
		if a.query.taskField != "" {
			body, err := sjson.SetBytes(a.query.Body, a.query.taskField, taskID)
			if err != nil {
				return out, err
			}
			out.Body = body
		}
	}
	return out, nil
}

// SendCustomAPI sends a call with the account's key. Any answer of the
// upstream, also an error, is a response.
func (s *OpenAIGatewayService) SendCustomAPI(ctx context.Context, api *CustomAPIRoute, account *Account, in CustomAPIRequest) (*http.Response, error) {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return nil, errors.New("custom interfaces need an OpenAI API key account with a base URL")
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, err
	}
	call := in.Match.call
	if call.hasTask() && !safeCustomTaskID(in.TaskID) {
		return nil, errors.New("custom interface returned an unusable task ID")
	}
	target, err := call.address(base, in.Parts, in.TaskID)
	if err != nil {
		return nil, err
	}
	query := target.Query()
	fixed := slices.Collect(maps.Keys(query))
	if api.Auth.In == "query" {
		fixed = append(fixed, api.Auth.Name)
	}
	for name, values := range in.Query {
		// What the interface sets counts, however the customer writes it.
		if !containsFold(fixed, name) {
			query[name] = values
		}
	}
	token := strings.TrimSpace(account.GetCredential("api_key"))
	if token == "" && api.Auth.In != "none" {
		return nil, errors.New("custom interface account has no api_key")
	}
	if api.Auth.In == "query" {
		query.Set(api.Auth.Name, token)
	}
	target.RawQuery = query.Encode()
	if in.Match.Submit {
		ctx = context.WithValue(ctx, customAPICallCtxKey{}, &customAPICall{model: in.Model, upstreamModel: in.UpstreamModel})
	}
	var body io.Reader
	if len(in.Body) > 0 {
		body = bytes.NewReader(in.Body)
	}
	req, err := http.NewRequestWithContext(ctx, call.Method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if in.ContentType != "" && body != nil {
		req.Header.Set("Content-Type", in.ContentType)
	}
	if in.Accept != "" {
		req.Header.Set("Accept", in.Accept)
	}
	for _, header := range api.Headers {
		req.Header.Set(header.Name, header.Value)
	}
	switch api.Auth.In {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+token)
	case "header":
		req.Header.Set(api.Auth.Name, strings.TrimSpace(api.Auth.Prefix+" "+token))
	}
	account.ApplyHeaderOverridesWithContext(ctx, req.Header)
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	return s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
}

// ReadCustomAPIResponse reads an answer that the gateway has to understand.
func (s *OpenAIGatewayService) ReadCustomAPIResponse(resp *http.Response) ([]byte, error) {
	defer func() { _ = resp.Body.Close() }()
	return readUpstreamResponseBodyLimited(resp.Body, resolveUpstreamResponseReadLimit(s.cfg))
}

// WriteCustomAPIResponse passes on an answer that was read.
func (s *OpenAIGatewayService) WriteCustomAPIResponse(c *gin.Context, resp *http.Response, body []byte) {
	writeGrokMediaResponse(c, resp, body, s.responseHeaderFilter)
}

// StreamCustomAPIResponse passes on an answer as it arrives. For an event
// stream it returns the last event that has usage.
func (s *OpenAIGatewayService) StreamCustomAPIResponse(c *gin.Context, api *CustomAPIRoute, expected CustomAPIMeter, resp *http.Response) (CustomAPIMeter, error) {
	defer func() { _ = resp.Body.Close() }()
	writeOpenAIPassthroughResponseHeaders(c.Writer.Header(), resp.Header, s.responseHeaderFilter)
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		c.Header("Content-Type", contentType)
	}
	c.Status(resp.StatusCode)
	meter := expected
	events := strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	var line []byte
	buffer := make([]byte, 32<<10)
	gone := false
	for {
		n, err := resp.Body.Read(buffer)
		if n > 0 {
			// The usage comes last. Read on without a customer to charge for
			// what the upstream has delivered.
			if !gone {
				if _, writeErr := c.Writer.Write(buffer[:n]); writeErr != nil {
					if gone = true; !events {
						return meter, nil
					}
				} else {
					c.Writer.Flush()
				}
			}
			if events {
				line = append(line, buffer[:n]...)
				for {
					end := bytes.IndexByte(line, '\n')
					if end < 0 {
						break
					}
					if data, found := bytes.CutPrefix(bytes.TrimSpace(line[:end]), []byte("data:")); found {
						meter = api.Measure(meter, data)
					}
					line = line[end+1:]
				}
				if len(line) > 8<<20 {
					line = nil
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return meter, nil
		}
		if err != nil {
			return meter, err
		}
	}
}

// CustomAPIRetryable is true for answers that say that this account cannot
// take the request. After anything else the upstream may have started a task.
func CustomAPIRetryable(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
		return true
	}
	return false
}

type customAPIPause struct {
	api     string
	account int64
}

// PauseAccount remembers for a while that the upstream refused an account, so
// that the next calls try the others first. It only concerns this interface:
// the account's other work may go well, and the refusal may come from a mistake
// in the settings of the interface. A success ends the pause.
func (s *CustomUpstreamService) PauseAccount(api string, account int64, resp *http.Response) {
	key := customAPIPause{api, account}
	if resp.StatusCode < 300 {
		s.pauses.Delete(key)
		return
	}
	pause := 5 * time.Minute
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		pause = 30 * time.Second
		if wait, ok := parseUpstreamRetryAfterDelay(resp.Header, nil); ok && wait < 10*time.Minute {
			pause = wait
		}
	}
	s.pauses.Store(key, time.Now().Add(pause))
}

// PausedAccounts are the accounts to try last.
func (s *CustomUpstreamService) PausedAccounts(api string) (accounts []int64) {
	s.pauses.Range(func(key, value any) bool {
		pause, _ := key.(customAPIPause)
		until, _ := value.(time.Time)
		if time.Now().After(until) {
			s.pauses.CompareAndDelete(key, value)
		} else if pause.api == api {
			accounts = append(accounts, pause.account)
		}
		return true
	})
	return accounts
}

// customAPICost charges a measured quantity by the price of the first model
// that has one.
func (s *OpenAIGatewayService) customAPICost(ctx context.Context, apiKey *APIKey, models []string, meter CustomAPIMeter, tokens UsageTokens, multiplier float64, at time.Time) (*CostBreakdown, error) {
	cost, model, err := customAPICost(ctx, s.billingService, s.resolver, apiKey, models, meter, tokens, multiplier, at)
	if err != nil {
		return nil, err
	}
	applyModelBillingMultiplier(cost, s.settingService.modelBillingConfigForUsage(ctx), model, apiKey.GroupID)
	if meter.Kind != CustomAPIPerToken {
		cost.BillingMode = string(BillingModePerRequest)
	}
	if meter.Kind == CustomAPIPerUnit {
		// The usage log shows this beside the price.
		cost.addPricingRule(strings.TrimSpace(strconv.FormatFloat(math.Round(meter.Units*1000)/1000, 'f', -1, 64) + " " + meter.Unit))
	}
	return cost, nil
}

// CustomAPIPriced is false when a finished call could not be charged. The
// upstream charges for it all the same, so it must not start.
func (s *OpenAIGatewayService) CustomAPIPriced(ctx context.Context, apiKey *APIKey, originalModel, model, upstreamModel string, expected CustomAPIMeter) bool {
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		return true
	}
	if expected.Kind == customAPIFormula {
		_, err := expected.formulaCost(1)
		return err == nil
	}
	_, _, models := openAIUsageBillingModels(CustomAPIResult(model, upstreamModel, expected), ChannelUsageFields{OriginalModel: originalModel, ChannelMappedModel: model})
	return s.chargesFor(ctx, apiKey, models, expected.Kind)
}

// chargesFor also finds prices of another kind. A card with prices per token
// would make every call free that is measured in seconds.
func (s *OpenAIGatewayService) chargesFor(ctx context.Context, apiKey *APIKey, models []string, kind string) bool {
	if s.billingService == nil {
		return false
	}
	price := func(kind string) (float64, error) {
		meter := CustomAPIMeter{Kind: kind, Units: 1}
		if kind == CustomAPIPerToken {
			meter = CustomAPIMeter{Kind: kind, Input: 1000, Output: 1000}
		}
		cost, _, err := customAPICost(ctx, s.billingService, s.resolver, apiKey, models, meter, CustomAPIResult("", "", meter).Usage.billingUsageTokens(), 1, time.Now())
		if err != nil {
			return 0, err
		}
		return cost.TotalCost, nil
	}
	amount, err := price(kind)
	if err != nil || amount > 0 || kind == CustomAPIPerToken {
		return err == nil
	}
	amount, err = price(CustomAPIPerToken)
	return err == nil && amount == 0
}

// QuoteCustomAPI is the price of a quantity without any group's multiplier.
func (s *OpenAIGatewayService) QuoteCustomAPI(ctx context.Context, model string, meter CustomAPIMeter) (*CostBreakdown, error) {
	if meter.Kind == customAPIFormula {
		return meter.formulaCost(1)
	}
	if !s.chargesFor(ctx, nil, []string{model}, meter.Kind) {
		return nil, ErrModelPricingUnavailable
	}
	usage := CustomAPIResult(model, model, meter).Usage
	cost, _, err := customAPICost(ctx, s.billingService, s.resolver, nil, []string{model}, meter, usage.billingUsageTokens(), 1, time.Now())
	return cost, err
}

func customAPICost(ctx context.Context, billing *BillingService, resolver *ModelPricingResolver, apiKey *APIKey, models []string, meter CustomAPIMeter, tokens UsageTokens, multiplier float64, at time.Time) (*CostBreakdown, string, error) {
	if meter.Kind == customAPIFormula {
		cost, err := meter.formulaCost(multiplier)
		return cost, "", err
	}
	in := CostInput{Ctx: ctx, Tokens: tokens, RequestCount: 1, RateMultiplier: multiplier, PricingAt: at, Resolver: resolver}
	if meter.Kind == CustomAPIPerUnit {
		in.MeteredUnits, in.UsageUnits = meter.Units, meter.Units
	}
	if apiKey != nil && apiKey.Group != nil {
		in.GroupID, in.Group = &apiKey.Group.ID, apiKey.Group
	}
	err := error(ErrModelPricingUnavailable)
	for _, model := range models {
		if in.Model = strings.TrimSpace(model); in.Model == "" {
			continue
		}
		var cost *CostBreakdown
		if cost, err = billing.CalculateCostUnified(in); err == nil {
			return cost, in.Model, nil
		}
		if errors.Is(err, errUnbillableCatalogTariff) {
			return nil, "", err // Another name without a price must not hide this.
		}
	}
	return nil, "", err
}
