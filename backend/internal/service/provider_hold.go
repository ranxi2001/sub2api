package service

import (
	"context"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const ProviderHoldExtraKey = "provider_hold"

var ErrProviderHoldEmptiesGroups = infraerrors.Conflict("PROVIDER_HOLD_EMPTIES_GROUPS", "Pausing this upstream leaves some groups without an available account")

type ProviderHold struct {
	ProviderID int64     `json:"provider_id"`
	Reason     string    `json:"reason"`
	HeldAt     time.Time `json:"held_at"`
}

type ProviderHoldGroup struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type ProviderHoldRepository interface {
	SetProviderHold(ctx context.Context, providerID int64, held, confirm bool) ([]ProviderHoldGroup, error)
}

func HasProviderHold(extra map[string]any) bool {
	return extra[ProviderHoldExtraKey] != nil
}

// CanScheduleInProviderGroup evaluates group and account availability without
// restricting the check to a particular request model.
func (a *Account) CanScheduleInProviderGroup(group *Group) bool {
	if group == nil || !group.IsActive() || (group.RequireOAuthOnly && !a.IsOAuth()) {
		return false
	}
	if a.IsGateway() || a.Platform == PlatformGateway {
		if ValidateGatewayAccountGroup(a, group) != nil ||
			ValidateGatewayAccountIdentity(a.Platform, a.Type, a.Credentials) != nil ||
			a.ParentAccountID != nil || a.AuthConnectionID != "" {
			return false
		}
		view := *a
		view.Platform = group.Platform
		view.Type = AccountTypeAPIKey
		// OpenAI checks the projected account's privacy setting during selection.
		if group.RequirePrivacySet && view.Platform == PlatformOpenAI && !view.IsPrivacySet() {
			return false
		}
		return view.IsSchedulable()
	}
	if group.RequirePrivacySet && !a.IsPrivacySet() {
		return false
	}
	if group.Platform == PlatformComposite || a.Platform == group.Platform {
		return a.IsSchedulable()
	}
	return (group.Platform == PlatformAnthropic || group.Platform == PlatformGemini) &&
		a.Platform == PlatformAntigravity && a.IsMixedSchedulingEnabled() && a.IsSchedulable()
}
