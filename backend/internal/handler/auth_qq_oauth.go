package handler

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/oauth"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	qqOAuthCookiePath     = "/api/v1/auth/oauth/qq"
	qqOAuthStateCookie    = "qq_oauth_state"
	qqOAuthRedirectCookie = "qq_oauth_redirect"
	qqOAuthIntentCookie   = "qq_oauth_intent"
	qqOAuthBindUserCookie = "qq_oauth_bind_user"
	qqOAuthCookieMaxAge   = 600
)

func (h *AuthHandler) getQQOAuthConfig(ctx context.Context) (config.QQConnectConfig, error) {
	if h.settingSvc != nil {
		return h.settingSvc.GetQQConnectOAuthConfig(ctx)
	}
	if h.cfg == nil {
		return config.QQConnectConfig{}, infraerrors.ServiceUnavailable("CONFIG_NOT_READY", "config not loaded")
	}
	cfg := h.cfg.QQ
	if !cfg.Enabled {
		return config.QQConnectConfig{}, infraerrors.NotFound("OAUTH_DISABLED", "qq oauth login is disabled")
	}
	if cfg.FrontendRedirectURL == "" {
		cfg.FrontendRedirectURL = config.QQConnectDefaultFrontendRedirectURL
	}
	if err := cfg.Validate(); err != nil {
		return config.QQConnectConfig{}, infraerrors.InternalServer("OAUTH_CONFIG_INVALID", err.Error())
	}
	return cfg, nil
}

func setQQOAuthCookie(c *gin.Context, name, value string, maxAge int, secure bool) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: name, Value: encodeCookieValue(value), Path: qqOAuthCookiePath,
		MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

func clearQQOAuthCookies(c *gin.Context, secure bool) {
	for _, name := range []string{qqOAuthStateCookie, qqOAuthRedirectCookie, qqOAuthIntentCookie, qqOAuthBindUserCookie} {
		setQQOAuthCookie(c, name, "", -1, secure)
	}
}

func (h *AuthHandler) QQOAuthStart(c *gin.Context) {
	if !h.requireActionCaptchaForOAuthLoginStart(c) {
		return
	}
	cfg, err := h.getQQOAuthConfig(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	state, err := oauth.GenerateState()
	if err != nil {
		response.ErrorFrom(c, infraerrors.InternalServer("OAUTH_STATE_GEN_FAILED", "failed to generate oauth state").WithCause(err))
		return
	}
	browserSession, err := generateOAuthPendingBrowserSession()
	if err != nil {
		response.ErrorFrom(c, infraerrors.InternalServer("OAUTH_BROWSER_SESSION_GEN_FAILED", "failed to generate oauth browser session").WithCause(err))
		return
	}
	intent := normalizeOAuthIntent(c.Query("intent"))
	redirect := sanitizeFrontendRedirectPath(c.Query("redirect"))
	if intent == oauthIntentBindCurrentUser {
		redirect = firstNonEmpty(redirect, "/profile")
	} else {
		intent = oauthIntentLogin
		redirect = firstNonEmpty(redirect, "/dashboard")
	}
	secure := isRequestHTTPS(c)
	if intent == oauthIntentBindCurrentUser {
		bindUser, err := h.buildOAuthBindUserCookieFromContext(c)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		setQQOAuthCookie(c, qqOAuthBindUserCookie, bindUser, qqOAuthCookieMaxAge, secure)
	} else {
		setQQOAuthCookie(c, qqOAuthBindUserCookie, "", -1, secure)
	}
	setQQOAuthCookie(c, qqOAuthStateCookie, state, qqOAuthCookieMaxAge, secure)
	setQQOAuthCookie(c, qqOAuthRedirectCookie, redirect, qqOAuthCookieMaxAge, secure)
	setQQOAuthCookie(c, qqOAuthIntentCookie, intent, qqOAuthCookieMaxAge, secure)
	setOAuthPendingBrowserCookie(c, browserSession, secure)
	clearOAuthPendingSessionCookie(c, secure)
	captureOAuthPromoCode(c, secure)
	respondOAuthStart(c, buildQQAuthorizeURL(cfg, state))
}

func (h *AuthHandler) QQOAuthCallback(c *gin.Context) {
	ctx := c.Request.Context()
	cfg, err := h.getQQOAuthConfig(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	frontend := cfg.FrontendRedirectURL
	secure := isRequestHTTPS(c)
	clearQQOAuthCookies(c, secure)
	clearOAuthPromoCodeCookie(c, secure)
	// Callback errors and upstream failures must only expose fixed stage messages.
	if providerErr := strings.TrimSpace(c.Query("error")); providerErr != "" {
		redirectOAuthError(c, frontend, "provider_error", "qq_authorization_failed", "QQ authorization failed")
		return
	}
	code, state := strings.TrimSpace(c.Query("code")), strings.TrimSpace(c.Query("state"))
	if code == "" || state == "" {
		redirectOAuthError(c, frontend, "missing_params", "missing code/state", "")
		return
	}
	expectedState, err := readCookieDecoded(c, qqOAuthStateCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(state), []byte(expectedState)) != 1 {
		redirectOAuthError(c, frontend, "invalid_state", "invalid oauth state", "")
		return
	}
	browserSession, _ := readOAuthPendingBrowserCookie(c)
	if strings.TrimSpace(browserSession) == "" {
		redirectOAuthError(c, frontend, "missing_browser_session", "missing oauth browser session", "")
		return
	}
	redirect, _ := readCookieDecoded(c, qqOAuthRedirectCookie)
	intent, _ := readCookieDecoded(c, qqOAuthIntentCookie)
	redirect = sanitizeFrontendRedirectPath(redirect)
	payload := oauthPendingSessionPayload{
		Intent:            oauthIntentLogin,
		RedirectTo:        firstNonEmpty(redirect, "/dashboard"),
		BrowserSessionKey: browserSession,
	}
	if intent == oauthIntentBindCurrentUser {
		userID, err := h.readOAuthBindUserIDFromCookie(c, qqOAuthBindUserCookie)
		if err != nil {
			redirectOAuthError(c, frontend, "invalid_state", "invalid bind user cookie", "")
			return
		}
		user, err := findActiveUserByID(ctx, h.entClient(), userID)
		if err != nil {
			redirectOAuthError(c, frontend, "auth_required", infraerrors.Reason(err), infraerrors.Message(err))
			return
		}
		if user == nil {
			redirectOAuthError(c, frontend, "auth_required", "current user is required to bind QQ account", "")
			return
		}
		payload.Intent = oauthIntentBindCurrentUser
		payload.TargetUserID = &user.ID
		payload.RedirectTo = firstNonEmpty(redirect, "/profile")
		payload.ResolvedEmail = user.Email
	}

	httpClient := h.qqOAuthHTTPClient
	if httpClient == nil {
		httpClient = defaultQQOAuthHTTPClient
	}
	client := qqOAuthClient{config: cfg, httpClient: httpClient}
	accessToken, err := client.exchangeCode(ctx, code)
	if err != nil {
		redirectOAuthError(c, frontend, "provider_error", "qq_token_exchange_failed", "QQ token exchange failed")
		return
	}
	openID, err := client.getOpenID(ctx, accessToken)
	if err != nil {
		redirectOAuthError(c, frontend, "provider_error", "qq_openid_fetch_failed", "QQ identity lookup failed")
		return
	}
	payload.Identity = service.PendingAuthIdentityKey{ProviderType: "qq", ProviderKey: cfg.AppID, ProviderSubject: openID}

	owner, err := h.findOAuthIdentityUser(ctx, payload.Identity)
	if err != nil {
		redirectOAuthError(c, frontend, "session_error", infraerrors.Reason(err), infraerrors.Message(err))
		return
	}
	if payload.Intent == oauthIntentBindCurrentUser && owner != nil && owner.ID != *payload.TargetUserID {
		redirectOAuthError(c, frontend, "ownership_conflict", "AUTH_IDENTITY_OWNERSHIP_CONFLICT", "auth identity already belongs to another user")
		return
	}
	info, err := client.getUserInfo(ctx, accessToken, openID)
	if err != nil {
		redirectOAuthError(c, frontend, "provider_error", "qq_userinfo_fetch_failed", "QQ profile lookup failed")
		return
	}

	// OpenID is scoped to the QQ app. Hash both values into a valid email local part.
	sum := sha256.Sum256([]byte(cfg.AppID + "\x00" + openID))
	syntheticEmail := fmt.Sprintf("qq-%x%s", sum[:16], service.QQConnectSyntheticEmailDomain)
	nickname := strings.TrimSpace(info.Nickname)
	payload.UpstreamIdentityClaims = map[string]any{
		"email": syntheticEmail, "subject": openID, "openid": openID,
		"username": nickname, "suggested_display_name": nickname,
		"suggested_avatar_url": firstNonEmpty(strings.TrimSpace(info.AvatarLarge), strings.TrimSpace(info.AvatarSmall)),
	}
	payload.CompletionResponse = map[string]any{"redirect": payload.RedirectTo}
	if payload.Intent == oauthIntentLogin {
		if owner != nil {
			payload.TargetUserID = &owner.ID
			payload.ResolvedEmail = owner.Email
		} else {
			payload.ResolvedEmail = syntheticEmail
			// QQ supplies no verified email. Account creation uses the shared email flow.
			registrationEnabled := h.settingSvc != nil && h.settingSvc.IsRegistrationEnabled(ctx)
			payload.CompletionResponse["step"] = oauthPendingChoiceStep
			payload.CompletionResponse["create_account_allowed"] = registrationEnabled
			payload.CompletionResponse["force_email_on_signup"] = true
			payload.CompletionResponse["choice_reason"] = "third_party_signup"
			if !registrationEnabled {
				payload.CompletionResponse["step"] = "bind_login_required"
				payload.CompletionResponse["existing_account_bindable"] = true
				payload.CompletionResponse["choice_reason"] = "signup_blocked_redirect_to_bind"
			}
		}
	}
	if err := h.createOAuthPendingSession(c, payload); err != nil {
		redirectOAuthError(c, frontend, "session_error", infraerrors.Reason(err), infraerrors.Message(err))
		return
	}
	redirectToFrontendCallback(c, frontend)
}
