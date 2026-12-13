package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

func persistentProbeBody(model string) string {
	return `{"model":` + jsonString(model) + `,"reasoning":{"effort":"disabled"},"instructions":"Reply with OK.","input":[{"role":"user","content":[{"type":"input_text","text":"OK?"}]}],"stream":true,"store":false}`
}

type PersistentProbeResult struct {
	Model      string `json:"model,omitempty"`
	Verdict    string `json:"verdict"`
	Reason     string `json:"reason,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

func inconclusivePersistent(reason string, status int) PersistentProbeResult {
	return PersistentProbeResult{Verdict: "inconclusive", Reason: reason, HTTPStatus: status}
}

func (s *AccountTestService) ProbePersistent(ctx context.Context, accountID int64, requested string) (PersistentProbeResult, error) {
	if s == nil || s.accountRepo == nil {
		return PersistentProbeResult{}, errors.New("account test service unavailable")
	}
	a, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return PersistentProbeResult{}, err
	}
	if a == nil {
		return PersistentProbeResult{}, ErrAccountNotFound
	}
	release, ok := s.beginOpenAICodexStateProbe(accountID)
	if !ok {
		return PersistentProbeResult{}, ErrOpenAICodexStateProbeBusy
	}
	defer release()
	return s.openaiGatewayService.probePersistent(ctx, a, strings.TrimSpace(requested)), nil
}

func (s *OpenAIGatewayService) probePersistent(ctx context.Context, a *Account, requested string) PersistentProbeResult {
	if requested == "" || len(requested) > 256 {
		return inconclusivePersistent("model_scope", 0)
	}
	if openAICodexStateProbeUnsupportedReason(a, requested, false) != "" || a.IsSIWCEnabled() || a.IsShadow() || a.IsExcelOAuth() || a.HasManagedOpenAIConnections() {
		return inconclusivePersistent("unsupported_account", 0)
	}
	if !a.IsModelSupported(requested) {
		return inconclusivePersistent("model_scope", 0)
	}
	model := resolveOpenAIAccountUpstreamModelForRequest(a, requested, false)
	if model == "" {
		return inconclusivePersistent("model_scope", 0)
	}
	// Record the effective model, not just the alias selected by the operator.
	result := s.sendPersistentProbe(ctx, a, model)
	result.Model = model
	return result
}

func (s *OpenAIGatewayService) sendPersistentProbe(ctx context.Context, a *Account, model string) PersistentProbeResult {
	if s == nil || s.httpUpstream == nil {
		return inconclusivePersistent("unavailable", 0)
	}
	ctx, cancel := context.WithTimeout(ctx, openAICodexStateProbeShotTimeout)
	defer cancel()
	proxy, err := s.codexProbeProxy(ctx, a)
	if err != nil || (a.ProxyID != nil && proxy == "") {
		return inconclusivePersistent("proxy", 0)
	}
	token, mode, err := s.GetAccessToken(ctx, a)
	if err != nil || mode != "oauth" || strings.TrimSpace(token) == "" {
		return inconclusivePersistent("auth", 0)
	}
	ctx = context.WithValue(ctx, openAICodexStateProbeContextKey{}, true)
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAIHarvest))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatgptCodexURL, strings.NewReader(persistentProbeBody(model)))
	if err != nil {
		return inconclusivePersistent("unavailable", 0)
	}
	req.Close = true
	req.Header.Set("Authorization", "Bearer "+token)
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, req.Header, a); err != nil {
		return inconclusivePersistent("auth", 0)
	}
	applyOpenAICodexTicketHarvestIdentity(req.Header, model)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	req.Header.Set("session_id", uuid.NewString())
	resp, err := s.httpUpstream.Do(req, proxy, a.ID, a.Concurrency)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp == nil || resp.Body == nil {
		return inconclusivePersistent("transport", 0)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, openAICodexStateProbeMaxBody+1))
	if err != nil || ctx.Err() != nil || len(data) > openAICodexStateProbeMaxBody {
		return inconclusivePersistent("transport", resp.StatusCode)
	}
	return classifyPersistent(resp.StatusCode, data, model)
}

type persistentError struct {
	Message string `json:"message"`
	Param   string `json:"param"`
}

func (e persistentError) matches(model string) bool {
	if e.Param != "" && e.Param != "reasoning.effort" {
		return false
	}
	// A generic unsupported parameter, a model-not-found error, or a quoted
	// error in generated output is not evidence of this specific rejection.
	msg := strings.NewReplacer("‘", "'", "’", "'", "\"", "'").Replace(strings.ToLower(strings.TrimSpace(e.Message)))
	signature := "unsupported value: 'disabled' is not supported with the '" + strings.ToLower(model) + "' model"
	if e.Param == "reasoning.effort" {
		generic := "unsupported value: 'disabled' is not supported with this model"
		if msg == generic || msg == generic+"." || strings.HasPrefix(msg, generic+". supported values are:") {
			return true
		}
	}
	return msg == signature || msg == signature+"." || strings.HasPrefix(msg, signature+". supported values are:")
}

func classifyPersistent(status int, data []byte, model string) PersistentProbeResult {
	rejected := PersistentProbeResult{Verdict: "rejected", HTTPStatus: status}
	if status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		var envelope struct {
			Error  persistentError `json:"error"`
			Detail string          `json:"detail"`
		}
		if json.Unmarshal(data, &envelope) == nil && (envelope.Error.matches(model) || (envelope.Error.Message == "" && (persistentError{Message: envelope.Detail}).matches(model))) {
			return rejected
		}
	}
	if status != http.StatusOK {
		return inconclusivePersistent("upstream", status)
	}
	if validateCodexProbeResponse(data, model) == nil {
		return PersistentProbeResult{Verdict: "accepted", HTTPStatus: status}
	}
	// Inspect only framed SSE failure events. Never search arbitrary output text.
	if strings.HasSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n\n") {
		found := false
		for _, payload := range openAICodexStateStreamEvents(data) {
			var ev struct {
				Type string `json:"type"`
				persistentError
				Error    persistentError `json:"error"`
				Response struct {
					Error persistentError `json:"error"`
				} `json:"response"`
			}
			if json.Unmarshal(payload, &ev) != nil {
				return inconclusivePersistent("stream", status)
			}
			switch ev.Type {
			case "error":
				if !ev.Error.matches(model) && !ev.matches(model) {
					return inconclusivePersistent("stream", status)
				}
				found = true
			case "response.failed":
				if !ev.Response.Error.matches(model) {
					return inconclusivePersistent("stream", status)
				}
				found = true
			case "response.completed", "response.incomplete":
				return inconclusivePersistent("stream", status)
			}
		}
		if found {
			return rejected
		}
	}
	return inconclusivePersistent("stream", status)
}
