package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

const (
	settingRequestRewrites = "request_rewrite_rules"
	settingCustomAPIs      = "custom_upstream_apis"

	// Other nodes pick up a change within this time.
	customUpstreamMaxAge = 10 * time.Second
	maxCustomUpstream    = 1 << 20
)

// CustomUpstreamService holds what administrators configure themselves about
// upstreams: rules that rewrite requests, and interfaces that the gateway does
// not know.
type CustomUpstreamService struct {
	settings SettingRepository
	tasks    CustomAPITaskRepository
	groups   GroupRepository
	subs     UserSubscriptionRepository
	accounts AccountRepository

	mu       sync.Mutex // Loads and saves.
	loading  atomic.Bool
	snapshot atomic.Pointer[customUpstreamSnapshot]
	pauses   sync.Map // customAPIPause to the time.Time when it ends.
}

type customUpstreamSnapshot struct {
	loadedAt time.Time
	raw      map[string]string
	rewrites *compiledRewrites
	apis     map[string]*CustomAPIRoute
}

func NewCustomUpstreamService(
	settings SettingRepository, tasks CustomAPITaskRepository, groups GroupRepository,
	subs UserSubscriptionRepository, accounts AccountRepository,
) *CustomUpstreamService {
	return &CustomUpstreamService{settings: settings, tasks: tasks, groups: groups, subs: subs, accounts: accounts}
}

// CustomUpstreamConfig is one of the two lists with its revision. A save that
// starts from an older revision is refused, so nobody overwrites the work of
// another administrator.
type CustomUpstreamConfig[T any] struct {
	Revision string `json:"revision"`
	Items    []T    `json:"items"`
}

var errCustomUpstreamChanged = infraerrors.Conflict("CUSTOM_UPSTREAM_CHANGED", "Someone else changed these settings. Reload the page and try again.")

func customUpstreamRevision(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

// current never blocks a request on the database once it has loaded.
func (s *CustomUpstreamService) current(ctx context.Context) *customUpstreamSnapshot {
	if s == nil || s.settings == nil {
		return &customUpstreamSnapshot{}
	}
	snapshot := s.snapshot.Load()
	if snapshot == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if snapshot = s.snapshot.Load(); snapshot != nil {
			return snapshot
		}
		snapshot, err := s.load(ctx)
		if err != nil {
			logger.LegacyPrintf("service.custom_upstream", "[CustomUpstream] could not load the settings: %v", err)
			return &customUpstreamSnapshot{}
		}
		return snapshot
	}
	if time.Since(snapshot.loadedAt) > customUpstreamMaxAge && s.loading.CompareAndSwap(false, true) {
		go func() {
			defer s.loading.Store(false)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s.mu.Lock()
			defer s.mu.Unlock()
			if _, err := s.load(ctx); err != nil {
				logger.LegacyPrintf("service.custom_upstream", "[CustomUpstream] could not refresh the settings: %v", err)
			}
		}()
	}
	return snapshot
}

// load runs under mu.
func (s *CustomUpstreamService) load(ctx context.Context) (*customUpstreamSnapshot, error) {
	raw, err := s.settings.GetMultiple(context.WithoutCancel(ctx), []string{settingRequestRewrites, settingCustomAPIs})
	if err != nil {
		return nil, err
	}
	previous := s.snapshot.Load()
	if previous != nil && previous.raw[settingRequestRewrites] == raw[settingRequestRewrites] && previous.raw[settingCustomAPIs] == raw[settingCustomAPIs] {
		next := *previous
		next.loadedAt = time.Now()
		s.snapshot.Store(&next)
		return &next, nil
	}
	next := &customUpstreamSnapshot{loadedAt: time.Now(), raw: raw}
	// What was saved passed validation. A newer version may have written
	// something that this one cannot read, so keep the rest working.
	rules, err := decodeCustomUpstream[RequestRewriteRule](raw[settingRequestRewrites])
	if err == nil {
		next.rewrites, err = compileRequestRewrites(rules)
	}
	if err != nil {
		logger.LegacyPrintf("service.custom_upstream", "[CustomUpstream] request rewriting is off, its settings are invalid: %v", err)
	}
	apis, err := decodeCustomUpstream[CustomAPI](raw[settingCustomAPIs])
	if err == nil {
		next.apis, err = compileCustomAPIs(apis)
	}
	if err != nil {
		logger.LegacyPrintf("service.custom_upstream", "[CustomUpstream] custom interfaces are off, their settings are invalid: %v", err)
	}
	s.snapshot.Store(next)
	return next, nil
}

func decodeCustomUpstream[T any](raw string) ([]T, error) {
	items := []T{}
	if strings.TrimSpace(raw) == "" {
		return items, nil
	}
	err := json.Unmarshal([]byte(raw), &items)
	return items, err
}

func readCustomUpstream[T any](ctx context.Context, s *CustomUpstreamService, key string) (*CustomUpstreamConfig[T], error) {
	raw, err := s.settings.GetValue(ctx, key)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, err
	}
	items, err := decodeCustomUpstream[T](raw)
	if err != nil {
		return nil, err
	}
	return &CustomUpstreamConfig[T]{Revision: customUpstreamRevision(raw), Items: items}, nil
}

func saveCustomUpstream[T any](ctx context.Context, s *CustomUpstreamService, key string, in CustomUpstreamConfig[T]) (*CustomUpstreamConfig[T], error) {
	raw, err := json.Marshal(in.Items)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxCustomUpstream {
		return nil, invalidCatalog("These settings are too large.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.settings.GetValue(ctx, key)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, err
	}
	if customUpstreamRevision(current) != in.Revision {
		return nil, errCustomUpstreamChanged
	}
	if err := s.settings.Set(ctx, key, string(raw)); err != nil {
		return nil, err
	}
	if _, err := s.load(ctx); err != nil {
		return nil, err
	}
	return &CustomUpstreamConfig[T]{Revision: customUpstreamRevision(string(raw)), Items: in.Items}, nil
}

func (s *CustomUpstreamService) RequestRewrites(ctx context.Context) (*CustomUpstreamConfig[RequestRewriteRule], error) {
	return readCustomUpstream[RequestRewriteRule](ctx, s, settingRequestRewrites)
}

func (s *CustomUpstreamService) SaveRequestRewrites(ctx context.Context, in CustomUpstreamConfig[RequestRewriteRule]) (*CustomUpstreamConfig[RequestRewriteRule], error) {
	if _, err := compileRequestRewrites(in.Items); err != nil {
		return nil, err
	}
	return saveCustomUpstream(ctx, s, settingRequestRewrites, in)
}

func (s *CustomUpstreamService) CustomAPIs(ctx context.Context) (*CustomUpstreamConfig[CustomAPI], error) {
	return readCustomUpstream[CustomAPI](ctx, s, settingCustomAPIs)
}

func (s *CustomUpstreamService) SaveCustomAPIs(ctx context.Context, in CustomUpstreamConfig[CustomAPI]) (*CustomUpstreamConfig[CustomAPI], error) {
	apis, err := compileCustomAPIs(in.Items)
	if err != nil {
		return nil, err
	}
	// Without its description nobody can ask about a task or charge it.
	left, err := s.tasks.Unfinished(ctx, slices.Collect(maps.Keys(apis)))
	if err != nil {
		return nil, err
	}
	if left != "" {
		return nil, infraerrors.Conflict("CUSTOM_API_IN_USE", "This custom interface still has unfinished tasks. Switch it off now and delete it when they are done.").WithMetadata(map[string]string{"id": left})
	}
	return saveCustomUpstream(ctx, s, settingCustomAPIs, in)
}

// CustomAPI returns an interface that is switched on.
func (s *CustomUpstreamService) CustomAPI(ctx context.Context, id string) *CustomAPIRoute {
	api := s.TaskCustomAPI(ctx, id)
	if api == nil || api.Disabled {
		return nil
	}
	return api
}

// TaskCustomAPI also returns one that was switched off after it had accepted
// tasks. They still have to be charged.
func (s *CustomUpstreamService) TaskCustomAPI(ctx context.Context, id string) *CustomAPIRoute {
	return s.current(ctx).apis[id]
}

// CustomAPINames lists the interfaces for the account forms.
func (s *CustomUpstreamService) CustomAPINames(ctx context.Context) map[string]string {
	out := map[string]string{}
	for id, api := range s.current(ctx).apis {
		out[id] = api.Name
	}
	return out
}

// WithRequestRewrites is a request capture. It keeps the fields that the
// rewriting rules read.
func (s *CustomUpstreamService) WithRequestRewrites(ctx context.Context, header http.Header, body []byte) context.Context {
	if s == nil || s.settings == nil {
		return ctx
	}
	if slices.ContainsFunc(header.Values("Upgrade"), func(value string) bool { return strings.EqualFold(value, "websocket") }) {
		return context.WithValue(ctx, rewriteConnectionCtxKey{}, &rewriteConnection{
			rules: func(ctx context.Context) *compiledRewrites { return s.current(ctx).rewrites }, header: header.Clone(),
		})
	}
	return withRequestRewrite(ctx, s.current(ctx).rewrites, header, body)
}
