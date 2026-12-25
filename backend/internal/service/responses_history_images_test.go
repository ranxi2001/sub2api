//go:build unit

package service

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func historyToolPair(id, url string) string {
	return fmt.Sprintf(`{"type":"custom_tool_call","call_id":"%[1]s","name":"view","input":"{}","status":"completed"}, {"type":"custom_tool_call_output","call_id":"%[1]s","output":[{"type":"input_text","text":"keep me"},{"type":"input_image","detail":"original","image_url":"%[2]s"}]}`, id, url)
}

func TestResponsesHistoryImagesSelectsCompleteOlderBatches(t *testing.T) {
	const url = "data:image/png;base64,QUJD"
	const call = `{"type":"function_call","call_id":"%s"}`
	const output = `{"type":"function_call_output","call_id":"%s","output":[{"type":"input_image","image_url":"data:image/jpeg;base64,aQ=="},{"type":"input_image","image_url":"data:image/png;base64,QUJD"}]}`
	old := historyToolPair("a", url)
	batch := strings.Join([]string{fmt.Sprintf(call, "b"), fmt.Sprintf(call, "c"), fmt.Sprintf(output, "c"), fmt.Sprintf(output, "b")}, ",")
	run := func(s string) []historyImageCandidate {
		t.Helper()
		require.True(t, gjson.Valid(s))
		return historyImageCandidates(context.Background(), gjson.Parse(s))
	}
	body := `  { "input":[` + old + "," + batch + `,{"type":"message","role":"user","content":"continue"}]}`
	urls := run(body)
	require.Len(t, urls, 1)
	require.Equal(t, url, urls[0].url.Str)
	standalone := `{"type":"function_call_output","namespace":"agent","name":"notice","output":"plain text"}`
	require.Len(t, run(strings.Replace(body, `"input":[`, `"input":[`+standalone+",", 1)), 1)
	require.Equal(t, strings.Index(body, url)-1, urls[0].url.Index)
	manyFields := strings.Builder{}
	for i := 0; i < maxHistoryFields; i++ {
		fmt.Fprintf(&manyFields, `"f%d":0,`, i)
	}
	for name, invalid := range map[string]string{
		"excess_keys":     strings.Replace(body, `"input":[`, manyFields.String()+`"input":[`, 1),
		"user_role":       strings.Replace(body, `"output":[`, `"role":"user","output":[`, 1),
		"single":          `{"input":[` + old + `]}`,
		"duplicate_input": strings.Replace(body, `"input":[`, `"input":[],"input":[`, 1),
		"duplicate_url":   strings.Replace(body, `"image_url":`, `"image_url":"ignored","image_url":`, 1),
		"escaped_url":     strings.Replace(body, "image/png", `image\/png`, 1),
		"orphan":          strings.Replace(body, `"call_id":"a"`, `"call_id":"orphan"`, 1),
		"pending":         strings.Replace(body, `"completed"`, `"in_progress"`, 1),
		"wrong_type":      strings.Replace(body, "custom_tool_call_output", "function_call_output", 1),
		"duplicate_id":    strings.ReplaceAll(body, `"call_id":"b"`, `"call_id":"a"`),
		"trigger":         strings.Replace(body, `"input":[`, `"input":[{"type":"compaction_trigger"},`, 1),
		"reference":       strings.Replace(body, `"input":[`, `"input":[{"type":"item_reference","id":"old"},`, 1),
		"trailing_call":   strings.Replace(body, `"input":[`, `"input":[{"type":"function_call","call_id":"open"},`, 1),
	} {
		t.Run(name, func(t *testing.T) { require.Empty(t, run(invalid)) })
	}
}

func TestResponsesHistoryImagesPreserveUnrelatedBytes(t *testing.T) {
	url := responsesHistoryTestURL("png", responsesHistoryTestImage(t, "png"))
	body := []byte(` { "model":"fixture", "cost":1.000e-07, "tools":[{"type":"function","name":"test"}], "input":[` +
		historyToolPair("old", url) + `,{"type":"agent_message","encrypted_content":"opaque"},` +
		historyToolPair("latest", url) + `,{"type":"message","role":"user","content":[{"type":"input_image","image_url":"` + url + `"}]}] }`)
	before := bytes.Clone(body)
	run := func(ctx context.Context) ([]byte, ResponsesHistoryImageReport, error) {
		// Exercise the inner transformation directly with a small fixture.
		return compactResponsesHistoryImages(ctx, parseRawJSONView(body), body, config.ResponsesHistoryImagesConfig{MaxMiB: 1}, ResponsesHistoryImageReport{Before: len(body), After: len(body)})
	}
	out, report, err := run(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, report.Reduced)
	require.Equal(t, "compacted", report.Outcome)
	require.Less(t, len(out), len(body))
	require.Equal(t, before, body)
	replacement := gjson.GetBytes(out, "input.1.output.1.image_url").Str
	require.True(t, strings.HasPrefix(replacement, "data:image/png;base64,"))
	require.Equal(t, strings.Replace(string(before), url, replacement, 1), string(out))
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(32<<10))
	defer release()
	_, _, err = run(ctx)
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
	require.NoError(t, httputil.ReserveRequestBodyMemory(ctx, 32<<10), "scratch reservation leaked")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = run(canceled)
	require.ErrorIs(t, err, context.Canceled)
}

func TestResponsesHistoryImagesProtectedInputs(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	require.True(t, historyImageRewriteAllowed(req, gjson.Parse(`{"previous_response_id":null}`)))
	require.False(t, historyImageRewriteAllowed(req.WithContext(WithRecoveredContextPrivacy(req.Context())), gjson.Parse(`{}`)))
	for _, key := range []string{"previous_response_id", "conversation", "conversation_id"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		require.False(t, historyImageRewriteAllowed(req, gjson.Parse(fmt.Sprintf(`{"%s":"owned"}`, key))))
	}
	for _, name := range []string{"Content-MD5", "Signature", "Signature-Input", "Digest", "Content-Digest", "Repr-Digest", "X-Amz-Content-Sha256", "Authorization"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		req.Header.Set(name, "AWS4-fixture")
		require.False(t, historyImageRewriteAllowed(req, gjson.Parse(`{}`)))
	}
}

func TestResponsesHistoryImagesProductionSize(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic payload")
	}
	// Opt into the full-size experiment locally without charging the normal
	// unit suite for a 100+ MiB image body on each shard.
	if os.Getenv("RUN_LARGE_HISTORY_TEST") != "1" {
		t.Skip("set RUN_LARGE_HISTORY_TEST=1 for the full-size experiment")
	}
	img := image.NewRGBA(image.Rect(0, 0, 960, 1080))
	_, err := rand.NewChaCha8([32]byte{42}).Read(img.Pix)
	require.NoError(t, err)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	require.NoError(t, enc.Encode(&buf, img))
	url := responsesHistoryTestURL("png", buf.Bytes())
	var raw bytes.Buffer
	raw.Grow(110 << 20)
	raw.WriteString(`{"model":"fixture","input":[`)
	for i := 0; i < 26; i++ {
		if i > 0 {
			raw.WriteByte(',')
		}
		raw.WriteString(historyToolPair(fmt.Sprint(i), url))
	}
	raw.WriteString(`]}`)
	body := raw.Bytes()
	require.Greater(t, len(body), 100<<20)
	ctx, release := httputil.WithRequestBodyMemoryBudget(context.Background(), httputil.NewBodyMemoryBudget(512<<20))
	defer release()
	out, r, err := compactResponsesHistoryImages(ctx, parseRawJSONView(body), body, config.ResponsesHistoryImagesConfig{CompactMiB: 80, MaxMiB: 96}, ResponsesHistoryImageReport{Before: len(body), After: len(body)})
	require.NoError(t, err)
	require.Equal(t, "compacted", r.Outcome)
	require.Less(t, len(out), 80<<20)
	require.True(t, gjson.ValidBytes(out))
	require.True(t, gjson.GetBytes(out, "input.51.output.1.image_url").Str == url)
	t.Logf("before=%d after=%d reduced=%d", len(body), len(out), r.Reduced)
}

func TestResponsesHistoryImagesPolicyBoundaries(t *testing.T) {
	policy := config.ResponsesHistoryImagesConfig{Mode: "compact", APIKeyIDs: []int64{42}, WarnMiB: 1, CompactMiB: 2, MaxMiB: 3}
	key := &APIKey{ID: 42}
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	req.Header.Set("Signature-Input", "fixture")
	for _, tc := range []struct {
		mode string
		size int
		want string
	}{
		{"compact", (1 << 20) - 1, ""},
		{"compact", 1 << 20, "warn"},
		{"compact", (2 << 20) - 1, "warn"},
		{"compact", 2 << 20, "protected"},
		{"compact", 3 << 20, "protected"},
		{"compact", (3 << 20) + 1, "too_large"},
		{"warn", (3 << 20) + 1, "warn"},
		{"off", (3 << 20) + 1, ""},
	} {
		body := []byte("{}" + strings.Repeat(" ", tc.size-2))
		policy.Mode = tc.mode
		out, report, err := new(OpenAIGatewayService).PrepareResponsesHistoryImages(req, key, body, policy)
		require.NoError(t, err)
		require.Equal(t, tc.want, report.Outcome)
		if tc.want == "too_large" {
			require.Nil(t, out)
		} else {
			require.Same(t, &body[0], &out[0])
		}
	}
}

func TestResponsesHistoryImagesWorkerSaturation(t *testing.T) {
	for i := 0; i < cap(responsesHistoryWorkers); i++ {
		responsesHistoryWorkers <- struct{}{}
		defer func() { <-responsesHistoryWorkers }()
	}
	const url = "data:image/png;base64,AQ=="
	body := []byte(`{"input":[` + historyToolPair("a", url) + "," + historyToolPair("b", url) + `]}`)
	root := parseRawJSONView(body)
	out, report, err := compactResponsesHistoryImages(context.Background(), root, body, config.ResponsesHistoryImagesConfig{MaxMiB: 1}, ResponsesHistoryImageReport{})
	require.NoError(t, err)
	require.Equal(t, "busy", report.Outcome)
	require.Equal(t, body, out)
	out, _, err = compactResponsesHistoryImages(context.Background(), root, body, config.ResponsesHistoryImagesConfig{}, ResponsesHistoryImageReport{})
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
	require.Nil(t, out)
}

func TestResponsesHistoryImagesRecheckSelectedAccount(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	require.True(t, account.AllowsResponsesHistoryImageRewrite(PlatformOpenAI))
	account.Extra = map[string]any{"openai_passthrough": true}
	require.False(t, account.AllowsResponsesHistoryImageRewrite(PlatformOpenAI))
	account.Type = AccountTypeOAuth
	account.Extra = map[string]any{"openai_excel_bps": true}
	require.False(t, account.AllowsResponsesHistoryImageRewrite(PlatformOpenAI))
	account = &Account{Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_protocol": APIProtocolResponses}}
	require.True(t, account.AllowsResponsesHistoryImageRewrite(PlatformDeepseek))
	require.False(t, account.AllowsResponsesHistoryImageRewrite(PlatformOpenAI))
	account.Credentials["api_protocol"] = APIProtocolChatCompletions
	require.False(t, account.AllowsResponsesHistoryImageRewrite(PlatformDeepseek))
	account = &Account{Platform: PlatformGateway}
	require.False(t, account.AllowsResponsesHistoryImageRewrite(PlatformOpenAI))
}

func TestResponsesHistoryImagesOmitOnlyAsNeeded(t *testing.T) {
	url := responsesHistoryTestURL("png", responsesHistoryTestImage(t, "png"))
	const capBytes = 1 << 20
	prefix := `{"input":[` + historyToolPair("old", url) + "," + historyToolPair("middle", url) + "," + historyToolPair("new", url) + `,{"role":"user","content":[{"type":"input_image","image_url":"` + url + `"}]}]}`
	// Set the cap just below the body with both thumbnails. The older image
	// must be omitted, the middle one kept as a preview and both protected
	// images and all text kept verbatim.
	thumb, ok := new(historyImageDecoder).thumbnail(context.Background(), url)
	require.True(t, ok)
	pad := capBytes - len(prefix) + 2*(len(url)-len(thumb))
	for _, tc := range []struct {
		name  string
		extra int
		allow bool
		want  string
	}{
		{"exact_limit", 0, true, "compacted"},
		{"opt_out", 1, false, "too_large"},
		{"supersede_one_preview", 1, true, "omitted"},
		{"protected_content_too_large", capBytes, true, "too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(prefix + strings.Repeat(" ", pad+tc.extra))
			before := bytes.Clone(body)
			out, report, err := compactResponsesHistoryImages(context.Background(), parseRawJSONView(body), body, config.ResponsesHistoryImagesConfig{CompactMiB: 1, MaxMiB: 1, OmitOldImages: tc.allow}, ResponsesHistoryImageReport{Before: len(body), After: len(body)})
			require.NoError(t, err)
			require.True(t, bytes.Equal(before, body))
			require.Equal(t, tc.want, report.Outcome)
			if tc.want == "too_large" {
				require.Nil(t, out)
				require.Zero(t, report.Omitted)
				return
			}
			require.True(t, gjson.ValidBytes(out))
			require.Equal(t, len(out), report.After)
			require.LessOrEqual(t, len(out), capBytes)
			require.Equal(t, 3, bytes.Count(out, []byte("keep me")))
			require.Equal(t, url, gjson.GetBytes(out, "input.5.output.1.image_url").Str)
			require.Equal(t, url, gjson.GetBytes(out, "input.6.content.0.image_url").Str)
			require.Equal(t, thumb, gjson.GetBytes(out, "input.3.output.1.image_url").Str)
			if tc.want == "omitted" {
				require.Equal(t, 1, report.Omitted)
				require.Equal(t, 1, report.Reduced)
				require.Contains(t, gjson.GetBytes(out, "input.1.output.1.text").Str, "omitted")
			} else {
				require.Zero(t, report.Omitted)
				require.Equal(t, 2, report.Reduced)
				require.Equal(t, capBytes, len(out))
			}
		})
	}
}

func TestResponsesHistoryImagesOmitBeyondDecodeBudget(t *testing.T) {
	url := responsesHistoryTestURL("jpeg", responsesHistoryTestImage(t, "jpeg"))
	var pairs []string
	for i := 0; i < maxHistoryDecodes+5; i++ {
		pairs = append(pairs, historyToolPair(fmt.Sprint(i), url))
	}
	pairs[0] = strings.Replace(pairs[0], `"detail"`, `"extension":"preserve","detail"`, 1)
	body := []byte(`{"input":[` + strings.Join(pairs, ",") + "]}")
	candidates := historyImageCandidates(context.Background(), parseRawJSONView(body))
	edits, size, omitted := omitOldHistoryImages(candidates, nil, len(body), 1)
	require.Greater(t, omitted, maxHistoryDecodes)
	require.Equal(t, len(pairs)-2, omitted)
	out, ok := applyJSONSpanEdits(body, edits)
	require.True(t, ok)
	require.Equal(t, size, len(out))
	require.True(t, gjson.ValidBytes(out))
	require.Contains(t, string(out), pairs[0])
	require.Contains(t, string(out), pairs[len(pairs)-1])
}
