package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/tidwall/gjson"
)

// CustomAPICheck tries an interface that may not be saved yet. With Response
// it reads an answer that the administrator pasted. Otherwise it makes a real
// call with an account, which the upstream can charge for.
type CustomAPICheck struct {
	API       CustomAPI         `json:"api"`
	Request   json.RawMessage   `json:"request,omitempty"`
	Response  json.RawMessage   `json:"response,omitempty"`
	AccountID int64             `json:"account_id,omitempty"`
	Path      string            `json:"path,omitempty"` // The submit path with its parts filled in.
	TaskID    string            `json:"task_id,omitempty"`
	Parts     map[string]string `json:"parts,omitempty"`
}

type CustomAPICheckResult struct {
	CustomAPIReading
	Meter CustomAPIMeter `json:"meter"`
	Model string         `json:"model,omitempty"`
	// Price is what this costs without a group's multiplier. Nil means that
	// the model has no price, so real requests cannot be charged.
	Price *float64 `json:"price"`
	Rule  string   `json:"rule,omitempty"`
	// Currency is the one of the model's price list.
	Currency string `json:"currency,omitempty"`

	HTTPStatus int               `json:"http_status,omitempty"`
	Answer     string            `json:"answer,omitempty"`
	Millis     int64             `json:"millis,omitempty"`
	Parts      map[string]string `json:"parts,omitempty"`
}

const maxCustomAPIAnswer = 64 << 10

// fillIn completes a draft, so that a first call can show which fields the
// answer has before anyone has chosen them.
func (a *CustomAPI) fillIn() {
	const none = "_"
	a.ID, a.Name = firstNonEmpty(strings.TrimSpace(a.ID), "draft"), firstNonEmpty(strings.TrimSpace(a.Name), "draft")
	if a.Async && strings.TrimSpace(a.Response.TaskID) == "" {
		a.Response.TaskID = none
	}
	if strings.TrimSpace(a.Response.Status) != "" && len(a.Response.Succeeded) == 0 {
		a.Response.Succeeded = []string{none}
	}
	if a.Async && a.Response.Status == "" && a.Response.Result == "" {
		a.Response.Result = none
	}
	switch u := &a.Usage; {
	case u.Kind == "", u.Kind == CustomAPIPerUnit && u.ResponsePath == "" && u.RequestPath == "" && u.Default == 0:
		*u = CustomAPIUsage{Kind: CustomAPIPerUnit, ResponsePath: none}
	case u.Kind == CustomAPIPerToken && u.InputPath == "" && u.OutputPath == "":
		u.OutputPath = none
	}
}

// CheckCustomAPI reads a pasted answer, or makes a real call.
func (s *OpenAIGatewayService) CheckCustomAPI(ctx context.Context, config *CustomUpstreamService, in CustomAPICheck) (*CustomAPICheckResult, error) {
	in.API.fillIn()
	api, err := compileCustomAPI(&in.API)
	if err != nil {
		return nil, err
	}
	fail := func(message string) (*CustomAPICheckResult, error) { return nil, invalidCustomAPI(api.ID, message) }
	if string(in.Request) == "null" {
		in.Request = nil
	}
	if len(in.Request) > 0 && !gjson.ParseBytes(in.Request).IsObject() {
		return fail("Enter the request body as a JSON object.")
	}
	path, _, _ := strings.Cut(firstNonEmpty(strings.TrimSpace(in.Path), api.submit.path), "?")
	match := api.Match(api.submit.Method, path, api.submit.fixed, in.Request)
	out := &CustomAPICheckResult{Parts: in.Parts}
	answer := []byte(in.Response)
	if len(answer) > 0 {
		if match == nil {
			match = &CustomAPIMatch{}
		}
		out.Model = api.ModelOf(match, in.Request)
	} else {
		if in.TaskID == "" && (match == nil || strings.Contains(path, "{")) {
			return fail("Fill in the parts in braces of the submit address.")
		}
		account, err := config.accounts.GetByID(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		var call CustomAPIRequest
		if in.TaskID != "" {
			if call, err = api.AboutTask(in.TaskID, in.Parts); err != nil {
				return nil, err
			}
			if match != nil {
				out.Model = api.ModelOf(match, in.Request)
			}
		} else {
			if out.Model = api.ModelOf(match, in.Request); out.Model == "" {
				return fail("The request names no model.")
			}
			call = CustomAPIRequest{Match: match, ContentType: "application/json", Model: out.Model, UpstreamModel: account.GetMappedModel(out.Model)}
			if call.Parts, call.Body, err = api.WithModel(match, in.Request, call.UpstreamModel); err != nil {
				return nil, err
			}
			out.Parts = call.Parts
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		// Rewriting rules that look at the body count here too.
		ctx = config.WithRequestRewrites(ctx, http.Header{}, in.Request)
		started := time.Now()
		resp, err := s.SendCustomAPI(ctx, api, account, call)
		if err == nil {
			out.HTTPStatus = resp.StatusCode
			answer, err = s.ReadCustomAPIResponse(resp)
		}
		out.Millis = time.Since(started).Milliseconds()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, infraerrors.New(http.StatusBadGateway, "CUSTOM_API_TIMEOUT", "The upstream did not answer within 3 minutes.")
			}
			return nil, infraerrors.New(http.StatusBadGateway, "CUSTOM_API_FAILED", "The upstream could not be reached: "+sanitizeUpstreamErrorMessage(err.Error())).WithCause(err)
		}
		out.Answer = shortCustomAnswer(answer)
	}
	api = api.WithUsage(api.UsageForModel(out.Model))
	out.Meter = api.Expect(in.Request)
	if events := strings.HasPrefix(strings.TrimSpace(string(answer[:min(len(answer), 64)])), "data:"); events {
		out.State = CustomTaskSucceeded
		for line := range strings.Lines(string(answer)) {
			if data, found := strings.CutPrefix(strings.TrimSpace(line), "data:"); found {
				out.Meter = api.Measure(out.Meter, []byte(data))
			}
		}
	} else {
		out.CustomAPIReading = api.Read(answer)
		out.Meter = api.Measure(out.Meter, answer)
	}
	if out.Model != "" && out.Meter.Measured() {
		if cost, err := s.QuoteCustomAPI(ctx, out.Model, out.Meter); err == nil {
			out.Price, out.Rule, out.Currency = &cost.TotalCost, cost.PricingRule, "USD"
			if s.billingService.pricingService.GetIdentifiedModelPricing(out.Model).UsesDomesticLedger() {
				out.Currency = "CNY"
			}
		}
	}
	return out, nil
}

func shortCustomAnswer(answer []byte) string {
	if !utf8.Valid(answer) {
		return ""
	}
	if len(answer) > maxCustomAPIAnswer {
		return strings.ToValidUTF8(string(answer[:maxCustomAPIAnswer]), "") + "…"
	}
	return string(answer)
}
