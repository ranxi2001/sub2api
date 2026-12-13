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

const astraPersistentModel = "gpt-6.3-astra"
const astraPersistentBody = `{"model":"` + astraPersistentModel + `","reasoning":{"effort":"disabled"},"instructions":"Reply with OK.","input":[{"role":"user","content":[{"type":"input_text","text":"OK?"}]}],"stream":true,"store":false}`

type AstraPersistentProbeResult struct {
	Verdict    string `json:"verdict"`
	Reason     string `json:"reason,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

func inconclusivePersistent(reason string, status int) AstraPersistentProbeResult {
	return AstraPersistentProbeResult{Verdict: "inconclusive", Reason: reason, HTTPStatus: status}
}

func (s *AccountTestService) ProbeAstraPersistent(ctx context.Context, accountID int64) (AstraPersistentProbeResult, error) {
	if s == nil || s.accountRepo == nil {
		return AstraPersistentProbeResult{}, errors.New("account test service unavailable")
	}
	a, err := s.accountRepo.GetByID(ctx, accountID)
	if err != nil {
		return AstraPersistentProbeResult{}, err
	}
	if a == nil {
		return AstraPersistentProbeResult{}, ErrAccountNotFound
	}
	release, ok := s.beginOpenAICodexStateProbe(accountID)
	if !ok {
		return AstraPersistentProbeResult{}, ErrOpenAICodexStateProbeBusy
	}
	defer release()
	return s.openaiGatewayService.probeAstraPersistent(ctx, a), nil
}

func (s *OpenAIGatewayService) probeAstraPersistent(ctx context.Context, a *Account) AstraPersistentProbeResult {
	if openAICodexStateProbeUnsupportedReason(a, astraPersistentModel, false) != "" || a.IsSIWCEnabled() || a.IsShadow() || a.IsExcelOAuth() || a.HasManagedOpenAIConnections() {
		return inconclusivePersistent("unsupported_account", 0)
	}
	// Never substitute another model or bypass the account's model selection.
	if !a.IsModelSupported(astraPersistentModel) || (!a.IsOpenAIPassthroughEnabled() && a.GetMappedModel(astraPersistentModel) != astraPersistentModel) {
		return inconclusivePersistent("model_scope", 0)
	}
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatgptCodexURL, strings.NewReader(astraPersistentBody))
	if err != nil {
		return inconclusivePersistent("unavailable", 0)
	}
	req.Close = true
	req.Header.Set("Authorization", "Bearer "+token)
	if err := resolveAndSetOpenAIChatGPTAccountHeaders(ctx, s.accountRepo, req.Header, a); err != nil {
		return inconclusivePersistent("auth", 0)
	}
	applyOpenAICodexTicketHarvestIdentity(req.Header, astraPersistentModel)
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
	return classifyAstraPersistent(resp.StatusCode, data)
}

type astraPersistentError struct {
	Message string `json:"message"`
	Param   string `json:"param"`
}

func (e astraPersistentError) matches() bool {
	if e.Param != "" && e.Param != "reasoning.effort" {
		return false
	}
	// A generic unsupported parameter, a model-not-found error, or a quoted
	// error in generated output is not evidence of this specific rejection.
	msg := strings.NewReplacer("‘", "'", "’", "'", "\"", "'").Replace(strings.ToLower(strings.TrimSpace(e.Message)))
	const signature = "unsupported value: 'disabled' is not supported with the '" + astraPersistentModel + "' model"
	return msg == signature || msg == signature+"." || strings.HasPrefix(msg, signature+". supported values are:")
}

func classifyAstraPersistent(status int, data []byte) AstraPersistentProbeResult {
	rejected := AstraPersistentProbeResult{Verdict: "rejected", HTTPStatus: status}
	if status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		var envelope struct {
			Error  astraPersistentError `json:"error"`
			Detail string               `json:"detail"`
		}
		if json.Unmarshal(data, &envelope) == nil && (envelope.Error.matches() || (envelope.Error.Message == "" && (astraPersistentError{Message: envelope.Detail}).matches())) {
			return rejected
		}
	}
	if status != http.StatusOK {
		return inconclusivePersistent("upstream", status)
	}
	if validateCodexProbeResponse(data, astraPersistentModel) == nil {
		return AstraPersistentProbeResult{Verdict: "accepted", HTTPStatus: status}
	}
	// Inspect only framed SSE failure events. Never search arbitrary output text.
	if strings.HasSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n\n") {
		found := false
		for _, payload := range openAICodexStateStreamEvents(data) {
			var ev struct {
				Type string `json:"type"`
				astraPersistentError
				Error    astraPersistentError `json:"error"`
				Response struct {
					Error astraPersistentError `json:"error"`
				} `json:"response"`
			}
			if json.Unmarshal(payload, &ev) != nil {
				return inconclusivePersistent("stream", status)
			}
			switch ev.Type {
			case "error":
				if !ev.Error.matches() && !ev.astraPersistentError.matches() {
					return inconclusivePersistent("stream", status)
				}
				found = true
			case "response.failed":
				if !ev.Response.Error.matches() {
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
