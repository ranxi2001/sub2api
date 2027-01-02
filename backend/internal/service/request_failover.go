package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// FirstOutputTimeoutReason marks an attempt that was given up because the
// upstream stayed silent for too long.
const FirstOutputTimeoutReason GatewayFailureReason = "first_output_timeout"

// renewedSessionTTL matches how long a Sub2API upstream remembers a session.
// Every use extends it.
const renewedSessionTTL = time.Hour

// RequestFailover holds what one customer request has learned from its failed
// attempts. It decides two things: which account to try next, and whether the
// upstream should see a new session.
//
// An API key account usually points at a relay that has its own accounts behind
// it. When that relay answers 429 or 502, stalls or cannot be reached, another
// key of the same relay often ends up at the same broken account. So the next
// attempt prefers another relay. If only the same relay is left, it gets a new
// session ID, which makes it pick another account on its side.
//
// A nil *RequestFailover is valid and changes nothing.
type RequestFailover struct {
	settings    RequestFailoverSettings
	maxSwitches int
	nonce       string
	pinger      *failoverPinger

	mu       sync.Mutex
	turn     *failoverTurn
	sites    map[string]*failedSite
	switches int
	timeouts int
	// retry is the last failed account that is worth one more try with a new
	// session when nothing else is left.
	retry *failoverTurn
	// Closed after the extra attempt, or once a POST may have been accepted.
	// The existing scheduler can still select a different eligible account.
	retryClosed bool
}

type failedSite struct {
	// avoid is set once a request has left an account of this site.
	avoid bool
	// failures numbers the new sessions, so every retry gets a different one.
	failures int
}

// failoverTurn is one selected account and what is needed to try it again.
type failoverTurn struct {
	account   *Account
	site      string
	selection AccountSelectionResult
	decision  OpenAIAccountScheduleDecision
	choice    failoverChoice
	// lastChance attempts have nowhere left to go, so they never time out.
	lastChance bool
	// answered is set after the first successful response. Later requests of the
	// same attempt may follow output the customer already has.
	answered bool

	savedOnce sync.Once
	saved     string
}

type requestFailoverContextKey struct{}

// RequestFailoverOptions describes the request to StartRequestFailover.
type RequestFailoverOptions struct {
	MaxSwitches int
	// Ping is sent to the customer while a slow upstream is still silent. Leave
	// it empty for non-streaming requests and formats without a safe ping.
	Ping string
}

func startRequestFailover(c *gin.Context, settings *SettingService, options RequestFailoverOptions) {
	if c == nil || c.Request == nil || RequestFailoverFromContext(c.Request.Context()) != nil {
		return
	}
	current := settings.requestFailoverSettings(c.Request.Context())
	if !current.Enabled {
		return
	}
	state := newRequestFailover(current, options.MaxSwitches)
	// Each group gets a fresh scheduler, not a fresh allowance for silence.
	if group := APIKeyGroupFailoverFromContext(c.Request.Context()); group != nil {
		group.mu.Lock()
		state.timeouts = group.firstOutputTimeouts
		group.mu.Unlock()
	}
	if options.Ping != "" {
		state.pinger = newFailoverPinger(c, options.Ping)
	}
	c.Request = c.Request.WithContext(WithRequestFailover(c.Request.Context(), state))
}

// StartRequestFailover attaches the failover rules to the request. Call it once
// before the account loop starts.
func (s *GatewayService) StartRequestFailover(c *gin.Context, options RequestFailoverOptions) {
	if s != nil {
		startRequestFailover(c, s.settingService, options)
	}
}

// StartRequestFailover attaches the failover rules to the request. Call it once
// before the account loop starts.
func (s *OpenAIGatewayService) StartRequestFailover(c *gin.Context, options RequestFailoverOptions) {
	if s != nil {
		startRequestFailover(c, s.settingService, options)
	}
}

func newRequestFailover(settings RequestFailoverSettings, maxSwitches int) *RequestFailover {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	return &RequestFailover{
		settings:    settings,
		maxSwitches: maxSwitches,
		nonce:       hex.EncodeToString(nonce[:]),
		sites:       make(map[string]*failedSite),
	}
}

func WithRequestFailover(ctx context.Context, state *RequestFailover) context.Context {
	return context.WithValue(ctx, requestFailoverContextKey{}, state)
}

func RequestFailoverFromContext(ctx context.Context) *RequestFailover {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(requestFailoverContextKey{}).(*RequestFailover)
	return state
}

func (s *RequestFailover) firstOutputTimeoutCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timeouts
}

// RecordFailure notes why an attempt failed. Call it for every failure that is
// followed by another attempt. sameAccount means the caller retries the same
// account, which only needs a new session.
func (s *RequestFailover) RecordFailure(accountID int64, failure *UpstreamFailoverError, sameAccount bool) {
	if s == nil || failure == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	turn := s.turn
	if turn == nil || turn.account.ID != accountID {
		return
	}
	if !sameAccount {
		s.switches++
	}
	timedOut := failure.Reason == FirstOutputTimeoutReason
	if timedOut {
		s.timeouts++
	}
	if !timedOut && !failureBelongsToSite(failure) {
		return
	}
	if turn.site != "" {
		site := s.sites[turn.site]
		if site == nil {
			site = &failedSite{}
			s.sites[turn.site] = site
		}
		site.failures++
		site.avoid = site.avoid || !sameAccount
	}
	if !sameAccount && !s.retryClosed && (turn.site != "" || timedOut) {
		s.retry = turn
	}
}

// failureBelongsToSite tells a busy or broken upstream from a problem with one
// key or one request. Only the former says something about its other accounts.
func failureBelongsToSite(failure *UpstreamFailoverError) bool {
	if failure.IsCredentialFailure() || failure.Stage == GatewayFailureStageRequestCompatibility || failure.RelayAccountUnusable() {
		return false
	}
	return failure.StatusCode == http.StatusTooManyRequests || failure.StatusCode >= http.StatusInternalServerError
}

// failoverChoice is how one gateway picks an account.
type failoverChoice struct {
	excluded map[int64]struct{}
	// conversation identifies the customer's conversation. Empty means the new
	// session is not remembered for the next request.
	conversation string
	// pinned requests must stay where their upstream state is, so waiting is
	// better than moving.
	pinned   bool
	sessions renewedSessionStore
	pick     func(ctx context.Context, excluded map[int64]struct{}) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error)
	acquire  func(ctx context.Context, accountID int64, maxConcurrency int) (*AcquireResult, error)
	// alternatives lists the accounts that could serve this request.
	alternatives func(ctx context.Context) []Account
}

// choose picks the account for the next attempt:
//  1. an account at a provider that has not failed in this request;
//  2. any other account;
//  3. once per request, the account that just failed, with a new session.
func (s *RequestFailover) choose(ctx context.Context, choice failoverChoice) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
	if s == nil {
		return choice.pick(ctx, choice.excluded)
	}
	choice.excluded = maps.Clone(choice.excluded)

	selection, decision, err := s.pickAwayFromFailedSites(ctx, choice)
	// A free account now beats a queue at another provider.
	if selection == nil || !selection.Acquired {
		other, otherDecision, otherErr := choice.pick(ctx, choice.excluded)
		if selection == nil || (otherErr == nil && other != nil && other.Acquired) {
			selection, decision, err = other, otherDecision, otherErr
		}
	}
	if err == nil && selection != nil && selection.Account != nil {
		s.begin(&failoverTurn{account: selection.Account, selection: *selection, decision: decision, choice: choice})
		return selection, decision, nil
	}
	// A fresh session on the failed account is the last resort, after other
	// accounts and any available authorized groups, not before them.
	if ctx.Err() == nil && !APIKeyGroupFailoverFromContext(ctx).HasAlternative() && (errors.Is(err, ErrNoAvailableAccounts) || errors.Is(err, ErrNoAvailableCompactAccounts)) {
		if retry := s.retryFailedAccount(ctx, choice); retry != nil {
			return retry, s.currentTurn().decision, nil
		}
	}
	return selection, decision, err
}

// pickAwayFromFailedSites returns nil when no provider has to be avoided, or
// when every candidate belongs to one that already failed.
func (s *RequestFailover) pickAwayFromFailedSites(ctx context.Context, choice failoverChoice) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
	avoid := s.sitesToAvoid()
	if len(avoid) == 0 || choice.pinned {
		return nil, OpenAIAccountScheduleDecision{}, nil
	}
	ctx = context.WithValue(ctx, avoidedSitesContextKey{}, avoid)
	excluded := maps.Clone(choice.excluded)
	if excluded == nil {
		excluded = make(map[int64]struct{})
	}
	// A sticky binding is looked up by account ID and may bypass the filtered
	// candidate list, so check the result as well.
	for range 3 {
		selection, decision, err := choice.pick(ctx, excluded)
		if err != nil || selection == nil || selection.Account == nil {
			return nil, decision, nil
		}
		if _, failed := avoid[relaySite(selection.Account)]; !failed {
			return selection, decision, nil
		}
		if selection.ReleaseFunc != nil {
			selection.ReleaseFunc()
		}
		excluded[selection.Account.ID] = struct{}{}
	}
	return nil, OpenAIAccountScheduleDecision{}, nil
}

// retryFailedAccount reuses the selection that passed every check moments ago.
// Selecting again would not work: the failure may have put the account on a
// short cooldown, which is about its old session.
func (s *RequestFailover) retryFailedAccount(ctx context.Context, choice failoverChoice) *AccountSelectionResult {
	s.mu.Lock()
	failed := s.retry
	if failed == nil || s.retryClosed || choice.pinned {
		s.mu.Unlock()
		return nil
	}
	s.retryClosed = true
	s.mu.Unlock()

	slot, err := choice.acquire(ctx, failed.account.ID, failed.account.Concurrency)
	if err != nil || slot == nil || !slot.Acquired {
		return nil
	}
	selection := failed.selection
	selection.Acquired = true
	selection.ReleaseFunc = slot.ReleaseFunc
	selection.AccountRequestID = slot.RequestID
	selection.WaitPlan = nil
	s.begin(&failoverTurn{account: failed.account, selection: selection, decision: failed.decision, choice: choice, lastChance: true})
	return &selection
}

func (s *RequestFailover) begin(turn *failoverTurn) {
	turn.site = relaySite(turn.account)
	turn.selection.ReleaseFunc = nil
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turn = turn
}

func (s *RequestFailover) currentTurn() *failoverTurn {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turn
}

func (s *RequestFailover) sitesToAvoid() map[string]struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	avoid := make(map[string]struct{})
	for name, site := range s.sites {
		if site.avoid {
			avoid[name] = struct{}{}
		}
	}
	return avoid
}

type avoidedSitesContextKey struct{}

// withoutAvoidedSites hides the accounts of providers that already failed in
// this request. The input may be shared, so it is never changed.
func withoutAvoidedSites(ctx context.Context, accounts []Account) []Account {
	avoid, _ := ctx.Value(avoidedSitesContextKey{}).(map[string]struct{})
	if len(avoid) == 0 {
		return accounts
	}
	kept := make([]Account, 0, len(accounts))
	for i := range accounts {
		if _, failed := avoid[relaySite(&accounts[i])]; !failed {
			kept = append(kept, accounts[i])
		}
	}
	return kept
}

// officialHosts belong to model vendors. Accounts there are separate customers
// of the vendor, so one of them failing says nothing about the others.
var officialHosts = []string{
	"openai.com", "chatgpt.com", "anthropic.com", "googleapis.com", "x.ai",
	"deepseek.com", "moonshot.cn", "moonshot.ai", "bigmodel.cn", "z.ai",
	"minimaxi.com", "minimax.io", "aliyuncs.com", "volces.com", "mistral.ai",
	"amazonaws.com", "azure.com",
}

// relaySite names the relay an account points at. Two accounts with the same
// site share the same upstream service. It is empty for OAuth accounts and for
// the vendors' own endpoints.
func relaySite(account *Account) string {
	if account == nil || (account.Type != AccountTypeAPIKey && account.Type != AccountTypeUpstream) {
		return ""
	}
	base, err := url.Parse(strings.TrimSpace(account.GetCredential("base_url")))
	if err != nil || base.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(base.Hostname(), "."))
	for _, official := range officialHosts {
		if host == official || strings.HasSuffix(host, "."+official) {
			return ""
		}
	}
	if port := base.Port(); port != "" && port != "80" && port != "443" {
		return host + ":" + port
	}
	return host
}

// canMoveOn reports whether giving up on a silent attempt leads anywhere. A
// relay can be asked once more with a new session. Otherwise there must be
// another account, or waiting is the only useful thing to do.
func (s *RequestFailover) canMoveOn(ctx context.Context, turn *failoverTurn) bool {
	s.mu.Lock()
	retryClosed := s.retryClosed
	s.mu.Unlock()
	if turn.site != "" && !retryClosed {
		return true
	}
	if turn.choice.alternatives == nil {
		return false
	}
	for _, account := range turn.choice.alternatives(ctx) {
		if _, excluded := turn.choice.excluded[account.ID]; !excluded && account.ID != turn.account.ID && account.IsSchedulable() {
			return true
		}
	}
	return false
}

// firstOutputLimit returns how long the attempt may stay silent, or zero for no
// limit.
func (s *RequestFailover) firstOutputLimit(ctx context.Context, turn *failoverTurn, request failoverRequest) time.Duration {
	if !request.stream || request.slowStart ||
		turn.choice.pinned || turn.account.Platform == PlatformAntigravity ||
		isControlledExperiment(ctx) || OpenAIAgentRecoveryNoReplay(ctx) || geminiCachedContentBoundFromContext(ctx) {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if turn.lastChance || turn.answered || s.timeouts >= s.settings.MaxTimeoutSwitches || s.switches >= s.maxSwitches {
		return 0
	}
	if request.highEffort {
		return time.Duration(s.settings.HighEffortFirstOutputSeconds) * time.Second
	}
	return time.Duration(s.settings.FirstOutputSeconds) * time.Second
}

// renewedSessionStore remembers that a conversation moved to a new upstream
// session, so its next requests stay on the account that answered.
type renewedSessionStore interface {
	// GetRenewedSession returns an empty string when nothing is stored, and
	// extends the lifetime of a stored value.
	GetRenewedSession(ctx context.Context, accountID int64, conversation string, ttl time.Duration) (string, error)
	SetRenewedSession(ctx context.Context, accountID int64, conversation, session string, ttl time.Duration) error
}

func renewedSessionStoreFrom(cache GatewayCache) renewedSessionStore {
	store, _ := cache.(renewedSessionStore)
	return store
}

func failoverConversation(groupID *int64, sessionHash string) string {
	if sessionHash == "" {
		return ""
	}
	return fmt.Sprintf("%d:%s", derefGroupID(groupID), sessionHash)
}

// upstreamSession returns the seed for this attempt's upstream session. Empty
// means the customer's own session ID is sent unchanged.
func (s *RequestFailover) upstreamSession(ctx context.Context, turn *failoverTurn) (seed string, renewed bool) {
	if turn.site == "" || turn.choice.pinned {
		return "", false
	}
	s.mu.Lock()
	failures := 0
	if site := s.sites[turn.site]; site != nil {
		failures = site.failures
	}
	s.mu.Unlock()
	if failures > 0 {
		return fmt.Sprintf("%s-%d", s.nonce, failures), true
	}
	turn.savedOnce.Do(func() {
		if turn.choice.sessions == nil || turn.choice.conversation == "" {
			return
		}
		// Without the stored value the relay just sees the original session.
		turn.saved, _ = turn.choice.sessions.GetRenewedSession(ctx, turn.account.ID, turn.choice.conversation, renewedSessionTTL)
	})
	return turn.saved, false
}

// A successful response or a reset after connecting can both mean the POST
// was consumed. Discard even an earlier retry candidate. Only remember a
// renewed session if the upstream actually answered.
func (s *RequestFailover) finishSessionRetry(ctx context.Context, turn *failoverTurn, seed string, renewed, answered bool) {
	s.mu.Lock()
	s.retryClosed = true
	s.retry = nil
	first := answered && !turn.answered
	turn.answered = turn.answered || answered
	s.mu.Unlock()
	if first && renewed && turn.choice.sessions != nil && turn.choice.conversation != "" {
		_ = turn.choice.sessions.SetRenewedSession(ctx, turn.account.ID, turn.choice.conversation, seed, renewedSessionTTL)
	}
}
