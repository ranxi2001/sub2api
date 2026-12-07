package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIssue1231NativeTurnStateUsesBoundProxyRepeatedly(t *testing.T) {
	a := initialProxyAccountFixture()
	a.Credentials["access_token"] = "synthetic-token"
	u := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok"))}}
	s := ticketTestService(t, config.OpenAICodexTicketConfig{Enabled: true, FailClosed: true, Models: []string{"gpt-6-astra"}}, u)
	for range 3 {
		req := httptest.NewRequest(http.MethodPost, chatgptCodexAPIURL, strings.NewReader(`{"model":"gpt-6-astra"}`))
		req.Header.Set(openAICodexTurnStateHeader, "synthetic-native-state")
		req.Header.Set("Authorization", "Bearer synthetic-token")
		resp, err := s.doOpenAIUpstream(req, "http://outside.invalid:8080", a)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, a.Proxy.URL(), u.lastProxyURL)
		require.Equal(t, "synthetic-native-state", u.lastReq.Header.Get(openAICodexTurnStateHeader))
		require.Equal(t, "Bearer synthetic-token", u.lastReq.Header.Get("Authorization"))
	}
	require.Len(t, u.requests, 3, "exactly one send per request")
	h := http.Header{}
	h.Set(openAICodexTurnStateHeader, "synthetic-native-state")
	proxy, release, err := s.pinCodexTicketWSAcquire(context.Background(), h, a)
	require.NoError(t, err)
	defer release()
	require.Equal(t, a.Proxy.URL(), proxy)
	a.Proxy = nil
	req := httptest.NewRequest(http.MethodPost, chatgptCodexAPIURL, nil)
	_, err = s.doOpenAIUpstream(req, "", a)
	require.ErrorIs(t, err, ErrOAuthInitialProxyUnavailable)
	require.Len(t, u.requests, 3)
}

func TestIssue1231ManagedGrantRetainsBoundProxy(t *testing.T) {
	for _, kind := range []string{"codex", "bps", "siwc"} {
		t.Run(kind, func(t *testing.T) {
			reauth, repo := connectionTypeService(AccountTypeOAuth)
			a := initialProxyAccountFixture()
			a.ID = 42
			reauth.accounts = &reauthTestAccountReader{account: a}
			repo.managed = true
			grant := &OpenAIAuthConnection{ID: "c910c45b-79a0-4367-a1dc-60e12210e199", AccountID: 42, Kind: kind, Status: "active", RefreshState: "idle", Revision: 1, Preferred: true, Capabilities: []string{"responses"}}
			require.NoError(t, reauth.encryptConnectionCredentials(grant, map[string]any{"access_token": "synthetic-issued", "expires_at": strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)}))
			repo.rows = []*OpenAIAuthConnection{grant}
			u := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok"))}}
			s := &OpenAIGatewayService{excelOAuthReauth: reauth, httpUpstream: u, cfg: &config.Config{}}
			projected, err := s.prepareAuthConnection(context.Background(), nil, a, a, "gpt-6-astra")
			require.NoError(t, err)
			require.Equal(t, a.ProxyID, projected.ProxyID)
			require.Same(t, a.Proxy, projected.Proxy)
			req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", nil)
			req.Header.Set("Authorization", "Bearer synthetic-issued")
			req.Header.Set(openAICodexTurnStateHeader, "legacy-state")
			resp, err := s.doPriorityObservedHTTP(req, "http://outside.invalid:8080", projected)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, a.Proxy.URL(), u.lastProxyURL)
			require.Equal(t, "Bearer synthetic-issued", u.lastReq.Header.Get("Authorization"))
			require.Empty(t, u.lastReq.Header.Get(openAICodexTurnStateHeader))
			grant.Revision++
			_, err = s.doPriorityObservedHTTP(req, a.Proxy.URL(), projected)
			require.Error(t, err)
			require.Len(t, u.requests, 1, "revoked/changed authorization still cannot send")
		})
	}
}

func TestIssue1231LocalProxyErrorDoesNotBecomeUpstreamRetry(t *testing.T) {
	for _, cause := range []error{ErrOAuthInitialProxyUnavailable, ErrOAuthInitialProxyRouteConflict} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		err := (&OpenAIGatewayService{}).handleOpenAIUpstreamTransportError(context.Background(), c, initialProxyAccountFixture(), cause, false)
		require.ErrorIs(t, err, cause)
		var retry *UpstreamFailoverError
		require.NotErrorAs(t, err, &retry)
		require.Equal(t, http.StatusServiceUnavailable, c.Writer.Status())
		_, exists := c.Get(OpsUpstreamErrorsKey)
		require.False(t, exists)
	}
}

func TestIssue1231RetiredBorrowedTicketIsNotReused(t *testing.T) {
	s := ticketTestService(t, config.OpenAICodexTicketConfig{Enabled: true, Models: []string{"gpt-6-astra"}}, nil)
	for _, persisted := range []bool{false, true} {
		a := ticketTestAccount(5)
		attachReadyCodexTicket(a, "gpt-6-astra")
		ticket, ok := a.Extra[openAICodexTicketExtraKey("gpt-6-astra")].(openAICodexTicket)
		require.True(t, ok)
		ticket.Acquisition = "reuse"
		ticket.SourceAccountID = 9
		if persisted {
			a.Extra[openAICodexTicketExtraKey("gpt-6-astra")] = ticket
		} else {
			a.Extra = nil
			s.openaiCodexTickets.Store(openAICodexTicketKey(a.ID, "gpt-6-astra"), &ticket)
		}
		require.Nil(t, s.lookupOpenAICodexTicket(a, "gpt-6-astra"))
	}
}
