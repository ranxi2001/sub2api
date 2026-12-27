//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/upstreamstats"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// scopedUsage stands in for usage_logs: it averages what the gateway really
// recorded, for one model or for the whole account.
type scopedUsage struct {
	compositePoolUsageLogRepo
	since time.Time
}

func (r *scopedUsage) ReadPrioritySchedulingSignals(_ context.Context, q service.PrioritySchedulingQuery) (map[int64]service.PrioritySchedulingSignal, error) {
	logs, now := r.snapshot(), time.Now()
	out := map[int64]service.PrioritySchedulingSignal{}
	for _, id := range q.AccountIDs {
		performance := &service.AccountPerformance{WindowStart: r.since, WindowEnd: now}
		total := 0.0
		for _, log := range logs {
			if log.AccountID == id && log.FirstTokenMs != nil && (!q.PerModel || log.RequestedModel == q.Model) {
				total += float64(*log.FirstTokenMs)
				performance.TTFTSamples++
			}
		}
		if performance.TTFTSamples > 0 {
			average := total / float64(performance.TTFTSamples)
			performance.AvgTTFTMs = &average
		}
		if q.PerModel {
			performance.UpstreamError = upstreamstats.Default.SnapshotModel([]int64{id}, q.Model, r.since, now)[id]
		} else {
			performance.UpstreamError = upstreamstats.Default.Snapshot([]int64{id}, r.since, now)[id]
		}
		out[id] = service.PrioritySchedulingSignal{Performance: performance}
	}
	return out, nil
}

// Both accounts serve Astra equally fast, but one user hammers Luna, a much
// quicker model only the dearer account has. That must not make the dearer
// account look better at Astra: the cheaper one has to keep getting it.
func TestPriorityLunaTrafficDoesNotAttractAstra(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const groupID = int64(7701)
	for i, scope := range []string{service.PriorityPerformanceModel, service.PriorityPerformanceAccount} {
		t.Run(scope, func(t *testing.T) {
			var broken atomic.Bool
			relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if broken.Load() {
					w.WriteHeader(http.StatusBadGateway)
					_, _ = io.WriteString(w, `{"error":{"message":"upstream unavailable"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"delta\":\"hi\"}\n\n"+
					"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":9}}}\n\n")
			}))
			defer relay.Close()

			cheap, dear := int64(880001+10*i), int64(880002+10*i)
			account := func(id int64, cost float64, models ...string) service.Account {
				mapping := map[string]any{}
				for _, model := range models {
					mapping[model] = model
				}
				return service.Account{ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive,
					Schedulable: true, Concurrency: 50, GroupIDs: []int64{groupID}, RateMultiplier: &cost,
					AccountGroups: []service.AccountGroup{{AccountID: id, GroupID: groupID}},
					Credentials:   map[string]any{"api_key": "key", "base_url": relay.URL, "model_mapping": mapping},
					Extra:         map[string]any{"openai_responses_supported": true, service.AccountCostMultiplierExtraKey: cost}}
			}
			accounts := []service.Account{account(cheap, .1, "gpt-5.6-astra"), account(dear, .2, "gpt-5.6-astra", "gpt-5.6-luna")}

			priority := service.DefaultPrioritySchedulingConfig()
			priority.Enabled, priority.PerformanceScope = true, scope
			raw, err := json.Marshal(priority)
			require.NoError(t, err)
			cfg := &config.Config{RunMode: config.RunModeSimple}
			cfg.Security.URLAllowlist.AllowPrivateHosts = true
			cfg.Security.URLAllowlist.AllowInsecureHTTP = true
			settings := service.NewSettingService(&penaltyModeSettings{value: string(raw)}, cfg)
			require.NoError(t, settings.SavePrioritySchedulingConfig(t.Context(), priority))
			usage := &scopedUsage{since: time.Now()}
			for range 10 {
				slow := 5000
				usage.logs = append(usage.logs,
					&service.UsageLog{AccountID: cheap, RequestedModel: "gpt-5.6-astra", FirstTokenMs: &slow},
					&service.UsageLog{AccountID: dear, RequestedModel: "gpt-5.6-astra", FirstTokenMs: &slow})
			}
			billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billingCache.Stop)
			concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
			gateway := service.NewOpenAIGatewayService(excelBPSFailoverAccountRepo{openAIImagesFailoverAccountRepo{accounts: accounts}}, nil, usage, nil, nil, nil, nil, nil, cfg, nil,
				concurrency, service.NewBillingService(cfg, nil), nil, nil, repository.NewHTTPUpstream(cfg),
				service.NewDeferredService(nil, nil, 0), nil, nil, nil, nil, nil, settings, nil)
			t.Cleanup(gateway.StopOpenAICodexTicketHarvester)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			h := NewOpenAIGatewayHandler(gateway, concurrency, billingCache, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)

			group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				id := groupID
				c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 1, UserID: 2, GroupID: &id, Group: group, Status: service.StatusActive, AllowLongContext: true,
					User: &service.User{ID: 2, Concurrency: 10, Balance: 100, Status: service.StatusActive}})
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 2, Concurrency: 10})
				c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.Group, group))
			})
			router.POST("/v1/responses", h.Responses)
			post := func(model string, session int) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"`+model+`","stream":true,"input":"hi"}`))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("session_id", fmt.Sprintf("%s-%d", model, session))
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				return rec
			}
			send := func(model string, session int) {
				t.Helper()
				rec := post(model, session)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
			served := func(account int64, model string) (n int) {
				for _, log := range usage.snapshot() {
					if log.AccountID == account && log.RequestedModel == model {
						n++
					}
				}
				return n
			}

			const luna, astra = 30, 200
			for n := range luna {
				send("gpt-5.6-luna", n)
			}
			require.Eventually(t, func() bool { return served(dear, "gpt-5.6-luna") == luna }, 5*time.Second, 5*time.Millisecond)
			now := time.Now()
			require.Equal(t, int64(luna), upstreamstats.Default.SnapshotModel([]int64{dear}, "gpt-5.6-luna", usage.since, now)[dear].Total)
			require.Zero(t, upstreamstats.Default.SnapshotModel([]int64{dear}, "gpt-5.6-astra", usage.since, now)[dear].Total)

			// The first request only starts loading the history.
			send("gpt-5.6-astra", -1)
			require.Eventually(t, func() bool {
				send("gpt-5.6-astra", -2)
				snapshot := gateway.PrioritySchedulingSnapshot()
				return snapshot != nil && snapshot.HistoryReady && len(snapshot.Candidates) == 2
			}, 5*time.Second, 5*time.Millisecond)
			cheapBefore, dearBefore := served(cheap, "gpt-5.6-astra"), served(dear, "gpt-5.6-astra")
			for n := range astra {
				send("gpt-5.6-astra", n)
			}
			byCheap, byDear := 0, 0
			require.Eventually(t, func() bool {
				byCheap, byDear = served(cheap, "gpt-5.6-astra")-cheapBefore, served(dear, "gpt-5.6-astra")-dearBefore
				return byCheap+byDear >= astra
			}, 5*time.Second, 5*time.Millisecond)
			share := float64(byCheap) / float64(byCheap+byDear)
			t.Logf("%s scope: the cheaper account served %.0f%% of Astra", scope, 100*share)
			if scope == service.PriorityPerformanceModel {
				require.Greater(t, share, .75)
			} else {
				require.Less(t, share, .25, "this is what model scope is there to prevent")
			}

			broken.Store(true)
			require.Equal(t, http.StatusBadGateway, post("gpt-5.6-luna", -3).Code)
			now = time.Now()
			require.Positive(t, upstreamstats.Default.SnapshotModel([]int64{dear}, "gpt-5.6-luna", usage.since, now)[dear].Failures)
			require.Zero(t, upstreamstats.Default.SnapshotModel([]int64{dear}, "gpt-5.6-astra", usage.since, now)[dear].Failures)
		})
	}
}
