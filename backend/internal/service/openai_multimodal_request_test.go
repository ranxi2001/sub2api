//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMultimodalImageForward(t *testing.T) {
	img := "data:image/png;base64," + strings.Repeat("AQID", 1<<18)
	const text = `{"type":"input_text","text":"compare"}`
	image := `{"type":"input_image","image_url":"` + img + `"}`
	for _, content := range []string{image + "," + text, text + "," + image, image + "," + image} {
		for _, legacy := range []bool{false, true} {
			setup := newAstraOAuthSetup(t, false)
			setup.svc.cfg.Gateway.OpenAILegacyCompatibilityMode = legacy
			setup.upstream.resp = wsSSEGuardHTTPUpstream().resp
			raw := `{"model":"gpt-6.3-astra","instructions":"compare","stream":true,"store":false,"input":[{"type":"message","role":"user","content":[` + content + `]}]}`
			body := []byte(raw)
			PreserveOpenAIWSHandshakeClientSource(setup.c, body)
			_, err := setup.svc.Forward(setup.c.Request.Context(), setup.c, setup.account, body)
			require.NoError(t, err)
			require.Len(t, setup.upstream.requests, 1)
			wire := setup.upstream.lastBody
			if setup.upstream.lastReq.Header.Get("Content-Encoding") == "zstd" {
				wire = decodeZstd(t, wire)
			}
			var got, want []map[string]string
			require.NoError(t, json.Unmarshal([]byte(gjson.GetBytes(wire, "input.0.content").Raw), &got))
			require.NoError(t, json.Unmarshal([]byte("["+content+"]"), &want))
			require.True(t, reflect.DeepEqual(got, want), "image content or order changed")
			require.True(t, string(body) == raw, "client input was modified")
			require.Contains(t, setup.rec.Body.String(), "response.completed")
		}
	}
}

func TestMultimodalEffortHistory(t *testing.T) {
	for _, tc := range []struct{ history, want string }{
		{`{"type":"configuration_update","reasoning":{"effort":"high"}}`, "high"},
		{`{"type":"configuration\u005fupdate","reasoning":{"effort":"low"}}`, "low"},
		{`{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"future"}}`, "persistent"},
		{`{"type":"configuration_update","reasoning":{"effort":"disabled"}},{"type":"configuration_update","reasoning":{"effort":"high"}}`, "high"},
	} {
		for _, pad := range []string{"", strings.Repeat("A", 1<<20), strings.Repeat("_", 129) + strings.Repeat("B", 1<<20)} {
			raw := `{"model":"gpt-6.3-astra","reasoning":{"effort":"medium"},"input":[{"role":"user","content":[{"type":"input_image","image_url":"` + pad + `"}]},` + tc.history + `]}`
			require.Equal(t, tc.want, UpstreamEffectiveEffort([]byte(raw)))
		}
	}
}

func TestMultimodalSampling(t *testing.T) {
	pad := strings.Repeat("A", 1<<20)
	for _, tc := range []struct {
		extra  string
		edited bool
	}{
		{`,"metadata":{"temperature":"keep"}`, false},
		{`,"top_p":0.2,"temperature":0.3,"top_logprobs":2,"logprobs":true`, true},
		{`,"include":["message.output_text.logprobs","reasoning.encrypted_content"]`, true},
		{`,"include":["message.output_text.\u006cogprobs","reasoning.encrypted_content"]`, true},
	} {
		raw := `{"model":"gpt-6.3-astra","input":"` + pad + `"` + tc.extra + `}`
		out, changed, err := normalizeGPT6ResponsesSampling([]byte(raw), "gpt-6.3-astra")
		require.NoError(t, err)
		require.Equal(t, tc.edited, changed)
		require.True(t, gjson.GetBytes(out, "input").Str == pad)
		if !changed {
			require.True(t, string(out) == raw)
			continue
		}
		for _, key := range []string{"temperature", "top_p", "top_logprobs", "logprobs"} {
			require.False(t, gjson.GetBytes(out, key).Exists())
		}
		if strings.Contains(tc.extra, "include") {
			require.Equal(t, `["reasoning.encrypted_content"]`, gjson.GetBytes(out, "include").Raw)
		}
	}
}

func TestMultimodalRecoveryWire(t *testing.T) {
	original := []byte(strings.TrimSuffix(issue715OpaqueBody, "}") + `,"metadata":{"pad":"` + strings.Repeat("a", 1<<20) + `"}}`)
	for _, mode := range []string{"original", "equal-size rewrite", "missing", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			svc := &OpenAIGatewayService{cfg: &config.Config{}}
			svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			c, _ := newTurnStateTestContext(t, 715, "fixture-session")
			c.Set("api_key", &APIKey{ID: 715, GroupID: int64Ptr(715)})
			ctx := svc.WithOpenAIAgentMessageRecovery(context.Background(), c, original, "fixture-session", "gpt-6-astra")
			req, err := svc.buildUpstreamRequest(ctx, c, account, bytes.Clone(original), "test", true, "", false)
			require.NoError(t, err)
			defer req.Body.Close()
			switch mode {
			case "equal-size rewrite":
				other := bytes.Replace(original, []byte("fixture-child"), []byte("fixture-other"), 1)
				require.Len(t, other, len(original))
				require.False(t, bytes.Equal(other, original))
				replacement, err := svc.buildUpstreamRequest(ctx, c, account, other, "test", true, "", false)
				require.NoError(t, err)
				defer replacement.Body.Close()
				req.GetBody = replacement.GetBody
			case "missing":
				req.GetBody = nil
			case "truncated":
				req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(original[:len(original)-1])), nil }
			}
			finish, err := svc.prepareOpenAIAgentRecoveryAttempt(ctx, account, req)
			if mode != "original" {
				var refused *OpenAIAgentRecoveryError
				require.ErrorAs(t, err, &refused)
				return
			}
			require.NoError(t, err)
			finish(false)
			var wg sync.WaitGroup
			for range 3 {
				wg.Go(func() {
					r, err := req.GetBody()
					if err != nil {
						t.Error(err)
						return
					}
					defer r.Close()
					var buf bytes.Buffer
					if _, err := io.Copy(&buf, r); err != nil || !bytes.Equal(buf.Bytes(), original) {
						t.Error("reader did not reproduce full wire body")
					}
				})
			}
			wg.Wait()
			body, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.True(t, bytes.Equal(body, original))
		})
	}
}

func TestMultimodalDuplicateKeysAndDepth(t *testing.T) {
	nested := func(depth int, value string) string {
		return strings.Repeat("[", depth) + value + strings.Repeat("]", depth)
	}
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"a":1,"\u0061":2}`, false}, {`{"a":1,"A":2}`, true},
		{`{"error":{"code":"a","code":"b"}}`, false},
		{`{"n":1e9999}`, true}, {`{"a":1}{}`, false}, {`{"a":`, false},
		{nested(128, "0"), true}, {nested(129, ""), true}, {nested(129, "0"), false},
	} {
		require.Equal(t, tc.want, openAIEncryptedJSONUnambiguous([]byte(tc.body)), tc.body)
	}
}
