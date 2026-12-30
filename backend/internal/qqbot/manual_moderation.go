package qqbot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const manualModerationReasonPrefix = "manual:"

type ManualModerationRequest struct {
	ActorID     int64  `json:"-"`
	AppID       string `json:"app_id"`
	GroupID     string `json:"group_id"`
	Action      string `json:"action"`
	MessageID   string `json:"message_id"`
	MemberID    string `json:"member_id"`
	MuteSeconds int    `json:"mute_seconds"`
	Reason      string `json:"reason"`
}

type ManualModerationResult struct {
	IncidentID      string  `json:"incident_id"`
	OperationIDs    []int64 `json:"operation_ids"`
	RecallStatus    string  `json:"recall_status,omitempty"`
	MuteStatus      string  `json:"mute_status,omitempty"`
	AlreadyActioned bool    `json:"already_actioned,omitempty"`
}

var ErrManualModerationInvalid = errors.New("手动处置参数不正确")
var ErrManualModerationScope = errors.New("目标不属于指定机器人和 moderation 群的已归档范围")
var ErrManualModerationAlreadyActioned = errors.New("消息已处置")

// ManualModeration validates archive ownership, records the audit trail, and
// performs platform requests synchronously without entering the moderation queue.
func (s *Service) ManualModeration(ctx context.Context, req ManualModerationRequest) (ManualModerationResult, error) {
	var out ManualModerationResult
	req.Reason = strings.TrimSpace(req.Reason)
	wantRecall := req.Action == "recall" || req.Action == "recall_and_mute"
	wantMute := req.Action == "mute" || req.Action == "recall_and_mute"
	unmute := req.Action == "unmute"
	if req.AppID == "" || req.GroupID == "" || req.Reason == "" || (!wantRecall && !wantMute && !unmute) ||
		(wantRecall && req.MessageID == "") || ((wantMute || unmute) && strings.TrimSpace(req.MemberID) == "") ||
		(wantMute && (req.MuteSeconds < 60 || req.MuteSeconds > 86400)) || (unmute && (req.ActorID <= 0 || req.MuteSeconds != 0)) {
		return out, ErrManualModerationInvalid
	}
	cfg, err := s.Config(ctx)
	if err != nil {
		return out, err
	}
	if cfg.AppID != req.AppID || !cfg.moderates(req.GroupID) {
		return out, ErrManualModerationScope
	}
	var recalled sql.NullTime
	if wantRecall {
		err = s.db.QueryRowContext(ctx, `SELECT recalled_at FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid=$2 AND message_id=$3`, req.AppID, req.GroupID, req.MessageID).Scan(&recalled)
		if errors.Is(err, sql.ErrNoRows) {
			return out, ErrManualModerationScope
		}
		if err != nil {
			return out, err
		}
	}
	if wantMute || unmute {
		var exists bool
		err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid=$2 AND member_openid=$3)`, req.AppID, req.GroupID, req.MemberID).Scan(&exists)
		if err != nil {
			return out, err
		}
		if !exists {
			return out, ErrManualModerationScope
		}
	}
	member := req.MemberID
	if wantRecall {
		err = s.db.QueryRowContext(ctx, `SELECT member_openid FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid=$2 AND message_id=$3`, req.AppID, req.GroupID, req.MessageID).Scan(&member)
		if err != nil {
			return out, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if wantRecall {
		if err = tx.QueryRowContext(ctx, `SELECT recalled_at FROM qq_bot_group_message_archive WHERE app_id=$1 AND group_openid=$2 AND message_id=$3 FOR UPDATE`, req.AppID, req.GroupID, req.MessageID).Scan(&recalled); err != nil {
			return out, err
		}
		if recalled.Valid {
			out.AlreadyActioned = true
			out.RecallStatus = "already_actioned"
			return out, nil
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM qq_bot_moderation_operations o JOIN qq_bot_moderation_incidents i ON i.id=o.incident_id WHERE i.app_id=$1 AND i.sandbox=$2 AND i.group_id=$3 AND o.message_id=$4 AND o.kind='recall' AND o.status='succeeded')`, req.AppID, cfg.Sandbox, req.GroupID, req.MessageID).Scan(&exists); err != nil {
			return out, err
		}
		if exists {
			out.AlreadyActioned = true
			out.RecallStatus = "already_actioned"
			return out, nil
		}
	}
	token, err := s.token(ctx, cfg)
	if err != nil {
		return out, err
	}
	incidentID := randomID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO qq_bot_moderation_incidents(id,app_id,sandbox,group_id,member_id,policy_hash,reason,mute_seconds,actor_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9::bigint,0))`, incidentID, cfg.AppID, cfg.Sandbox, req.GroupID, member, "manual", manualModerationReasonPrefix+req.Reason, req.MuteSeconds, req.ActorID); err != nil {
		return out, err
	}
	out.IncidentID = incidentID
	base := "/v2/groups/" + url.PathEscape(req.GroupID)
	perform := func(kind, message string, call func() error) error {
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO qq_bot_moderation_operations(incident_id,kind,message_id,expires_at,status) VALUES($1,$2,$3,NOW(),'started') RETURNING id`, incidentID, kind, message).Scan(&id); err != nil {
			return err
		}
		out.OperationIDs = append(out.OperationIDs, id)
		callErr := call()
		status, detail := "succeeded", ""
		if callErr != nil {
			status, detail = "failed", callErr.Error()
		}
		if _, err := tx.ExecContext(ctx, `UPDATE qq_bot_moderation_operations SET status=$2,error=$3,finished_at=NOW() WHERE id=$1`, id, status, detail); err != nil {
			return err
		}
		if kind == "recall" {
			out.RecallStatus = status
		} else {
			out.MuteStatus = status
		}
		return callErr
	}
	var platformErr error
	if wantRecall {
		platformErr = perform("recall", req.MessageID, func() error {
			_, e := s.qqRequestMethodWithToken(ctx, cfg, token, http.MethodDelete, base+"/messages/"+url.PathEscape(req.MessageID), nil)
			return e
		})
		if platformErr == nil {
			_, err = tx.ExecContext(ctx, `UPDATE qq_bot_group_message_archive SET recalled_at=NOW() WHERE app_id=$1 AND group_openid=$2 AND message_id=$3 AND recalled_at IS NULL`, req.AppID, req.GroupID, req.MessageID)
		}
	}
	if err == nil && (wantMute || unmute) {
		kind, op := "mute", "add"
		until := time.Now().Add(time.Duration(req.MuteSeconds) * time.Second).Format(time.RFC3339)
		if unmute {
			kind, op, until = "unmute", "del", ""
		}
		muteErr := perform(kind, "", func() error {
			_, e := s.qqRequestMethodWithToken(ctx, cfg, token, http.MethodPost, base+"/restrict_chat_setting", map[string]any{"members": []any{map[string]string{"op": op, "member_openid": req.MemberID, "mute_expire_at": until}}})
			return e
		})
		if muteErr != nil {
			platformErr = errors.Join(platformErr, muteErr)
		} else if unmute {
			// A successful release must also stop local cooldown recalls.
			// Preserve last_muted_at for the existing repeat-offense policy.
			_, err = tx.ExecContext(ctx, `UPDATE qq_bot_moderation_members SET cooldown_until='epoch',active_incident_id='',updated_at=NOW()
 WHERE app_id=$1 AND sandbox=$2 AND group_id=$3 AND member_id=$4 AND updated_at<=NOW()`, cfg.AppID, cfg.Sandbox, req.GroupID, member)
		}
	}
	if err == nil {
		err = platformErr
	}
	if err != nil {
		if commitErr := tx.Commit(); commitErr != nil {
			return out, fmt.Errorf("%v; 记录处置失败: %w", err, commitErr)
		}
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
