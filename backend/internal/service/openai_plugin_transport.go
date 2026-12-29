package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (s *OpenAIGatewayService) SetPluginManager(manager *PluginManager) {
	s.pluginManager = manager
}

// doOpenAIUpstream 只在 OpenAI OAuth 能力绑定已启用时把真实请求交给插件。
// 插件返回标准 http.Response，响应解析、错误映射、SSE 和计费仍由现有核心链处理。
func (s *OpenAIGatewayService) doOpenAIUpstream(request *http.Request, proxyURL string, account *Account) (result *http.Response, resultErr error) {
	if account.upstreamRoute != nil && request.Context().Value(upstreamRouteSentKey{}) == nil {
		return sendUpstreamRoute(account, request, s.cfg, s.validateUpstreamBaseURL, func(routed *http.Request) (*http.Response, error) {
			return s.doOpenAIUpstream(routed, proxyURL, account)
		})
	}
	if account.RequiresFixedEgress() {
		if err := account.ValidateInitialProxy(); err != nil {
			return nil, err
		}
		// Native turn-state belongs to this OAuth session. Keep the saved exit;
		// it does not opt this request into the independent harvest route.
		proxyURL = openAIAccountProxyURL(account)
	}
	if err := verifyDeepseekFileDestination(request.Context(), s.cache, account, request.URL); err != nil {
		return nil, &deepseekDestinationError{err}
	}
	if _, ok := request.Context().Value(deepseekReferencesKey{}).(deepseekReferences); ok && (account.Platform == PlatformDeepseek || isDeepseekOfficialHost(request.URL.String())) {
		request = request.WithContext(WithHTTPUpstreamRedirectsDisabled(request.Context()))
	}
	route, scoped := openAIRequestProxyFromContext(request.Context(), account.ID)
	// A fresh admission snapshot may disable request routing after acquisition.
	// Reject before send rather than bypassing the scope's cancellation/body fence.
	if route != nil && !account.OpenAIRequestProxyEnabled() {
		return nil, denyOpenAITurn("account_binding_changed")
	}
	if account.OpenAIRequestProxyEnabled() {
		if !scoped {
			return nil, errOpenAIRequestProxyUnavailable
		}
		var bindErr error
		request, bindErr = route.bind(request)
		if bindErr != nil {
			return nil, bindErr
		}
		proxyURL = route.proxy
		callerCtx := request.Context()
		defer func() {
			route.complete(callerCtx, result, resultErr, nil)
		}()
		if s.codexTicketPinsEgress(request, account) || account.AuthConnectionID != "" {
			return nil, errOpenAIRequestProxyUnavailable
		}
	}
	if s.excelOAuthReauth != nil {
		if err := s.excelOAuthReauth.validateAuthConnectionPolicy(request.Context(), account); err != nil {
			return nil, err
		}
	}
	if account != nil && account.AuthConnectionID != "" {
		if s.excelOAuthReauth == nil {
			return nil, fmt.Errorf("authorization connection service unavailable")
		}
		if err := s.excelOAuthReauth.ValidateAuthConnectionSend(request.Context(), account); err != nil {
			return nil, err
		}
	}
	var phaseGuard *openAIHTTPPhaseGuard
	request, phaseGuard = s.guardOpenAIHTTPRequest(request, account)
	request, finishHeaderTimeout := guardOpenAIResponseHeaderTimeout(request, account)
	defer func() {
		if result != nil && result.Request == nil {
			result.Request = request
		}
		if result != nil && result.Request != nil {
			result.Request = result.Request.WithContext(context.WithValue(result.Request.Context(), openAI429WeeklyObservedAtKey{}, time.Now()))
		}
		result, resultErr = phaseGuard.finish(result, resultErr)
		resultErr = finishHeaderTimeout(result, resultErr)
	}()
	if phaseGuard != nil && phaseGuard.ctx.Err() != nil {
		return nil, context.Cause(phaseGuard.ctx)
	}
	request, safetyInfo := s.applySafetyPromptToRequest(request, account)
	defer func() {
		if result != nil {
			result = s.wrapSafetyPromptResponse(result, safetyInfo)
		}
	}()
	if account.IsSIWCEnabled() {
		if request.URL == nil || request.URL.Scheme != "https" || request.URL.Host != "api.openai.com" || request.URL.Path != "/v1/responses" {
			return nil, fmt.Errorf("SIWC request must use the official Responses endpoint")
		}
		// Compatibility adapters can add internal headers after building a request.
		// Enforce SIWC headers at the final send boundary as well.
		authorization := request.Header.Get("Authorization")
		applySIWCRequestHeaders(request)
		request.Host = ""
		if err := s.priorityLatencyBeforeSend(request.Context(), account); err != nil {
			return nil, err
		}
		if err := s.fenceAuthConnectionEgress(request.Context(), request, account); err != nil {
			return nil, err
		}
		observeAttempt := s.observePriorityAttempt(request, account)
		request, groupGuard := guardGroupFailoverAttempt(request)
		if groupGuard != nil && groupGuard.ctx.Err() != nil {
			resp, err := groupGuard.finish(nil, context.Cause(groupGuard.ctx))
			APIKeyGroupFailoverFromContext(request.Context()).observeUpstreamResult(request.Context(), resp, err)
			return resp, err
		}
		resp, err := sendWithFailover(request, account, func(req *http.Request) (*http.Response, error) {
			return s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
		})
		resp, err = groupGuard.finish(resp, err)
		APIKeyGroupFailoverFromContext(request.Context()).observeUpstreamResult(request.Context(), resp, err)
		observeAttempt(resp, err)
		if err == nil && resp != nil && resp.StatusCode == http.StatusUnauthorized && s.excelOAuthReauth != nil {
			var cache OpenAITokenCache
			if s.openAITokenProvider != nil {
				cache = s.openAITokenProvider.tokenCache
			}
			s.excelOAuthReauth.rejectSIWCAccessToken(request.Context(), account, strings.TrimPrefix(authorization, "Bearer "), cache)
		}
		return resp, err
	}
	request = s.stickBoundCodexTicketRequest(request, account)
	boundTicket := s.codexTicketRequestBound(request, account)
	observationTicket := s.boundCodexTicket(request, account)
	observationHeaders := request.Header.Clone()
	releaseChat := func() {}
	if boundTicket {
		releaseChat = s.holdCodexTicketChat(account)
	}
	proxyURL, release, err := s.pinCodexTicketEgress(request, account, proxyURL)
	if err != nil {
		releaseChat()
		return nil, err
	}
	defer func() {
		observe := resultErr == nil && result != nil && result.StatusCode == http.StatusOK
		result, resultErr = attachCodexTicketEgressRelease(result, resultErr, func() {
			release()
			releaseChat()
			if observe {
				s.observeScheduledAstraCandy(request.Context(), observationHeaders, account, observationTicket)
			}
		})
	}()
	defer func() {
		if resultErr == nil {
			// Fast admission may have installed the ticket inside the upstream
			// adapter. Capture the binding before observation can revoke it.
			observedRequest := request
			if result != nil && result.Request != nil && s.codexTicketRequestBound(result.Request, account) {
				// Timing/fallback layers clone request headers before the routing
				// adapter installs a newly acquired bundle. Observe the sent copy.
				observedRequest = result.Request
			}
			if ticket := s.boundCodexTicket(observedRequest, account); ticket != nil {
				observationTicket = ticket
				observationHeaders = observedRequest.Header.Clone()
			}
			responseBound := boundTicket || s.codexTicketRequestBound(observedRequest, account)
			s.observeCodexTicketResponse(observedRequest, result, account)
			if responseBound && codexResponseMismatches(observedRequest, result, account) && s.settingService.CodexTicketStrictResponse(request.Context()) {
				if result.Body != nil {
					_ = result.Body.Close()
				}
				result = nil
				resultErr = ErrCodexTicketResponseRejected
			}
		}
	}()
	// Keep ticket observation/strict validation around the final response,
	// while every egress attempt retains its own plugin routing and trace.
	return s.doUpstreamWithProxyFallback(request.Context(), request, account, proxyURL)
}

// doOpenAIAccountTestUpstream applies the same stored ticket and transport lifecycle
// as production forwarding. Use the final payload model, after mapping/normalization;
// a self-harvested ticket must not depend on membership in the gateway-reuse target list.
func (s *AccountTestService) doOpenAIAccountTestUpstream(
	request *http.Request,
	proxyURL string,
	account *Account,
	useTLSFallback bool,
	body []byte,
) (result *http.Response, resultErr error) {
	gateway := s.openaiGatewayService
	if account.RequiresFixedEgress() {
		if err := account.ValidateInitialProxy(); err != nil {
			return nil, err
		}
		proxyURL = openAIAccountProxyURL(account)
	}
	if gateway != nil && gateway.excelOAuthReauth != nil {
		if err := gateway.excelOAuthReauth.validateAuthConnectionPolicy(request.Context(), account); err != nil {
			return nil, err
		}
	}
	if account.AuthConnectionID != "" {
		if gateway == nil || gateway.excelOAuthReauth == nil {
			return nil, fmt.Errorf("authorization connection service unavailable")
		}
		// Reuse the production final send fence after all preparation/waits;
		// managed grants cannot enter legacy ticket or plugin restoration.
		resp, err := gateway.doOpenAIUpstream(request, proxyURL, account)
		if err == nil && resp != nil && resp.StatusCode == http.StatusUnauthorized {
			_ = gateway.excelOAuthReauth.FailAuthConnection(request.Context(), account, resp.StatusCode)
		}
		return resp, err
	}
	if account.OpenAIRequestProxyEnabled() {
		if account.AuthConnectionID != "" {
			return nil, errOpenAIRequestProxyUnavailable
		}
		// Scope acquisition is independent of optional plugin/ticket services.
		scopeService := gateway
		if scopeService == nil {
			scopeService = &OpenAIGatewayService{}
		}
		ctx, release, err := scopeService.beginOpenAIRequestProxy(request.Context(), nil, account)
		if err != nil {
			return nil, err
		}
		request = request.WithContext(ctx)
		route, _ := openAIRequestProxyFromContext(ctx, account.ID)
		request, err = route.bind(request)
		if err != nil {
			release()
			return nil, err
		}
		proxyURL = route.proxy
		defer func() {
			route.complete(request.Context(), result, resultErr, release)
		}()
	}
	model := extractOpenAICodexTicketModel(body)
	if gateway != nil && !IsAstraSourceAcquisition(request.Context()) && request.URL != nil && request.URL.String() == chatgptCodexAPIURL &&
		isOpenAICodexTicketAccount(account, model) && gateway.openAICodexTicketEnabledContext(request.Context()) &&
		gateway.openAICodexTicketGatedModel(model) {
		if err := gateway.applyOpenAICodexTicket(request.Context(), account, model, request.Header, "sse"); err != nil {
			return nil, err
		}
		if expected, independent := request.Context().Value(oauth429ExecutionKey{}).(*oauth429Execution); independent {
			ticket := gateway.boundCodexTicket(request, account)
			if ticket == nil || ticket.AccountID != expected.AccountID || (ticket.SourceAccountID != 0 && ticket.SourceAccountID != expected.AccountID) {
				return nil, fmt.Errorf("independent test cannot use another account's ticket")
			}
		}
		// This restores the complete cookie/egress bundle, holds it until body close,
		// observes replacements and enforces the configured strict response policy.
		request = request.WithContext(context.WithValue(request.Context(), astraCandySkipObservationKey{}, true))
		resp, err := gateway.doOpenAIUpstream(request, proxyURL, account)
		recordOAuth429TestStatus(request, account.ID, resp, err)
		return resp, err
	}
	_, independent429 := request.Context().Value(oauth429ExecutionKey{}).(*oauth429Execution)
	if s.pluginManager != nil && !account.OpenAIRequestProxyEnabled() && !independent429 {
		response, handled, err := s.pluginManager.RoundTripOpenAIOAuth(request.Context(), request, proxyURL, account)
		if handled {
			if options, ok := pelicanTestOptionsFromContext(request.Context()); ok && options.nativeOAuthTransport != nil && !IsAstraSourceAcquisition(request.Context()) {
				*options.nativeOAuthTransport = false
			}
			return response, err
		}
	}
	// Ticket admission (including donor tickets) and handled plugin requests
	// returned above. Only this native transport may certify an own OAuth 401.
	if options, ok := pelicanTestOptionsFromContext(request.Context()); ok && options.nativeOAuthTransport != nil && !IsAstraSourceAcquisition(request.Context()) {
		*options.nativeOAuthTransport = true
	}
	if useTLSFallback {
		return timedAccountTestUpstream(s.httpUpstream).DoWithTLS(
			request,
			proxyURL,
			account.ID,
			account.Concurrency,
			s.tlsFPProfileService.ResolveTLSProfile(account),
		)
	}
	return timedAccountTestUpstream(s.httpUpstream).Do(request, proxyURL, account.ID, account.Concurrency)
}
