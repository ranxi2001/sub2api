package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// A routing preference, never an entitlement or a provider continuation. Keep
// group+account together so one successful attempt publishes one atomic choice.
// This namespace is separate from optional quality routing and legacy sticky
// hashes, which can be shared across keys and bind eagerly during selection.
const groupFailoverAffinityTTL = time.Hour

type routeGroupBindingCAS interface {
	ReadRouteGroupBinding(context.Context, string) (string, error)
	CompareAndSwapRouteGroupBinding(context.Context, string, string, string, time.Duration) (bool, error)
}

type groupFailoverAffinityValue struct {
	GroupID   int64  `json:"group"`
	AccountID int64  `json:"account"`
	Revision  string `json:"revision"`
}

type groupFailoverAffinity struct {
	cas           routeGroupBindingCAS
	key, observed string
	value         groupFailoverAffinityValue
	selectedGroup int64
	readOK        bool
}

func groupFailoverAffinityFromContext(ctx context.Context) *groupFailoverAffinity {
	r, _ := ctx.Value(groupRouteRequestKey{}).(*GroupRouteRequest)
	if r == nil {
		return nil
	}
	return r.failoverAffinity
}

func (s *APIKeyService) prepareGroupFailoverAffinity(ctx context.Context, key *APIKey, model, kind string) *groupFailoverAffinity {
	r, _ := ctx.Value(groupRouteRequestKey{}).(*GroupRouteRequest)
	if r == nil || r.PreserveOwner || r.session == "" || (r.FailoverSessionKind != openAIClientSessionKindSession && r.FailoverSessionKind != openAIClientSessionKindThread) || kind != "token" || model == "" || key == nil || key.ID <= 0 || !APIKeyGroupFailoverFromContext(ctx).Active() {
		return nil
	}
	provider, ok := s.groupRouter.(routeGroupBindingProvider)
	if !ok {
		return nil
	}
	cas, ok := provider.RouteGroupBindings().(routeGroupBindingCAS)
	if !ok {
		return nil
	} // no racy read-then-write fallback
	seed, _ := json.Marshal([]string{strconv.FormatInt(key.UserID, 10), strconv.FormatInt(key.ID, 10), model, r.scope, r.FailoverSessionKind, r.session})
	digest := sha256.Sum256(seed)
	a := &groupFailoverAffinity{cas: cas, key: "failover:v1:" + hex.EncodeToString(digest[:])}
	// Keep the original CAS observation across all attempts of one logical
	// request. A late fallback must not overwrite a concurrent newer winner.
	state := APIKeyGroupFailoverFromContext(ctx)
	state.mu.Lock()
	if previous := state.affinity; previous != nil && previous.key == a.key {
		copy := *previous
		copy.selectedGroup = 0
		state.mu.Unlock()
		r.failoverAffinity = &copy
		return &copy
	}
	state.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	value, err := cas.ReadRouteGroupBinding(readCtx, a.key)
	if err == nil {
		a.observed, a.readOK = value, true
		if len(value) <= 256 && value != "" {
			if json.Unmarshal([]byte(value), &a.value) != nil || a.value.GroupID <= 0 || a.value.AccountID <= 0 || a.value.Revision == "" {
				a.value = groupFailoverAffinityValue{}
			}
		}
	}
	state.mu.Lock()
	observation := *a
	state.affinity = &observation
	state.mu.Unlock()
	r.failoverAffinity = a
	return a
}

func (a *groupFailoverAffinity) prefer(ctx context.Context, router APIKeyGroupRouter, candidates []apiKeyGroupCandidate, model string) *APIKey {
	if a == nil || !a.readOK || a.value.GroupID <= 0 {
		return nil
	}
	for _, candidate := range candidates {
		if candidate.key.Group.ID != a.value.GroupID || candidate.key.Group.Platform != PlatformOpenAI {
			continue
		}
		probeCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		availability, err := router.ProbeAPIKeyGroup(probeCtx, candidate.key.Group, model, "token")
		cancel()
		// Busy is not unavailable: let the existing bounded slot wait decide.
		// Do not evict an active session because another group recovered or has
		// a lower rate / better score. Entitlements were checked by the caller.
		if err == nil && availability.Available {
			return candidate.key
		}
		return nil
	}
	return nil
}

func (a *groupFailoverAffinity) selectGroup(key *APIKey) {
	if a == nil || key == nil || key.Group == nil || key.GroupID == nil || key.Group.Platform != PlatformOpenAI {
		return
	}
	a.selectedGroup = *key.GroupID
}

func groupFailoverAffinitySessionHash(ctx context.Context) string {
	a := groupFailoverAffinityFromContext(ctx)
	if a == nil || a.selectedGroup <= 0 {
		return ""
	}
	return a.key
}

func groupFailoverAccountAffinity(ctx context.Context, groupID *int64, hash string) *groupFailoverAffinity {
	a := groupFailoverAffinityFromContext(ctx)
	if a == nil || a.selectedGroup <= 0 || groupID == nil || a.selectedGroup != *groupID || hash != a.key {
		return nil
	}
	return a
}

const groupFailoverJSONCompletedAccount = "group_failover_json_completed_account"
const groupFailoverStreamCompletedAccount = "group_failover_stream_completed_account"

func resetGroupFailoverCompletion(c *gin.Context) {
	if c == nil || c.Request == nil || groupFailoverAffinityFromContext(c.Request.Context()) == nil {
		return
	}
	c.Set(groupFailoverJSONCompletedAccount, int64(0))
	c.Set(groupFailoverStreamCompletedAccount, int64(0))
}

// [DONE] is not proof of Responses completion and must not turn an incomplete
// response into a success. Preserve the last structured terminal result.
func observeGroupFailoverStreamTerminal(c *gin.Context, account *Account, body []byte) {
	if c == nil || c.Request == nil || account == nil || groupFailoverAffinityFromContext(c.Request.Context()) == nil || !gjson.ValidBytes(body) {
		return
	}
	event := gjson.GetBytes(body, "type").String()
	if event == "response.completed" && gjson.GetBytes(body, "response.status").String() == "completed" && gjson.GetBytes(body, "response.error").Value() == nil && gjson.GetBytes(body, "error").Value() == nil {
		c.Set(groupFailoverStreamCompletedAccount, account.ID)
	} else {
		c.Set(groupFailoverStreamCompletedAccount, int64(0))
	}
}

// A 2xx JSON body may still be failed/incomplete. Record only a validated
// completed response, never a bare HTTP status or a partial usage result.
func markGroupFailoverJSONCompleted(c *gin.Context, account *Account, body []byte) {
	if c == nil || c.Request == nil || account == nil || groupFailoverAffinityFromContext(c.Request.Context()) == nil {
		return
	}
	if c.Writer.Status() >= 200 && c.Writer.Status() < 300 && gjson.ValidBytes(body) && gjson.GetBytes(body, "status").String() == "completed" && gjson.GetBytes(body, "error").Value() == nil {
		c.Set(groupFailoverJSONCompletedAccount, account.ID)
	}
}
func GroupFailoverResponseCompleted(c *gin.Context, accountID int64, stream bool) bool {
	if c == nil || accountID <= 0 {
		return false
	}
	if stream {
		return c.GetInt64(groupFailoverStreamCompletedAccount) == accountID && OpsStreamCompletedForAccount(c, accountID)
	}
	return c.GetInt64(groupFailoverJSONCompletedAccount) == accountID
}

// ConfirmGroupFailoverServed is called only for a completed successful Forward,
// not on selection, headers, partial usage or errors. OutputStarted only closes
// replay eligibility; it must not prevent successful streaming affinity writes.
func ConfirmGroupFailoverServed(ctx context.Context, key *APIKey, account *Account) {
	a := groupFailoverAffinityFromContext(ctx)
	if a == nil || !a.readOK || ctx.Err() != nil || key == nil || key.GroupID == nil || *key.GroupID != a.selectedGroup || account == nil || account.ID <= 0 || account.Platform != PlatformOpenAI {
		return
	}
	state := APIKeyGroupFailoverFromContext(ctx)
	if state == nil {
		return
	}
	state.mu.Lock()
	closed := state.closed
	state.mu.Unlock()
	if closed || !account.matchesSchedulingGroup(key.GroupID) {
		return
	}
	encoded, _ := json.Marshal(groupFailoverAffinityValue{GroupID: *key.GroupID, AccountID: account.ID, Revision: uuid.NewString()})
	writeCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, _ = a.cas.CompareAndSwapRouteGroupBinding(writeCtx, a.key, a.observed, string(encoded), groupFailoverAffinityTTL)
}
