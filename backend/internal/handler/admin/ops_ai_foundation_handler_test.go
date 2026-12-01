//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const aiOpsFoundationPath = "/api/v1/admin/ops/ai/foundation"

type aiOpsFoundationRepoStub struct {
	service.AccountRepository
	calls int
	scope service.AIOpsScope
}

func (r *aiOpsFoundationRepoStub) AIOpsFoundation(_ context.Context, scope service.AIOpsScope) (service.AIOpsFoundation, error) {
	r.calls++
	r.scope = scope
	return service.AIOpsFoundation{
		SchemaVersion: 1,
		EvidenceID:    "synthetic-foundation",
		Scope:         scope,
		Sources:       map[string]string{},
	}, nil
}

type aiOpsFoundationCompanionSpy struct{ calls int }

func (s *aiOpsFoundationCompanionSpy) RoundTrip(*http.Request) (*http.Response, error) {
	s.calls++
	return nil, errors.New("unexpected companion request")
}

func newAIOpsFoundationRouter(repo *aiOpsFoundationRepoStub, role string, transform func(context.Context) context.Context) (*gin.Engine, *aiOpsFoundationCompanionSpy) {
	spy := &aiOpsFoundationCompanionSpy{}
	svc := service.NewOpsService(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil)
	h := &OpsHandler{opsService: svc, aiOps: &aiOpsProxy{
		baseURL: "http://companion.invalid", token: "synthetic-only", client: &http.Client{Transport: spy},
	}}
	router := aiOpsTestRouter(h, role, transform)
	router.GET(aiOpsFoundationPath, h.GetAIOpsFoundation)
	return router, spy
}

func TestAIOpsFoundationValidScopeReachesService(t *testing.T) {
	end := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	start := end.Add(-10 * time.Minute)
	for _, tc := range []struct {
		name  string
		start string
		end   string
	}{
		{name: "default window"},
		{name: "end only", end: end.Format(time.RFC3339Nano)},
		{name: "start only", start: start.Format(time.RFC3339Nano)},
		{name: "frontend scope", start: start.Format(time.RFC3339Nano), end: end.Format(time.RFC3339Nano)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &aiOpsFoundationRepoStub{}
			router, companion := newAIOpsFoundationRouter(repo, "admin", nil)
			query := url.Values{"group_id": {"7"}, "model": {"openai/gpt-test:latest"}}
			if tc.start != "" {
				query.Set("start_time", tc.start)
			}
			if tc.end != "" {
				query.Set("end_time", tc.end)
			}
			before := time.Now().UTC()
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, aiOpsFoundationPath+"?"+query.Encode(), nil))
			after := time.Now().UTC()
			if w.Code != http.StatusOK || repo.calls != 1 || companion.calls != 0 {
				t.Fatalf("status=%d repository calls=%d companion calls=%d: %s", w.Code, repo.calls, companion.calls, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("evidence response may be cached")
			}
			if repo.scope.GroupID != 7 || repo.scope.Model != query.Get("model") {
				t.Fatalf("scope changed before repository: %+v", repo.scope)
			}
			if tc.end != "" {
				if !repo.scope.End.Equal(end) {
					t.Fatalf("explicit end changed: %s", repo.scope.End)
				}
			} else if repo.scope.End.Before(before) || repo.scope.End.After(after) {
				t.Fatalf("default end outside request window: %s", repo.scope.End)
			}
			if tc.start != "" {
				if !repo.scope.Start.Equal(start) {
					t.Fatalf("explicit start changed: %s", repo.scope.Start)
				}
			} else if !repo.scope.Start.Equal(repo.scope.End.Add(-15 * time.Minute)) {
				t.Fatal("default window is not fifteen minutes")
			}
			var result struct {
				Data service.AIOpsFoundation `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			// The real service adds SLA source availability after reading evidence.
			if result.Data.EvidenceID != "synthetic-foundation" || result.Data.Sources["sla"] != "unavailable" ||
				result.Data.Scope.GroupID != repo.scope.GroupID || result.Data.Scope.Model != repo.scope.Model ||
				!result.Data.Scope.Start.Equal(repo.scope.Start) || !result.Data.Scope.End.Equal(repo.scope.End) {
				t.Fatalf("service evidence did not reach the response: %+v", result.Data)
			}
		})
	}
}

func TestAIOpsFoundationRejectsInvalidScopeBeforeService(t *testing.T) {
	end := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	valid := "group_id=7&model=gpt-test"
	window := func(start, end time.Time) string {
		return valid + "&" + url.Values{"start_time": {start.Format(time.RFC3339)}, "end_time": {end.Format(time.RFC3339)}}.Encode()
	}
	for _, tc := range []struct{ name, query string }{
		{"missing scope", ""},
		{"missing group", "model=gpt-test"},
		{"missing model", "group_id=7"},
		{"empty group", "group_id=&model=gpt-test"},
		{"empty model", "group_id=7&model="},
		{"zero group", "group_id=0&model=gpt-test"},
		{"negative group", "group_id=-7&model=gpt-test"},
		{"non numeric group", "group_id=abc&model=gpt-test"},
		{"overflow group", "group_id=9223372036854775808&model=gpt-test"},
		{"invalid model", "group_id=7&model=bad+model"},
		{"oversized model", "group_id=7&model=" + strings.Repeat("a", 129)},
		{"empty start", valid + "&start_time="},
		{"empty end", valid + "&end_time="},
		{"invalid start", valid + "&start_time=invalid"},
		{"invalid end", valid + "&end_time=invalid"},
		{"zero start", valid + "&start_time=0001-01-01T00:00:00Z"},
		{"equal bounds", window(end, end)},
		{"reversed window", window(end, end.Add(-time.Minute))},
		{"oversized window", window(end.Add(-time.Hour-time.Second), end)},
		{"future window", window(end, end.Add(time.Hour))},
		{"duplicate group", valid + "&group_id=7"},
		{"encoded duplicate group", valid + "&%67roup_id=8"},
		{"duplicate model", valid + "&model=gpt-other"},
		{"duplicate start", valid + "&start_time=" + end.Format(time.RFC3339) + "&start_time=" + end.Format(time.RFC3339)},
		{"duplicate end", valid + "&end_time=" + end.Format(time.RFC3339) + "&end_time=" + end.Format(time.RFC3339)},
		{"unknown url", valid + "&url=http%3A%2F%2Fexample.invalid"},
		{"unknown instructions", valid + "&instructions=synthetic"},
		{"unknown scope", valid + "&scope=all"},
		{"unknown pagination", valid + "&page=1"},
		{"unknown empty value", valid + "&unknown="},
		{"malformed escape", valid + "&model=%zz"},
		{"malformed separator", valid + ";unknown=value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &aiOpsFoundationRepoStub{}
			router, companion := newAIOpsFoundationRouter(repo, "admin", nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, aiOpsFoundationPath+"?"+tc.query, nil))
			if w.Code != http.StatusBadRequest || repo.calls != 0 || companion.calls != 0 {
				t.Fatalf("status=%d repository calls=%d companion calls=%d", w.Code, repo.calls, companion.calls)
			}
		})
	}
}

func TestAIOpsFoundationRequiresFullAdmin(t *testing.T) {
	for _, tc := range []struct {
		name      string
		role      string
		transform func(context.Context) context.Context
	}{
		{name: "anonymous"},
		{name: "user", role: "user"},
		{name: "observer role", role: "observer"},
		{name: "observer scope", role: "admin", transform: func(ctx context.Context) context.Context {
			return service.WithObserverScope(ctx, []int64{7})
		}},
		{name: "scoped key", role: "admin", transform: func(ctx context.Context) context.Context {
			return adminaccess.WithPrincipal(ctx, &adminaccess.Principal{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &aiOpsFoundationRepoStub{}
			router, companion := newAIOpsFoundationRouter(repo, tc.role, tc.transform)
			for _, query := range []string{"group_id=7&model=gpt-test", "group_id=7&model=gpt-test&unknown=value"} {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, aiOpsFoundationPath+"?"+query, nil))
				if w.Code != http.StatusForbidden || repo.calls != 0 || companion.calls != 0 {
					t.Fatalf("status=%d repository calls=%d companion calls=%d", w.Code, repo.calls, companion.calls)
				}
			}
		})
	}
}

func TestAIOpsFoundationScopeRemainsRejectedByCompanionRoutes(t *testing.T) {
	repo := &aiOpsFoundationRepoStub{}
	router, companion := newAIOpsFoundationRouter(repo, "admin", nil)
	for _, path := range []string{"/status", "/runs", "/runs/" + aiOpsTestID} {
		for _, query := range []string{"group_id=7&model=gpt-test", "unknown=value"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("%s returned %d", path, w.Code)
			}
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/runs?group_id=7&model=gpt-test", strings.NewReader("{}")))
	if w.Code != http.StatusBadRequest || repo.calls != 0 || companion.calls != 0 {
		t.Fatalf("status=%d repository calls=%d companion calls=%d", w.Code, repo.calls, companion.calls)
	}
}
