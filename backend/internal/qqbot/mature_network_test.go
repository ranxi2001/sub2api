package qqbot

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestMatureQQDefaultTransportRejectsPrivateDestination(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"synthetic":true}`))
	}))
	defer upstream.Close()
	s := New(nil, nil, false, nil)
	_, _, err := s.request(context.Background(), "POST", upstream.URL+"/v1/responses", "synthetic-key", map[string]string{"input": "synthetic"}, 1024)
	require.Error(t, err, "untrusted private model destinations must be rejected before credentials leave the process")
	require.Zero(t, calls.Load(), "default transport must not reach private destinations")
}

func TestMatureQQRejectsTranslationAndSpecialPurposeIPs(t *testing.T) {
	for _, raw := range []string{"64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1", "198.18.0.1", "192.0.2.1", "240.0.0.1"} {
		require.False(t, publicIP(net.ParseIP(raw)), "special-purpose address must not pass the public destination policy: %s", raw)
	}
}

func TestManagedSiteOriginRequiresLoopbackOrWiredServerHost(t *testing.T) {
	for _, test := range []struct {
		name       string
		base       string
		serverHost string
		want       string
	}{
		{name: "wired IPv4", base: "http://10.253.235.3:8080", serverHost: "10.253.235.3", want: "http://10.253.235.3:8080"},
		{name: "loopback compatibility", base: "http://127.0.0.1:8080", serverHost: "10.253.235.3", want: "http://127.0.0.1:8080"},
		{name: "IPv6 loopback", base: "http://[::1]:8080", serverHost: "10.253.235.3", want: "http://[::1]:8080"},
		{name: "unrelated host", base: "http://10.253.235.4:8080", serverHost: "10.253.235.3"},
		{name: "userinfo", base: "http://user@10.253.235.3:8080", serverHost: "10.253.235.3"},
		{name: "https", base: "https://10.253.235.3:8080", serverHost: "10.253.235.3"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := New(nil, nil, false, nil)
			s.SetManagedSiteOrigin(test.base, test.serverHost)
			require.Equal(t, test.want, s.managedSiteBase)
		})
	}
}

func TestManagedSiteTransportUsesInternalEndpointOnlyForConfiguredKey(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"managed":true}`))
	}))
	defer upstream.Close()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))
	require.NoError(t, err)
	managedOrigin := "http://10.253.235.3:" + port
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	raw := `{"ai_connection":"site","site_api_key_id":1,"site_owner_id":2,"api_key":"managed-key"}`
	mock.ExpectQuery("SELECT value FROM settings").WithArgs(configKey).WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(raw))
	s := New(db, previewEncryptor{}, false, nil)
	s.SetManagedSiteOrigin(managedOrigin, "10.253.235.3")
	transport := &guardedBotTransport{s: s, internal: &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(upstream.URL, "http://"))
	}}}
	request, err := http.NewRequest(http.MethodPost, managedOrigin+"/v1/responses", nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer managed-key")
	response, err := transport.RoundTrip(request)
	require.NoError(t, err)
	response.Body.Close()
	require.Equal(t, int32(1), calls.Load())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestManagedSiteTransportRejectsMismatchedKeyAndExternalDestinations(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	raw := `{"ai_connection":"site","site_api_key_id":1,"site_owner_id":2,"api_key":"managed-key"}`
	mock.ExpectQuery("SELECT value FROM settings").WithArgs(configKey).WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(raw))
	s := New(db, previewEncryptor{}, false, nil)
	s.SetManagedSiteOrigin("http://10.253.235.3:8080", "10.253.235.3")
	transport := &guardedBotTransport{s: s, internal: &http.Transport{}, public: &http.Transport{DialContext: botPublicDial}}
	req, err := http.NewRequest(http.MethodPost, "http://10.253.235.3:8080/v1/responses", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer wrong-key")
	_, err = transport.RoundTrip(req)
	require.ErrorContains(t, err, "identity mismatch")
	require.NoError(t, mock.ExpectationsWereMet())

	for _, target := range []string{"http://example.com/v1/responses", "https://127.0.0.1/v1/responses"} {
		request, requestErr := http.NewRequest(http.MethodGet, target, nil)
		require.NoError(t, requestErr)
		_, requestErr = transport.RoundTrip(request)
		if strings.HasPrefix(target, "http:") {
			require.ErrorContains(t, requestErr, "requires public HTTPS")
		} else {
			require.ErrorContains(t, requestErr, "not public")
		}
	}
}
