package middleware

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDeriveAuditAction(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   string
	}{
		{"PUT", "/api/v1/admin/accounts/:id", "admin.accounts.update"},
		{"POST", "/api/v1/admin/accounts", "admin.accounts.create"},
		{"DELETE", "/api/v1/admin/backups/:id", "admin.backups.delete"},
		{"GET", "/api/v1/admin/users/:id/api-keys", "admin.users.api_keys.read"},
		{"POST", "/api/v1/admin/redeem-codes/batch", "admin.redeem_codes.batch.create"},
	}
	for _, tc := range cases {
		if got := deriveAuditAction(tc.method, tc.path); got != tc.want {
			t.Fatalf("deriveAuditAction(%q, %q) = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}

type auditCaptureRepository struct {
	mu   sync.Mutex
	logs []*service.AuditLog
}

func TestTeamDepositReviewAuditOmitsCredentials(t *testing.T) {
	repository := &auditCaptureRepository{}
	audit := service.NewAuditLogService(repository, nil)
	audit.Start()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 17})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	}, gin.HandlerFunc(NewAuditLogMiddleware(audit)))
	const route = "/api/v1/admin/users/:id/team-deposit-review"
	router.GET(route, func(c *gin.Context) { c.Status(http.StatusOK) })
	router.POST(route, func(c *gin.Context) {
		SetAuditAction(c, "admin.users.team_deposit_review.approve")
		c.Status(http.StatusOK)
	})
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "/api/v1/admin/users/77/team-deposit-review",
			strings.NewReader(`{"reason":"case","verification":{"password":"secret-pw","code":"123456"}}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
	}
	audit.Stop()
	require.Len(t, repository.logs, 2)
	actions := []string{}
	for _, entry := range repository.logs {
		actions = append(actions, entry.Action)
		require.NotContains(t, entry.RequestBody, "secret-pw")
		require.NotContains(t, entry.RequestBody, "123456")
		require.NotContains(t, entry.RequestBody, "case")
	}
	require.ElementsMatch(t, []string{"admin.users.team_deposit_review.read", "admin.users.team_deposit_review.approve"}, actions)
}

func TestUserQuickEnableUsesUserManagementAudit(t *testing.T) {
	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 17})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	})
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
	router.PUT("/api/v1/admin/users/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/users/306", strings.NewReader(`{"status":"active","reason":"reviewed disable source"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	auditService.Stop()
	require.Equal(t, http.StatusOK, w.Code)
	require.Len(t, repository.logs, 1)
	entry := repository.logs[0]
	require.Equal(t, "admin.users.update", entry.Action)
	require.Equal(t, int64(17), *entry.ActorUserID)
	require.Equal(t, "admin", entry.ActorRole)
	require.Equal(t, map[string]string{"id": "306"}, entry.Extra["params"])
	require.JSONEq(t, `{"status":"active","reason":"reviewed disable source"}`, entry.RequestBody)
}

func (r *auditCaptureRepository) BatchInsert(_ context.Context, logs []*service.AuditLog) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, logs...)
	return int64(len(logs)), nil
}
func (r *auditCaptureRepository) Insert(_ context.Context, log *service.AuditLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, log)
	return nil
}
func (r *auditCaptureRepository) List(context.Context, *service.AuditLogFilter) (*service.AuditLogList, error) {
	return &service.AuditLogList{}, nil
}
func (r *auditCaptureRepository) GetByID(context.Context, int64) (*service.AuditLog, error) {
	return nil, service.ErrAuditLogNotFound
}
func (r *auditCaptureRepository) Count(context.Context) (int64, error) { return 0, nil }
func (r *auditCaptureRepository) TruncateAll(context.Context) error    { return nil }
func (r *auditCaptureRepository) DeleteBefore(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

func TestPromptAuditAdminOperationsUseOmittedBodiesAndAllowlistedDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 77})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	})
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
	router.PUT("/api/v1/admin/prompt-audit/config", func(c *gin.Context) {
		SetAuditExtra(c, map[string]any{
			"result": "failed", "error_code": "prompt_audit_config_conflict", "config_version": int64(9),
			"token": "audit-canary-secret", "raw_prompt": "audit-canary-prompt", "nested": map[string]any{"unsafe": true},
		})
		c.JSON(http.StatusConflict, gin.H{"ok": false})
	})
	router.POST("/api/v1/admin/prompt-audit/endpoints/probe", func(c *gin.Context) {
		SetAuditExtra(c, map[string]any{
			"result": "success", "guard_endpoint_id": "guard-1", "http_status": 200,
			"latency_ms": 12, "token_applied": true,
		})
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodPut, "/api/v1/admin/prompt-audit/config", bytes.NewBufferString(`{"expected_config_version":8,"token":"audit-canary-secret"}`)),
		httptest.NewRequest(http.MethodPost, "/api/v1/admin/prompt-audit/endpoints/probe", bytes.NewBufferString(`{"endpoint":{"token":"audit-canary-secret"}}`)),
	} {
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
	}
	auditService.Stop()

	repository.mu.Lock()
	logs := append([]*service.AuditLog(nil), repository.logs...)
	repository.mu.Unlock()
	require.Len(t, logs, 2)

	byAction := make(map[string]*service.AuditLog, len(logs))
	for _, entry := range logs {
		byAction[entry.Action] = entry
		require.Equal(t, "<credential-bearing body omitted>", entry.RequestBody)
		require.NotContains(t, entry.RequestBody, "audit-canary")
		require.NotContains(t, entry.Extra, "token")
		require.NotContains(t, entry.Extra, "raw_prompt")
		require.NotContains(t, entry.Extra, "nested")
	}

	config := byAction["admin.prompt_audit.config.update"]
	require.NotNil(t, config)
	require.Equal(t, http.StatusConflict, config.StatusCode)
	require.Equal(t, "failed", config.Extra["result"])
	require.Equal(t, "prompt_audit_config_conflict", config.Extra["error_code"])
	require.EqualValues(t, 9, config.Extra["config_version"])

	probe := byAction["admin.prompt_audit.endpoint.probe"]
	require.NotNil(t, probe)
	require.Equal(t, http.StatusOK, probe.StatusCode)
	require.Equal(t, "success", probe.Extra["result"])
	require.Equal(t, "guard-1", probe.Extra["guard_endpoint_id"])
	require.Equal(t, true, probe.Extra["token_applied"])
}

func TestPromptAuditMutationAuditRoutesHaveStableActionsAndOmitBodies(t *testing.T) {
	expected := map[string]string{
		"PUT /api/v1/admin/prompt-audit/config":                   "admin.prompt_audit.config.update",
		"POST /api/v1/admin/prompt-audit/endpoints/probe":         "admin.prompt_audit.endpoint.probe",
		"DELETE /api/v1/admin/prompt-audit/events/:id":            "admin.prompt_audit.event.delete",
		"POST /api/v1/admin/prompt-audit/events/batch-delete":     "admin.prompt_audit.events.batch_delete",
		"POST /api/v1/admin/prompt-audit/events/delete-preview":   "admin.prompt_audit.events.delete_preview",
		"POST /api/v1/admin/prompt-audit/events/delete-by-filter": "admin.prompt_audit.events.filter_delete",
	}
	for route, action := range expected {
		require.Equal(t, action, auditActionOverrides[route])
		_, omitted := auditBodyOmittedRoutes[route]
		require.Truef(t, omitted, "%s must not persist its credential or confirmation-bearing body", route)
	}
}

func TestPasskeyLoginAuditUsesCanonicalLoginActionAndOmitsCredentialBody(t *testing.T) {
	route := "POST /api/v1/auth/passkey/login/finish"
	require.Equal(t, service.AuditActionLogin, auditActionOverrides[route])
	require.Contains(t, auditBodyOmittedRoutes, route)
}

// Ollama 会话保存的请求体整体就是浏览器 Cookie 明文，键级脱敏清单曾漏掉裸键
// "session"，必须走整体不入库路径，防止会话凭证长期留存在 audit_logs。
func TestOllamaCloudUsageSessionRouteOmitsAuditBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.Contains(t, auditBodyOmittedRoutes, "PUT /api/v1/admin/accounts/:id/ollama-cloud-usage/session")

	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 77})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	})
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
	router.PUT("/api/v1/admin/accounts/:id/ollama-cloud-usage/session", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	request := httptest.NewRequest(http.MethodPut, "/api/v1/admin/accounts/7/ollama-cloud-usage/session",
		bytes.NewBufferString(`{"session":"wos-session=audit-canary-cookie; __Secure-authjs.session-token.0=audit-canary-shard"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code)
	auditService.Stop()

	repository.mu.Lock()
	logs := append([]*service.AuditLog(nil), repository.logs...)
	repository.mu.Unlock()
	require.Len(t, logs, 1)
	require.Equal(t, "<credential-bearing body omitted>", logs[0].RequestBody)
	require.NotContains(t, logs[0].RequestBody, "audit-canary")
}

func TestAccountOpsRobotConfigOmitsAuditBody(t *testing.T) {
	for _, path := range []string{"/api/v1/admin/account-ops/config", "/api/v1/admin/account-ops/webhooks/:id"} {
		t.Run(path, func(t *testing.T) {
			gin.SetMode(gin.TestMode)

			repository := &auditCaptureRepository{}
			auditService := service.NewAuditLogService(repository, nil)
			auditService.Start()

			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(string(ContextKeyUser), AuthSubject{UserID: 77})
				c.Set(string(ContextKeyUserRole), "admin")
				c.Next()
			})
			router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
			router.PUT(path, func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"ok": true})
			})

			requestPath := strings.ReplaceAll(path, ":id", "fixture")
			request := httptest.NewRequest(http.MethodPut, requestPath,
				bytes.NewBufferString(`{"webhooks":[{"url":"https://open.feishu.cn/open-apis/bot/v2/hook/audit-canary","secret":"secret-canary"}]}`))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			require.Equal(t, http.StatusOK, recorder.Code)
			auditService.Stop()

			repository.mu.Lock()
			logs := append([]*service.AuditLog(nil), repository.logs...)
			repository.mu.Unlock()
			require.Len(t, logs, 1)
			require.Equal(t, "<credential-bearing body omitted>", logs[0].RequestBody)
			require.NotContains(t, logs[0].RequestBody, "audit-canary")
		})
	}
}

func TestOpenAISessionExportOmitsAuditBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.Contains(t, auditBodyOmittedRoutes, "POST /api/v1/admin/accounts/:id/export-session")

	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 77})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	})
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
	router.POST("/api/v1/admin/accounts/:id/export-session", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	request := httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/7/export-session",
		bytes.NewBufferString(`{"cookie":"__Secure-next-auth.session-token=audit-canary-cookie","remember_cookie":true}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code)
	auditService.Stop()

	repository.mu.Lock()
	logs := append([]*service.AuditLog(nil), repository.logs...)
	repository.mu.Unlock()
	require.Len(t, logs, 1)
	require.Equal(t, "<credential-bearing body omitted>", logs[0].RequestBody)
	require.NotContains(t, logs[0].RequestBody, "audit-canary")
}

func TestAnonymousGuardAdminAuditOmitsBodies(t *testing.T) {
	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 77})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	})
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
	router.POST("/api/v1/admin/settings/ip-risk/anonymous-unban", func(c *gin.Context) {
		SetAuditAction(c, "admin.ip_risk.anonymous.unban")
		SetAuditExtra(c, map[string]any{"filter_hash": "test-digest", "token": "canary-secret"})
		c.Status(200)
	})
	router.GET("/api/v1/admin/settings/ip-risk/anonymous-bans", func(c *gin.Context) { c.Status(200) })
	router.PUT("/api/v1/admin/settings/ip-risk", func(c *gin.Context) {
		SetAuditAction(c, "admin.ip_risk.config.update")
		SetAuditExtra(c, map[string]any{"anonymous_api_enabled": true})
		c.Status(200)
	})
	for _, tc := range []struct{ method, path string }{{"POST", "/api/v1/admin/settings/ip-risk/anonymous-unban"}, {"GET", "/api/v1/admin/settings/ip-risk/anonymous-bans"}, {"PUT", "/api/v1/admin/settings/ip-risk"}} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"arbitrary":"canary-secret", "network":"8.8.8.8"}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
	}
	auditService.Stop()
	repository.mu.Lock()
	defer repository.mu.Unlock()
	require.Len(t, repository.logs, 3)
	actions := map[string]bool{}
	for _, entry := range repository.logs {
		actions[entry.Action] = true
		require.NotContains(t, entry.RequestBody, "canary-secret")
		require.NotContains(t, entry.RequestBody, "8.8.8.8")
		require.NotContains(t, fmt.Sprint(entry.Extra), "canary-secret")
	}
	require.True(t, actions["admin.ip_risk.anonymous.unban"])
	require.True(t, actions["admin.ip_risk.anonymous.bans.read"])
}

func TestIPAuditRecoveryOperatorAuditsWithoutRequestBody(t *testing.T) {
	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 17})
		c.Set(string(ContextKeyUserRole), "admin")
		c.Next()
	})
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
	router.POST("/api/v1/admin/settings/ip-audit/release", func(c *gin.Context) {
		SetAuditAction(c, "admin.ip_audit.release")
		SetAuditExtra(c, map[string]any{"source": "anonymous_api", "reason_code": "operator_review", "result": "released", "readback": "released", "filter_hash": "digest", "remaining_count": 1})
		c.Status(200)
	})
	router.GET("/api/v1/admin/settings/ip-audit", func(c *gin.Context) { c.Status(200) })
	for _, method := range []string{"POST", "GET"} {
		path := "/api/v1/admin/settings/ip-audit"
		if method == "POST" {
			path += "/release"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{"network":"8.8.8.8","key":"private-canary"}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
	}
	auditService.Stop()
	repository.mu.Lock()
	defer repository.mu.Unlock()
	require.Len(t, repository.logs, 2)
	for _, row := range repository.logs {
		require.EqualValues(t, 17, *row.ActorUserID)
		require.NotContains(t, row.RequestBody, "private-canary")
		require.NotContains(t, row.RequestBody, "8.8.8.8")
	}
	require.Equal(t, "admin.ip_audit.release", repository.logs[0].Action)
	require.Equal(t, "anonymous_api", repository.logs[0].Extra["source"])
	require.Equal(t, "operator_review", repository.logs[0].Extra["reason_code"])
	require.Equal(t, "released", repository.logs[0].Extra["result"])
}

// MCP OAuth 是机器凭证：只读工具同样可以批量读取邮箱等数据，必须全部入审计并带上 grant。
func TestAuditRecordsEveryMCPOAuthReadWithGrant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repository := &auditCaptureRepository{}
	auditService := service.NewAuditLogService(repository, nil)
	auditService.Start()

	for _, authMethod := range []string{service.AuditAuthMethodMCPOAuth, ""} {
		router := gin.New()
		router.Use(func(c *gin.Context) {
			c.Set(string(ContextKeyUser), AuthSubject{UserID: 77})
			c.Set(string(ContextKeyUserRole), service.RoleAdmin)
			if authMethod != "" {
				c.Set("auth_method", authMethod)
				SetAuditExtra(c, map[string]any{"mcp_grant_id": "grant-1", "mcp_tool": "admin_list_users"})
			}
			c.Next()
		})
		router.Use(gin.HandlerFunc(NewAuditLogMiddleware(auditService)))
		router.GET("/api/v1/admin/users", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"items": []any{}}) })
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/admin/users?search=a", nil))
		require.Equal(t, http.StatusOK, recorder.Code)
	}
	auditService.Stop()

	repository.mu.Lock()
	logs := append([]*service.AuditLog(nil), repository.logs...)
	repository.mu.Unlock()
	require.Len(t, logs, 1, "browser reads stay outside the audit log")
	require.Equal(t, service.AuditAuthMethodMCPOAuth, logs[0].AuthMethod)
	require.Equal(t, "admin.users.read", logs[0].Action)
	require.Equal(t, "grant-1", logs[0].Extra["mcp_grant_id"])
	require.Equal(t, "admin_list_users", logs[0].Extra["mcp_tool"])
}

func TestEmailCodeAuditOmitsTargetsAndUsesTrustedIP(t *testing.T) {
	repo := &auditCaptureRepository{}
	audit := service.NewAuditLogService(repo, nil)
	audit.Start()
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(audit)))
	for route := range emailCodeAuditRoutes {
		path := strings.TrimPrefix(route, "POST ")
		router.POST(path, func(c *gin.Context) {
			c.Set(ContextKeyAuthEmail, "actor@example.org")
			SetAuditExtra(c, map[string]any{"source": "recovery", "result": "blocked", "reason_code": "site_burst", "degraded": true})
			c.Status(http.StatusOK)
		})
		request := httptest.NewRequest(http.MethodPost, path+"?email=hidden@example.org", strings.NewReader(`{"email":"target@example.org","code":"123456"}`))
		request.RemoteAddr = "192.0.2.1:1234"
		request.Header.Set("X-Forwarded-For", "203.0.113.1")
		request.Header.Set("Authorization", "Bearer mock-credential")
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), request)
	}
	audit.Stop()
	require.Len(t, repo.logs, 6)
	for _, entry := range repo.logs {
		require.Equal(t, "192.0.2.1", entry.ClientIP)
		require.Empty(t, entry.ActorEmail)
		require.Empty(t, entry.CredentialMasked)
		require.Equal(t, "<credential-bearing body omitted>", entry.RequestBody)
		require.NotContains(t, entry.Extra, "query")
		require.Equal(t, "site_burst", entry.Extra["reason_code"])
		require.Equal(t, true, entry.Extra["degraded"])
	}
}
