package service

import (
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"strconv"
	"time"
)

func ParseAgentLedgerFilter(before, user, group, start, end string) (AgentLedgerFilter, error) {
	f := AgentLedgerFilter{}
	invalid := infraerrors.BadRequest("AGENT_LEDGER_FILTER_INVALID", "invalid ledger cursor, customer, group or RFC3339 period")
	for _, field := range []struct {
		raw    string
		target *int64
	}{{before, &f.BeforeID}, {user, &f.UserID}, {group, &f.GroupID}} {
		raw, target := field.raw, field.target
		if raw == "" {
			continue
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			return f, invalid
		}
		*target = v
	}
	for _, field := range []struct {
		raw    string
		target **time.Time
	}{{start, &f.StartAt}, {end, &f.EndAt}} {
		raw, target := field.raw, field.target
		if raw == "" {
			continue
		}
		v, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, invalid
		}
		*target = &v
	}
	if f.StartAt != nil && f.EndAt != nil && !f.EndAt.After(*f.StartAt) {
		return f, invalid
	}
	return f, nil
}
