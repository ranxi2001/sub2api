//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type testDeepseekFileCache struct {
	schedulerTestGatewayCache
	files            map[int64]map[string]DeepseekFile
	holds            map[int64]map[string]int64
	nextHold         int
	getErr, writeErr error
	onSave           func()
}

func (c *testDeepseekFileCache) SaveDeepseekFile(_ context.Context, userID int64, f DeepseekFile) error {
	if c.onSave != nil {
		c.onSave()
	}
	if c.writeErr != nil {
		return c.writeErr
	}
	if c.files == nil {
		c.files = make(map[int64]map[string]DeepseekFile)
	}
	if c.files[userID] == nil {
		c.files[userID] = make(map[string]DeepseekFile)
	}
	c.files[userID][f.ID] = f
	return nil
}

func (c *testDeepseekFileCache) LookupDeepseekFiles(_ context.Context, userID int64, ids []string) (map[string]DeepseekFile, error) {
	files := make(map[string]DeepseekFile)
	for _, id := range ids {
		if f, ok := c.files[userID][id]; ok {
			files[id] = f
		}
	}
	return files, c.getErr
}

func (c *testDeepseekFileCache) ListDeepseekFiles(_ context.Context, userID int64, page DeepseekFilePage) ([]DeepseekFile, error) {
	files := []DeepseekFile{}
	cursor, found := c.files[userID][page.Cursor]
	if page.Cursor != "" && !found {
		return nil, ErrDeepseekFileCursor
	}
	desc := page.Descending != page.Before
	compare := func(a, b DeepseekFile) int {
		n := a.CreatedAt.Compare(b.CreatedAt)
		if n == 0 {
			n = strings.Compare(a.ID, b.ID)
		}
		if desc {
			return -n
		}
		return n
	}
	for _, f := range c.files[userID] {
		if (page.Purpose == "" || page.Purpose == f.Purpose) && (page.Cursor == "" || compare(f, cursor) > 0) && (f.ExpiresAt == 0 || f.ExpiresAt > time.Now().Unix()) {
			files = append(files, f)
		}
	}
	slices.SortFunc(files, compare)
	return files[:min(len(files), page.Limit+1)], c.getErr
}

func (c *testDeepseekFileCache) DeleteDeepseekFile(_ context.Context, userID, accountID int64, id string) error {
	if c.files[userID][id].AccountID == accountID {
		delete(c.files[userID], id)
	}
	return c.writeErr
}

func TestAnthropicFileIDs(t *testing.T) {
	const file = `{"type":"image","source":{"type":"file","file_id":"b"}}`
	const document = `{"type":"document","source":{"type":"file","file_id":"a"}}`
	const inline = `{"type":"image","source":{"type":"base64","data":"x"}}`
	const nested = `{"type":"tool_result","tool_use_id":"call","content":[` + file + `]}`
	for _, tc := range []struct {
		name, content string
		want          []string
	}{
		{"file", file, []string{"b"}}, {"document", document, []string{"a"}}, {"nested tool result", nested, []string{"b"}},
		{"inline", inline, nil}, {"text", `{"type":"text","text":"plain"}`, nil},
		{"ordered distinct references", file + "," + document + "," + nested + "," + inline, []string{"b", "a"}},
	} {
		body := []byte(`{"messages":[{"role":"user","content":[` + tc.content + `]}]}`)
		require.Equal(t, tc.want, deepseekFileIDs(body, APIProtocolAnthropic), tc.name)
	}
}

func TestDeepseekFileReferencesPinEachProtocol(t *testing.T) {
	ctx := context.Background()
	groupID := int64(163)
	owner := Account{ID: 163, Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Status: StatusActive,
		Schedulable: true, Concurrency: 50, Priority: 99, GroupIDs: []int64{groupID}}
	other := owner
	other.ID, other.Priority = 167, 1
	cache := &testDeepseekFileCache{}
	require.NoError(t, cache.SaveDeepseekFile(ctx, 1, DeepseekFile{ID: "f", AccountID: owner.ID, Origin: DefaultDeepseekBaseURL}))
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: cache,
		accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{owner, other}}}
	selectAccount := func(ctx context.Context, failed map[int64]struct{}) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
		return svc.SelectAccountWithSchedulerForCapability(ctx, &groupID, "", "", "deepseek-flash", failed,
			OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true, PlatformDeepseek)
	}
	base, _, err := selectAccount(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, other.ID, base.Account.ID)
	base.ReleaseFunc()
	for _, tt := range []struct{ protocol, body string }{
		{APIProtocolAnthropic, `{"messages":[{"content":[{"type":"document","source":{"type":"file","file_id":"f"}}]}]}`},
		{APIProtocolChatCompletions, `{"messages":[{"content":[{"type":"file","file_id":"f"}]}]}`},
		{APIProtocolChatCompletions, `{"messages":[{"content":[{"type":"file","file":{"file_id":"f"}}]}]}`},
		{APIProtocolResponses, `{"input":[{"content":[{"type":"input_file","file_id":"f"}]}]}`},
		{APIProtocolResponses, `{"input":[{"type":"function_call_output","output":[{"type":"input_image","file_id":"f"}]}]}`},
	} {
		t.Run(tt.protocol, func(t *testing.T) {
			pinned, _, err := svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, tt.protocol, 1, []byte(tt.body))
			require.NoError(t, err)
			got, decision, err := selectAccount(pinned, nil)
			require.NoError(t, err)
			require.Equal(t, owner.ID, got.Account.ID)
			require.True(t, decision.StickySessionHit)
			got.ReleaseFunc()
			_, _, err = selectAccount(pinned, map[int64]struct{}{owner.ID: {}})
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			_, _, err = svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, tt.protocol, 2, []byte(tt.body))
			require.Equal(t, 400, infraerrors.Code(err))
		})
	}
}

func TestDeepseekFileReferencesMixedOwnersAndStoreFailure(t *testing.T) {
	ctx := context.Background()
	cache := &testDeepseekFileCache{}
	svc := &OpenAIGatewayService{cache: cache}
	for _, f := range []DeepseekFile{{ID: "a", AccountID: 1, Origin: DefaultDeepseekBaseURL}, {ID: "b", AccountID: 2, Origin: DefaultDeepseekBaseURL}} {
		require.NoError(t, cache.SaveDeepseekFile(ctx, 1, f))
	}
	for _, tc := range []struct {
		ids    []string
		status int
	}{
		{[]string{"a", "b"}, 400}, {[]string{"a", "missing"}, 404},
	} {
		id, err := lookupDeepseekFileBinding(ctx, svc.cache, 1, tc.ids)
		require.Equal(t, tc.status, infraerrors.Code(err))
		require.Zero(t, id)
	}
	cache.getErr = errors.New("redis unavailable")
	for _, cache := range []GatewayCache{cache, &schedulerTestGatewayCache{}, nil} {
		svc.cache = cache
		_, err := lookupDeepseekFileBinding(ctx, svc.cache, 1, []string{"a"})
		require.Equal(t, 503, infraerrors.Code(err))
		_, _, err = svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, APIProtocolChatCompletions, 1,
			[]byte(`{"messages":[{"content":[{"type":"file","file_data":"inline"}]}]}`))
		require.NoError(t, err)
	}
}

func TestDeepseekFileOwnerUnavailable(t *testing.T) {
	for _, state := range []string{"available", "unavailable", "missing", "wrong platform", "other group"} {
		t.Run(state, func(t *testing.T) {
			groupID := int64(24)
			ownerID := int64(1)
			owner := Account{ID: ownerID, Platform: PlatformDeepseek, Type: AccountTypeAPIKey,
				Status: StatusActive, Schedulable: true, Concurrency: 50, GroupIDs: []int64{groupID}}
			other := owner
			other.ID = 2
			if state == "unavailable" {
				until := time.Now().Add(time.Minute)
				owner.TempUnschedulableUntil = &until
			}
			if state == "wrong platform" {
				owner.Platform = PlatformOpenAI
			}
			accounts := []Account{owner, other}
			if state == "missing" {
				accounts = []Account{other}
			}
			if state == "other group" {
				owner.GroupIDs = []int64{1234}
				accounts[0] = owner
			}
			var acquired, released []int64
			cfg := &config.Config{}
			cfg.Gateway.OpenAIScheduler.StickyEscapeEnabled = true
			cfg.Gateway.Scheduling.StickySessionWaitTimeout = time.Second
			cfg.Gateway.Scheduling.StickySessionMaxWaiting = 3
			svc := &OpenAIGatewayService{
				accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts},
				cache:       &schedulerTestGatewayCache{},
				cfg:         cfg,
				concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{
					acquireResults: map[int64]bool{1: true, 2: true},
					acquiredIDs:    &acquired,
					releasedIDs:    &released,
				}),
			}
			ctx := context.Background()
			selection, decision, err := svc.SelectAccountWithSchedulerForCapability(withDeepseekFileAccount(ctx, ownerID), &groupID, "", "", "deepseek-flash", nil,
				OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true, PlatformDeepseek)
			switch state {
			case "available":
				require.NoError(t, err)
				require.NotNil(t, selection)
				require.Equal(t, int64(1), selection.Account.ID)
				require.True(t, selection.Acquired)
				require.True(t, decision.StickySessionHit)
				selection.ReleaseFunc()
				require.Equal(t, []int64{1}, released)
			default:
				require.ErrorIs(t, err, ErrNoAvailableAccounts)
				require.Nil(t, selection)
			}
			require.NotContains(t, acquired, int64(2), "file owner pin must never fall back to another account")
		})
	}
}

func TestPrepareDeepseekFileIngressLegacyResponsesFlatFileID(t *testing.T) {
	store := &testDeepseekFileCache{}
	require.NoError(t, store.SaveDeepseekFile(context.Background(), 7, DeepseekFile{
		ID:        "file-owned-1",
		AccountID: 42,
		Origin:    "https://api.deepseek.com",
	}))
	svc := &OpenAIGatewayService{
		cfg:   &config.Config{},
		cache: store,
	}

	ownedBody := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":[{"type":"file","file_id":"file-owned-1"},{"type":"text","text":"summarize"}]}]}`)
	ctx, normalized, err := svc.PrepareDeepseekFileIngress(context.Background(), PlatformDeepseek, APIProtocolResponses, 7, ownedBody)
	require.NoError(t, err)
	require.Equal(t, []string{"file-owned-1"}, deepseekFileIDs(normalized, APIProtocolResponses))
	require.Equal(t, int64(42), ctx.Value(deepseekFileAccountKey{}))

	foreignBody := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":[{"type":"file","file_id":"file-foreign-9"},{"type":"text","text":"summarize"}]}]}`)
	_, _, err = svc.PrepareDeepseekFileIngress(context.Background(), PlatformDeepseek, APIProtocolResponses, 7, foreignBody)
	require.Error(t, err)
}

func TestDeepseekToolsSchedulerCapabilityAndFilePin(t *testing.T) {
	const groupID int64 = 163
	for _, mode := range []string{"advanced", "load batch", "simple priority"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = mode == "load batch"
			relay := Account{ID: 1, Platform: PlatformDeepseek, Type: AccountTypeAPIKey,
				Status: StatusActive, Schedulable: true, Concurrency: 2, Priority: 1, GroupIDs: []int64{groupID},
				Credentials: map[string]any{"base_url": "https://chat-only.example"}}
			official := relay
			official.ID, official.Priority, official.Credentials = 2, 2, nil
			owner := official
			owner.ID, owner.Priority = 3, 3
			store := &testDeepseekFileCache{}
			svc := &OpenAIGatewayService{cfg: cfg, cache: store,
				accountRepo:        schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: []Account{relay, official, owner}}},
				concurrencyService: NewConcurrencyService(&schedulerTestConcurrencyCache{})}
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			if mode == "advanced" {
				svc.rateLimitService = newOpenAIAdvancedSchedulerRateLimitService("true")
			}
			require.Equal(t, mode == "advanced", svc.getOpenAIAccountScheduler(t.Context(), false) != nil)
			group := groupID
			selectAccount := func(ctx context.Context, exclude map[int64]struct{}) (*AccountSelectionResult, error) {
				r, _, err := svc.SelectAccountWithSchedulerForCapability(ctx, &group, "", "", "", exclude,
					OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityDeepseekTools, false, false, false, PlatformDeepseek)
				return r, err
			}
			first, err := selectAccount(t.Context(), map[int64]struct{}{owner.ID: {}})
			require.NoError(t, err)
			require.Equal(t, official.ID, first.Account.ID)
			first.ReleaseFunc()
			pinned := withDeepseekFileAccount(t.Context(), owner.ID)
			got, err := selectAccount(pinned, nil)
			require.NoError(t, err)
			require.Equal(t, owner.ID, got.Account.ID)
			got.ReleaseFunc()
			_, err = selectAccount(pinned, map[int64]struct{}{owner.ID: {}})
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			_, err = selectAccount(withDeepseekFileAccount(t.Context(), relay.ID), nil)
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
		})
	}
}

func (c *testDeepseekFileCache) ReserveDeepseekFileUpload(_ context.Context, userID, size int64, maxFiles int, maxBytes int64) (string, error) {
	if c.writeErr != nil {
		return "", c.writeErr
	}
	count, total := 0, int64(0)
	for _, f := range c.files[userID] {
		if f.ExpiresAt == 0 || f.ExpiresAt > time.Now().Unix() {
			count++
			total += f.Bytes
		}
	}
	for _, n := range c.holds[userID] {
		count++
		total += n
	}
	if count+1 > maxFiles || total+size > maxBytes {
		return "", ErrDeepseekFileQuota
	}
	if c.holds == nil {
		c.holds = make(map[int64]map[string]int64)
	}
	if c.holds[userID] == nil {
		c.holds[userID] = make(map[string]int64)
	}
	c.nextHold++
	token := fmt.Sprintf("fixture-%d", c.nextHold)
	c.holds[userID][token] = size
	return token, nil
}
func (c *testDeepseekFileCache) ReleaseDeepseekFileUpload(_ context.Context, userID int64, token string) error {
	delete(c.holds[userID], token)
	return nil
}
func (c *testDeepseekFileCache) CommitDeepseekFileUpload(ctx context.Context, userID int64, f DeepseekFile, token string) error {
	size, ok := c.holds[userID][token]
	if !ok || size != f.Bytes {
		return errors.New("missing fixture reservation")
	}
	if err := c.SaveDeepseekFile(ctx, userID, f); err != nil {
		return err
	}
	return c.ReleaseDeepseekFileUpload(ctx, userID, token)
}

func TestIssue1160DeepseekFilePrefilter(t *testing.T) {
	for _, body := range []string{"", `{}`, `{"input":"ordinary text"}`, `{"input_text":"a_b_c"}`, `{"file_data":"inline"}`, `_file_i`, `FILE_I`, `not JSON`} {
		require.False(t, deepseekMayHaveFileID([]byte(body)), body)
	}
	// All six letters can be independently uppercased. EqualFold in the
	// existing collector accepts every variant, including duplicate keys.
	for mask := 0; mask < 64; mask++ {
		key := []byte("file_id")
		bit := 0
		for i := range key {
			if key[i] != '_' {
				if mask&(1<<bit) != 0 {
					key[i] -= 'a' - 'A'
				}
				bit++
			}
		}
		body := []byte(`{"input":[{"type":"input_file","` + string(key) + `":"owned"}]}`)
		require.True(t, deepseekMayHaveFileID(body), string(key))
		require.Equal(t, []string{"owned"}, deepseekFileIDs(body, APIProtocolResponses), string(key))
	}
	for _, body := range []string{`{"text":"escaped\ntext"}`, `{"output":"\"a\"\\b\u003c\u001b\u003e"}`} {
		require.False(t, deepseekMayHaveFileID([]byte(body)), body)
	}
	for _, body := range []string{`{"fi\u006ce_id":"owned"}`, `{"file\u005Fid":"owned"}`, `{"bad":"\q"}`, `\`} {
		require.True(t, deepseekMayHaveFileID([]byte(body)), body)
	}
}

func TestIssue1160DeepseekFileIDsMatchBaseline(t *testing.T) {
	bodies := []string{
		``, `null`, `[]`, `not JSON`, `{"input":`,
		`{"input":"plain text","messages":[{"content":"text"}]}`,
		`{"input":[{"type":"input_file","file_data":"inline"}]}`,
		`{"input":[{"type":"input_file","fi\u006ce_id":"escaped"}]}`,
		`{"input":[{"type":"input_file","file_id":"first","FiLe_Id":"second","file_id":"first"}]}`,
		`{"input":[],"InPuT":[{"type":"input_image","FILE_ID":"duplicate-input"}]}`,
		`{"input":[{"type":"input_file","file_id":"truncated"}]`,
		`{"input":[{"type":"function_call_output","output":[{"type":"input_file","file_id":"tool"}]}]}`,
		`{"messages":[{"content":[{"type":"file","file":{"FILE_ID":"nested"}}]}]}`,
		`{"messages":[{"content":[{"type":"tool_result","content":[{"type":"document","source":{"type":"file","fi\u006ce_id":"nested"}}]}]}]}`,
		`{"messages":[{"content":[{"type":"text","type":"file","file_id":"duplicate-type"}]}]}`,
		`{"messages":[{"content":[],"content":[{"type":"file","file_id":"duplicate-content"}]}]}`,
		`{"input":[{"type":"input_file","file_id":null},{"type":"input_file","file_id":17}]}`,
		`{"input":[{"role":"user","content":"escaped \"text\""}]}`,
		`{"input":[{"role":"user","content":"escaped \\"text\\""}]}`,
	}
	for _, protocol := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
		t.Run(protocol, func(t *testing.T) {
			for _, raw := range bodies {
				body := []byte(raw)
				original := bytes.Clone(body)
				require.Equal(t, issue1160DeepseekFileIDsBaseline(body, protocol), deepseekFileIDs(body, protocol), raw)
				require.Equal(t, original, body, "collector must not mutate the client body")
			}
		})
	}
}

func TestIssue1160DeepseekFileOwnershipAfterPrefilter(t *testing.T) {
	store := &testDeepseekFileCache{}
	require.NoError(t, store.SaveDeepseekFile(t.Context(), 1, DeepseekFile{ID: "owned", AccountID: 42, Origin: DefaultDeepseekBaseURL}))
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: store}
	for _, fields := range []string{`"file_id":"owned"`, `"FiLe_Id":"owned"`, `"fi\u006ce_id":"owned"`, `"file_id":"owned","file_id":"foreign"`} {
		for _, tc := range []struct{ protocol, body string }{
			{APIProtocolResponses, `{"input":[{"type":"input_file",` + fields + `}]}`},
			{APIProtocolChatCompletions, `{"messages":[{"content":[{"type":"file","file":{` + fields + `}}]}]}`},
			{APIProtocolAnthropic, `{"messages":[{"content":[{"type":"document","source":{"type":"file",` + fields + `}}]}]}`},
		} {
			t.Run(tc.protocol+"/"+fields, func(t *testing.T) {
				body := []byte(tc.body)
				original := bytes.Clone(body)
				_, _, err := svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, tc.protocol, 2, body)
				require.ErrorContains(t, err, "Referenced file not found")
				ctx, _, err := svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, tc.protocol, 1, body)
				if strings.Contains(fields, "foreign") {
					require.ErrorContains(t, err, "Referenced file not found")
				} else {
					require.NoError(t, err)
					require.Equal(t, int64(42), ctx.Value(deepseekFileAccountKey{}))
					req := httptest.NewRequest("POST", DefaultDeepseekBaseURL+"/v1/responses", nil).WithContext(ctx)
					account := &Account{ID: 42, Platform: PlatformDeepseek}
					req = withDeepseekWireFiles(req, account, tc.protocol, body)
					require.NoError(t, verifyDeepseekFileDestination(req.Context(), store, account, req.URL))
					account.ID = 43
					require.ErrorContains(t, verifyDeepseekFileDestination(req.Context(), store, account, req.URL), "Referenced file not found")
					account.ID = 42
					req.URL.Host = "different.example"
					require.ErrorContains(t, verifyDeepseekFileDestination(req.Context(), store, account, req.URL), "Referenced file not found")
				}
				// An OpenAI-platform mapping must still verify the final DeepSeek
				// destination; ingress platform alone cannot bypass ownership.
				ctx, _, err = svc.PrepareDeepseekFileIngress(t.Context(), PlatformOpenAI, tc.protocol, 2, body)
				require.NoError(t, err)
				req := httptest.NewRequest("POST", DefaultDeepseekBaseURL+"/v1/responses", nil).WithContext(ctx)
				account := &Account{ID: 42, Platform: PlatformOpenAI}
				req = withDeepseekWireFiles(req, account, tc.protocol, body)
				require.ErrorContains(t, verifyDeepseekFileDestination(req.Context(), store, account, req.URL), "Referenced file not found")
				store.getErr = errors.New("fixture store unavailable")
				_, _, err = svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, tc.protocol, 1, body)
				require.Equal(t, 503, infraerrors.Code(err))
				store.getErr = nil
				require.Equal(t, original, body)
			})
		}
	}
}

func TestIssue1160DeepseekFileFreeIngressUnchanged(t *testing.T) {
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	for _, raw := range []string{
		`{"input":[{"role":"user","content":"ordinary text"}]}`,
		`{"messages":[{"role":"user","content":"legacy text"}]}`,
		`{"input":[{"type":"input_file","file_data":"inline"}]}`,
		`{"input":"escaped\ntext"}`, `{"input":`,
	} {
		for _, protocol := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
			for _, platform := range []string{PlatformOpenAI, PlatformDeepseek} {
				ctx := t.Context()
				body := []byte(raw)
				original := bytes.Clone(body)
				next, unchanged, err := svc.PrepareDeepseekFileIngress(ctx, platform, protocol, 1, body)
				require.NoError(t, err, raw)
				require.Equal(t, ctx, next)
				require.Equal(t, original, unchanged)
				require.Equal(t, original, body)
			}
		}
	}
}

func TestIssue1160DeepseekFilePrefilterRechecksRewrittenBody(t *testing.T) {
	// The two bodies deliberately have equal lengths and share the same backing
	// array. Neither length nor pointer identity can authorize reusing absence.
	body := []byte(`{"input":[{"type":"input_file","text_id":"owned"}]}`)
	original := bytes.Clone(body)
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	ctx := t.Context()
	unchangedCtx, unchanged, err := svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, APIProtocolResponses, 1, body)
	require.NoError(t, err)
	require.Equal(t, ctx, unchangedCtx)
	require.Equal(t, original, unchanged)
	copy(body[bytes.Index(body, []byte("text_id")):], "file_id")
	require.Len(t, body, len(original))
	require.Equal(t, []string{"owned"}, deepseekFileIDs(body, APIProtocolResponses))
	_, _, err = svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, APIProtocolResponses, 1, body)
	require.Equal(t, 503, infraerrors.Code(err), "a rewritten file reference must reach the ownership store")
	copy(body, original)
	_, unchanged, err = svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, APIProtocolResponses, 1, body)
	require.NoError(t, err)
	require.Equal(t, original, unchanged)
}

func FuzzIssue1160DeepseekFileIDs(f *testing.F) {
	for _, seed := range []string{`{}`, `{"input":[{"type":"input_file","file_id":"owned"}]}`, `{"input":[{"type":"input_file","fi\u006ce_id":"escaped"}]}`, `{"input":`, `{"FILE_ID":1,"file_id":2}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > 64<<10 {
			t.Skip("bounded synthetic collector fixture")
		}
		for _, protocol := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
			require.Equal(t, issue1160DeepseekFileIDsBaseline(body, protocol), deepseekFileIDs(body, protocol))
		}
	})
}

// Frozen collector from 7e7c459ead738dfeb0534bca457eb5fefc88c482, before the
// negative guard. Both benchmark arms consume the exact same synthetic bytes.
func issue1160DeepseekFileIDsBaseline(body []byte, protocol string) []string {
	var ids []string
	seen := make(map[string]bool)
	add := func(v gjson.Result) {
		id := v.String()
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	readID := func(v gjson.Result) { eachFileField(v, "file_id", add) }
	visitPart := func(block gjson.Result) {
		switch protocol {
		case APIProtocolAnthropic:
			if deepseekFileBlockType(block, "image", "document") {
				eachFileField(block, "source", func(source gjson.Result) {
					if deepseekFileBlockType(source, "file") {
						readID(source)
					}
				})
			}
		case APIProtocolChatCompletions:
			if deepseekFileBlockType(block, "file") {
				readID(block)
				eachFileField(block, "file", readID)
			}
		case APIProtocolResponses:
			if deepseekFileBlockType(block, "input_file", "input_image") {
				readID(block)
			}
		}
	}
	content := func(parts gjson.Result) {
		eachFilePart(parts, func(block gjson.Result) {
			visitPart(block)
			if protocol == APIProtocolAnthropic && deepseekFileBlockType(block, "tool_result") {
				eachFileField(block, "content", func(nested gjson.Result) { eachFilePart(nested, visitPart) })
			}
		})
	}
	field := "messages"
	if protocol == APIProtocolResponses {
		field = "input"
	}
	eachFileField(parseRawJSONView(body), field, func(messages gjson.Result) {
		eachFilePart(messages, func(message gjson.Result) {
			eachFileField(message, "content", content)
			if protocol == APIProtocolResponses {
				visitPart(message)
				eachFileField(message, "output", content)
			}
		})
	})
	return ids
}

var issue1160FileIDsBenchmarkCount int

func BenchmarkIssue1160DeepseekFileIDs(b *testing.B) {
	// Target sizes stop at 8 MiB plus the JSON envelope. Construction is untimed;
	// no real request data, upstream traffic, disk fixtures or global body cache.
	for _, size := range []int{1 << 10, 1 << 20, 8 << 20} {
		for _, shape := range []string{"long-text", "many-items", "escaped-text", "file-reference"} {
			var body []byte
			switch shape {
			case "many-items":
				item := `{"role":"user","content":[{"type":"input_text","text":"synthetic"}]}`
				body = []byte(`{"model":"fixture","input":[` + strings.Repeat(item+",", max(1, size/(len(item)+1))) + item + `]}`)
			case "escaped-text":
				body = []byte(`{"model":"fixture","input":"` + strings.Repeat(`x\n`, size/3) + `"}`)
			case "file-reference":
				body = []byte(`{"model":"fixture","input":[{"role":"user","content":"` + strings.Repeat("x", size) + `"},{"type":"input_file","file_id":"fixture-owned"}]}`)
			default:
				body = []byte(`{"model":"fixture","input":[{"role":"user","content":"` + strings.Repeat("x", size) + `"}]}`)
			}
			for _, impl := range []struct {
				name string
				read func([]byte, string) []string
			}{{"baseline", issue1160DeepseekFileIDsBaseline}, {"current", deepseekFileIDs}} {
				b.Run(fmt.Sprintf("%s/%d/%s", shape, size, impl.name), func(b *testing.B) {
					b.ReportAllocs()
					b.SetBytes(int64(len(body)))
					for b.Loop() {
						issue1160FileIDsBenchmarkCount = len(impl.read(body, APIProtocolResponses))
					}
				})
			}
		}
	}
}

// Frozen complete ingress helper from production 238160776d521cc70e0806081de0ffd48ab11b19.
// Only the method name differs; byte helpers retain their existing semantics.
func (s *OpenAIGatewayService) issue1160PrepareDeepseekFileIngressBaseline(ctx context.Context, platform, protocol string, userID int64, body []byte) (context.Context, []byte, error) {
	// No history-shape normalization can reveal a file_id absent from the
	// original bytes. Re-evaluate for each supplied body, including rewrites.
	if !deepseekMayHaveFileID(body) {
		return ctx, body, nil
	}
	fileBody := body
	if protocol == APIProtocolResponses && hasTopLevelJSONField(body, "messages") {
		if len(deepseekFileIDs(body, APIProtocolChatCompletions)) > 0 {
			normalized, _, err := normalizeOpenAIResponsesLegacyIngressWithConfig(s.cfg, body)
			if err != nil {
				return ctx, body, invalidFileRequest("Invalid legacy Responses file input")
			}
			fileBody = normalized
			if !hasDeepSeekCatalog(body) && !deepSeekChatWebHistory(body) {
				body = normalized
			}
		}
	}
	if protocol == APIProtocolChatCompletions && chatUsesResponsesShape(body) {
		protocol = APIProtocolResponses
	}
	ids := deepseekFileIDs(fileBody, protocol)
	if len(ids) == 0 {
		return ctx, body, nil
	}
	ref := deepseekReferences{userID: userID, ids: ids}
	if platform == PlatformDeepseek {
		var err error
		ref.binding, err = lookupDeepseekFileBinding(ctx, s.cache, userID, ids)
		if err != nil {
			return ctx, body, deepseekReferenceError(err)
		}
		ctx = withDeepseekFileAccount(ctx, ref.binding.accountID)
	}
	return context.WithValue(ctx, deepseekReferencesKey{}, ref), body, nil
}

type issue1160IngressFileCache struct {
	testDeepseekFileCache
	lookups [][]string
}

func (c *issue1160IngressFileCache) LookupDeepseekFiles(ctx context.Context, userID int64, ids []string) (map[string]DeepseekFile, error) {
	c.lookups = append(c.lookups, slices.Clone(ids))
	return c.testDeepseekFileCache.LookupDeepseekFiles(ctx, userID, ids)
}

func issue1160IngressCases() []struct{ name, body string } {
	return []struct{ name, body string }{
		{"empty", ``},
		{"plain", `{"input":"synthetic task"}`},
		{"escaped_text", `{"input":"synthetic\ntext"}`},
		{"text_marker", `{"input":"file_id is only text"}`},
		{"native", `{"input":[{"type":"input_file","file_id":"owned"}]}`},
		{"escaped_key", `{"in\u0070ut":[{"type":"input_file","fi\u006ce_id":"owned"}]}`},
		{"duplicate_id", `{"input":[{"type":"input_file","file_id":"owned","FiLe_Id":"foreign"}]}`},
		{"duplicate_input", `{"input":[],"InPuT":[{"type":"input_file","FILE_ID":"owned"}]}`},
		{"duplicate_content", `{"messages":[{"content":[],"content":[{"type":"file","file_id":"owned"}]}]}`},
		{"duplicate_type", `{"messages":[{"content":[{"type":"text","type":"file","file_id":"owned"}]}]}`},
		{"invalid_id", `{"input":[{"type":"input_file","file_id":null}]}`},
		{"truncated", `{"input":[{"type":"input_file","file_id":"owned"}]`},
		{"invalid_escape", `{"input":"\q","file_id":"owned"}`},
		{"trailing_json", `{"input":[{"type":"input_file","file_id":"owned"}]}{}`},
		{"invalid_utf8", "{\"input\":\"\xff\",\"file_id\":\"owned\"}"},
		{"scalar", `"file_id"`},
		{"array_root", `[{"file_id":"owned"}]`},
		{"legacy_flat", `{"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"legacy_nested", `{"messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"owned"}}]}]}`},
		{"legacy_escaped", `{"mess\u0061ges":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"legacy_duplicate", `{"messages":[],"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"legacy_case", `{"Messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"native_overrides_legacy", `{"input":[{"type":"input_file","file_id":"foreign"}],"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"empty_native_overrides_legacy", `{"input":[],"messages":[{"role":"user","content":[{"type":"file","file_id":"foreign"}]}]}`},
		{"legacy_tool_pair", `{"messages":[{"role":"assistant","tool_calls":[{"id":"call1","type":"function","function":{"name":"read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call1","content":[{"type":"file","file":{"file_id":"owned"}}]}]}`},
		{"legacy_catalog", `{"tools":[{"type":"deepseek_web_search"}],"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"legacy_signed_history", `{"input":[{"type":"web_search_call","signature":"synthetic"}],"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`},
		{"anthropic_tool_file", `{"messages":[{"content":[{"type":"tool_result","content":[{"type":"document","source":{"type":"file","file_id":"owned"}}]}]}]}`},
	}
}

func issue1160AssertIngressParity(t *testing.T, body []byte, platform, protocol string, userID int64, storeErr error) {
	t.Helper()
	ctx := t.Context()
	original := bytes.Clone(body)
	makeService := func() (*OpenAIGatewayService, *issue1160IngressFileCache) {
		store := &issue1160IngressFileCache{testDeepseekFileCache: testDeepseekFileCache{
			files:  map[int64]map[string]DeepseekFile{1: {"owned": {ID: "owned", AccountID: 42, Origin: DefaultDeepseekBaseURL}}},
			getErr: storeErr,
		}}
		return &OpenAIGatewayService{cfg: &config.Config{}, cache: store}, store
	}
	baseline, baselineStore := makeService()
	current, currentStore := makeService()
	wantCtx, wantBody, wantErr := baseline.issue1160PrepareDeepseekFileIngressBaseline(ctx, platform, protocol, userID, body)
	require.Equal(t, original, body, "baseline mutated input")
	gotCtx, gotBody, gotErr := current.PrepareDeepseekFileIngress(ctx, platform, protocol, userID, body)
	require.Equal(t, original, body, "current mutated input")
	require.Equal(t, wantBody, gotBody)
	require.Equal(t, fmt.Sprint(wantErr), fmt.Sprint(gotErr))
	require.Equal(t, infraerrors.Code(wantErr), infraerrors.Code(gotErr))
	require.Equal(t, wantCtx.Value(deepseekFileAccountKey{}), gotCtx.Value(deepseekFileAccountKey{}))
	require.Equal(t, wantCtx.Value(deepseekReferencesKey{}), gotCtx.Value(deepseekReferencesKey{}))
	require.Equal(t, baselineStore.lookups, currentStore.lookups, "ownership calls and ID order must match")
}

func TestIssue1160DeepseekIngressViewParity(t *testing.T) {
	for _, tc := range issue1160IngressCases() {
		t.Run(tc.name, func(t *testing.T) {
			for _, protocol := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
				for _, platform := range []string{PlatformOpenAI, PlatformDeepseek} {
					for _, userID := range []int64{1, 2} {
						issue1160AssertIngressParity(t, []byte(tc.body), platform, protocol, userID, nil)
					}
					issue1160AssertIngressParity(t, []byte(tc.body), platform, protocol, 1, errors.New("synthetic store failure"))
				}
			}
		})
	}
}

func TestIssue1160DeepseekIngressViewTruncationParity(t *testing.T) {
	for _, raw := range []string{
		`{"input":[{"type":"input_file","fi\u006ce_id":"owned"}]}`,
		`{"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`,
		`{"messages":[],"input":[{"type":"input_file","file_id":"foreign"}]}`,
	} {
		for end := 0; end <= len(raw); end++ {
			for _, protocol := range []string{APIProtocolResponses, APIProtocolChatCompletions, APIProtocolAnthropic} {
				issue1160AssertIngressParity(t, []byte(raw[:end]), PlatformDeepseek, protocol, 1, nil)
			}
		}
	}
}

func TestIssue1160DeepseekIngressViewRechecksRewrite(t *testing.T) {
	store := &testDeepseekFileCache{files: map[int64]map[string]DeepseekFile{
		1: {"owned": {ID: "owned", AccountID: 42, Origin: DefaultDeepseekBaseURL}},
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: store}
	body := []byte(`{"input":[{"type":"input_file","file_id":"owned"}]}`)
	ctx, _, err := svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, APIProtocolResponses, 1, body)
	require.NoError(t, err)
	require.Equal(t, int64(42), ctx.Value(deepseekFileAccountKey{}))
	// Keep the pointer and length, and pass the previous context back in. The
	// previous successful owner lookup must not authorize the rewritten ID.
	copy(body[bytes.Index(body, []byte("owned")):], "other")
	_, _, err = svc.PrepareDeepseekFileIngress(ctx, PlatformDeepseek, APIProtocolResponses, 1, body)
	require.ErrorContains(t, err, "Referenced file not found")
	req := httptest.NewRequest("POST", DefaultDeepseekBaseURL+"/v1/responses", nil).WithContext(ctx)
	account := &Account{ID: 42, Platform: PlatformDeepseek}
	req = withDeepseekWireFiles(req, account, APIProtocolResponses, body)
	require.ErrorContains(t, verifyDeepseekFileDestination(req.Context(), store, account, req.URL), "Referenced file not found")
	// Native input wins after normalization, even when the original legacy
	// view still contains a foreign reference that must not be reused.
	ctx, normalized, err := svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, APIProtocolResponses, 1,
		[]byte(`{"input":[],"messages":[{"role":"user","content":[{"type":"file","file_id":"other"}]}]}`))
	require.NoError(t, err)
	require.Nil(t, ctx.Value(deepseekReferencesKey{}))
	require.Empty(t, deepseekFileIDs(normalized, APIProtocolResponses))
	_, _, err = svc.PrepareDeepseekFileIngress(t.Context(), PlatformDeepseek, APIProtocolResponses, 1,
		[]byte(`{"input":[{"type":"input_file","file_id":"other"}],"messages":[{"role":"user","content":[{"type":"file","file_id":"owned"}]}]}`))
	require.ErrorContains(t, err, "Referenced file not found")
}

var issue1160IngressBenchmarkRefs int

func BenchmarkIssue1160DeepseekIngressView(b *testing.B) {
	for _, mib := range []int{1, 10, 30, 70} {
		for _, shape := range []string{"long_text", "many_messages", "escaped_text", "file_tail", "legacy_file"} {
			size := mib << 20
			var body []byte
			switch shape {
			case "many_messages":
				item := `{"role":"user","content":"synthetic file_id text"}`
				body = []byte(`{"model":"fixture","input":[` + strings.Repeat(item+",", max(1, size/(len(item)+1))) + item + `]}`)
			case "escaped_text":
				body = []byte(`{"model":"fixture","input":"` + strings.Repeat(`x\n`, size/3) + `"}`)
			case "file_tail":
				body = []byte(`{"model":"fixture","input":[{"role":"user","content":"` + strings.Repeat("x", size) + `"},{"type":"input_file","file_id":"owned"}]}`)
			case "legacy_file":
				body = []byte(`{"model":"fixture","messages":[{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("x", size) + `"},{"type":"file","file_id":"owned"}]}]}`)
			default:
				body = []byte(`{"model":"fixture","input":"` + strings.Repeat("x", size) + `"}`)
			}
			store := &testDeepseekFileCache{files: map[int64]map[string]DeepseekFile{
				1: {"owned": {ID: "owned", AccountID: 42, Origin: DefaultDeepseekBaseURL}},
			}}
			svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: store}
			for _, impl := range []struct {
				name    string
				prepare func(context.Context, string, string, int64, []byte) (context.Context, []byte, error)
			}{
				{"baseline", svc.issue1160PrepareDeepseekFileIngressBaseline},
				{"current", svc.PrepareDeepseekFileIngress},
			} {
				b.Run(fmt.Sprintf("%s/%dMiB/%s", shape, mib, impl.name), func(b *testing.B) {
					b.ReportAllocs()
					b.SetBytes(int64(len(body)))
					ctx := b.Context()
					for b.Loop() {
						next, _, err := impl.prepare(ctx, PlatformDeepseek, APIProtocolResponses, 1, body)
						if err != nil {
							b.Fatal(err)
							return
						}
						ref, _ := next.Value(deepseekReferencesKey{}).(deepseekReferences)
						issue1160IngressBenchmarkRefs = len(ref.ids)
					}
				})
			}
		}
	}
}
