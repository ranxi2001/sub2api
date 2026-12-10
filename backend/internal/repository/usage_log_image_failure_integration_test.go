//go:build integration

package repository

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

func (s *UsageLogRepoSuite) TestImageFailureReasonsRequireMatchingTerminalEvidence() {
	user := mustCreateUser(s.T(), s.client, &service.User{Email: "image-failure@example.test"})
	key := mustCreateApiKey(s.T(), s.client, &service.APIKey{UserID: user.ID, Key: "sk-image-failure-test", Name: "mock"})
	account := mustCreateAccount(s.T(), s.client, &service.Account{Name: "mock image source"})
	at := time.Now().UTC().Truncate(time.Second)
	endpoint, mode := "/v1/images/generations", "image"
	for _, tc := range []struct {
		name, reason string
	}{
		{"safety", "safety_rejected"}, {"generic", "request_failed"}, {"parameter", "request_failed"},
		{"code_moderation_blocked", "safety_rejected"}, {"code_content_filter", "safety_rejected"},
		{"code_content_policy_violation", "safety_rejected"}, {"code_unknown", "request_failed"},
		{"code_moderation_blocked_suffix", "request_failed"},
		{"type_moderation_blocked", "safety_rejected"}, {"type_content_filter", "safety_rejected"},
		{"type_content_policy_violation", "safety_rejected"}, {"type_image_generation_user_error", "request_failed"},
		{"code_parameter", "safety_rejected"},
		{"missing_error", ""}, {"other_user", ""}, {"other_key", ""},
		{"other_account", ""}, {"other_group", ""}, {"old_error", ""},
		{"recovered", ""}, {"free_image", ""}, {"count_tokens", ""},
	} {
		s.Run(tc.name, func() {
			clientID := uuid.NewString()
			usage := &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID,
				RequestID: "client:" + clientID, Model: "gpt-image-2", CreatedAt: at,
				InboundEndpoint: &endpoint, BillingMode: &mode}
			if tc.name == "free_image" {
				size := "2K"
				usage.ImageCount = 1
				usage.ImageSize = &size
			}
			_, err := s.repo.Create(s.ctx, usage)
			s.Require().NoError(err)
			uid, kid, aid := user.ID, key.ID, account.ID
			var gid *int64
			when := at.Add(10 * time.Millisecond)
			message := "Generation failed"
			if tc.name == "safety" {
				message = "Rejected by the safety system"
			}
			if tc.name == "parameter" {
				message = "Unknown parameter: content_filter"
			}
			errorType, code := "api_error", ""
			if value, ok := strings.CutPrefix(tc.name, "code_"); ok {
				errorType, code = "image_generation_user_error", value
				message = "Rejected"
			}
			if value, ok := strings.CutPrefix(tc.name, "type_"); ok {
				errorType, message = value, "Rejected"
			}
			if tc.name == "code_parameter" {
				code, message = "content_filter", "Invalid value: prompt"
			}
			switch tc.name {
			case "other_user":
				uid++
			case "other_key":
				kid++
			case "other_account":
				aid++
			case "other_group":
				id := int64(999)
				gid = &id
			case "old_error":
				when = at.Add(-time.Hour)
			}
			switch tc.name {
			case "other_user", "other_key", "other_account", "other_group", "old_error", "recovered", "free_image", "count_tokens":
				code = "moderation_blocked"
			}
			insert := func(status int, when time.Time) {
				// Use the production writer's shape: code is in report_metadata,
				// type is in error_type, and provider_error_code is absent.
				wireStatus := 200
				metadata := opsReportMetadataJSON(&service.OpsInsertErrorLogInput{
					ClientStatusCode: &wireStatus, StreamError: true, ErrorCode: code,
				})
				_, err := s.tx.ExecContext(s.ctx, `INSERT INTO ops_error_logs
  (user_id,api_key_id,account_id,group_id,request_id,client_request_id,error_phase,error_type,severity,status_code,error_message,created_at,is_count_tokens,report_metadata)
  VALUES($1,$2,$3,$4,$5,$6,'upstream',$11,'error',$7,$8,$9,$10,$12::jsonb)`,
					uid, kid, aid, gid, uuid.NewString(), clientID, status, message, when, tc.name == "count_tokens", errorType, metadata)
				s.Require().NoError(err)
			}
			if tc.name != "missing_error" {
				status := 502
				if code != "" || errorType != "api_error" {
					status = 400
				}
				insert(status, when)
			}
			if tc.name == "recovered" {
				insert(200, when.Add(time.Millisecond))
			}
			logs, _, err := s.repo.ListWithFilters(s.ctx, pagination.PaginationParams{Page: 1, PageSize: 10},
				usagestats.UsageLogFilters{UserID: user.ID, RequestID: usage.RequestID})
			s.Require().NoError(err)
			s.Require().Len(logs, 1)
			s.Require().Equal(tc.reason, logs[0].ImageFailureReason, fmt.Sprintf("evidence case %s", tc.name))
			s.Require().Zero(logs[0].ActualCost, "reading a failure must not change billing")
			s.Require().Zero(logs[0].TotalCost)
			for _, mapped := range []any{dto.UsageLogFromService(&logs[0]), dto.UsageLogFromServiceAdmin(&logs[0])} {
				data, err := json.Marshal(mapped)
				s.Require().NoError(err)
				var payload map[string]any
				s.Require().NoError(json.Unmarshal(data, &payload))
				if tc.reason == "" {
					s.Require().NotContains(payload, "image_failure_reason")
				} else {
					s.Require().Equal(tc.reason, payload["image_failure_reason"])
				}
				s.Require().NotContains(payload, "error_message")
				s.Require().NotContains(payload, "report_metadata")
			}
		})
	}
}
