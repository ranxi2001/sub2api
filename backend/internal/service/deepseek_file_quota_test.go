//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestDeepseekUploadQuotaStopsBeforeSendAndReleasesDefiniteFailure(t *testing.T) {
	for _, status := range []int{200, 400, 500} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			cache := &testDeepseekFileCache{}
			sends := 0
			svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: cache,
				httpUpstream: &deepseekToolsHTTPUpstream{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					sends++
					require.Len(t, cache.holds[7], 1, "reserve before writing upstream")
					w.WriteHeader(status)
					if status == 200 {
						_, _ = io.WriteString(w, `{"id":"fixture-file","object":"file","bytes":0}`)
					} else {
						_, _ = io.WriteString(w, `{"error":{"message":"fixture rejection"}}`)
					}
				})}}
			svc.cfg.Gateway.DeepseekFileMaxCount = 1
			svc.cfg.Gateway.DeepseekFileMaxBytes = 6
			body, contentType := deepseekUploadForm(t, "user_data")
			run := func() error {
				c, _ := newDeepseekToolsTestContext("POST", "/v1/files", body)
				_, err := forwardDeepseekToolsTest(svc, c, newDeepseekToolsTestAccount("https://relay.test"), 7, "files_create", body, contentType)
				return err
			}
			err := run()
			if status == 200 {
				require.NoError(t, err)
				require.Empty(t, cache.holds[7])
				require.EqualValues(t, 6, cache.files[7]["fixture-file"].Bytes)
			} else {
				require.Error(t, err)
			}
			if status == 400 {
				require.Empty(t, cache.holds[7], "confirmed failure frees storage")
				require.Error(t, run())
				require.Equal(t, 2, sends)
			} else {
				if status == 500 {
					var failover *UpstreamFailoverError
					require.False(t, errors.As(err, &failover), "ambiguous upload must not be replayed")
					require.Len(t, cache.holds[7], 1)
				}
				require.Equal(t, 413, infraerrors.Code(run()))
				require.Equal(t, 1, sends, "quota rejection must not reach the upstream")
			}
		})
	}
}

func TestDeepseekUploadQuotaUnavailableStopsBeforeSend(t *testing.T) {
	cache := &testDeepseekFileCache{writeErr: errors.New("fixture Redis failure")}
	svc := &OpenAIGatewayService{cache: cache, httpUpstream: &deepseekToolsHTTPUpstream{handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("must not send") })}}
	body, ct := deepseekUploadForm(t, "user_data")
	c, _ := newDeepseekToolsTestContext("POST", "/v1/files", body)
	_, err := forwardDeepseekToolsTest(svc, c, newDeepseekToolsTestAccount("https://relay.test"), 7, "files_create", body, ct)
	require.Equal(t, 503, infraerrors.Code(err))
}

func TestDeepseekUploadQuotaCommitAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cache := &testDeepseekFileCache{}
	svc := &OpenAIGatewayService{cache: cache, httpUpstream: &deepseekToolsHTTPUpstream{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cancel()
		_, _ = io.WriteString(w, `{"id":"retained","object":"file"}`)
	})}}
	body, ct := deepseekUploadForm(t, "user_data")
	c, _ := newDeepseekToolsTestContext("POST", "/v1/files", body)
	r, err := svc.PrepareDeepseekToolsRequest(ctx, c, 7, "files_create", body, ct)
	require.NoError(t, err)
	_, err = svc.ForwardDeepseekTools(ctx, c, newDeepseekToolsTestAccount("https://relay.test"), r)
	require.NoError(t, err)
	require.Empty(t, cache.holds[7])
	require.EqualValues(t, 6, cache.files[7]["retained"].Bytes)
}

func TestDeepseekUploadRequiresExactlyOneFile(t *testing.T) {
	for _, count := range []int{0, 2} {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		for i := 0; i < count; i++ {
			part, err := w.CreateFormFile("file", "fixture.txt")
			require.NoError(t, err)
			_, err = part.Write([]byte("fixture"))
			require.NoError(t, err)
		}
		require.NoError(t, w.Close())
		_, err := (&OpenAIGatewayService{}).deepseekUploadMetadata(body.Bytes(), w.FormDataContentType())
		require.Equal(t, 400, infraerrors.Code(err))
	}
}
