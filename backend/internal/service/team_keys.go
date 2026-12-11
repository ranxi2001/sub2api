package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"strings"
)

const teamCredentialPrefix = "tk_"
const teamStoredPrefix = "tkh_"

type teamKeyContext struct{}

func teamIDFromKeyContext(ctx context.Context) *int64 {
	id, ok := ctx.Value(teamKeyContext{}).(int64)
	if !ok {
		return nil
	}
	return &id
}
func teamStoredKey(raw string) string {
	sum := sha256.Sum256([]byte("sub2api:team:v1:" + raw))
	return teamStoredPrefix + hex.EncodeToString(sum[:])
}
func (s *APIKeyService) teamKeyAccess(ctx context.Context, teamID, userID int64, manage bool) (*Team, *TeamMember, error) {
	if s.cfg != nil && s.cfg.RunMode == config.RunModeSimple {
		return nil, nil, ErrTeamsDisabled
	}
	if s.teams == nil {
		return nil, nil, ErrServiceUnavailable
	}
	if err := s.teams.ensureEnabled(ctx); err != nil {
		return nil, nil, err
	}
	t, err := s.teams.teamRepo.GetTeamByID(ctx, teamID)
	if err != nil {
		return nil, nil, err
	}
	m, err := s.teams.teamRepo.GetMember(ctx, teamID, userID)
	if err != nil {
		return nil, nil, err
	}
	if !t.IsActive() || m.Status != TeamMemberStatusActive {
		return nil, nil, ErrTeamNotMember
	}
	if manage && m.Role == TeamRoleMember && !t.AllowMemberKeyCreation {
		return nil, nil, ErrTeamForbidden
	}
	return t, m, nil
}
func (t *Team) IsActive() bool { return t != nil && t.Status == TeamStatusActive && t.DeletedAt == nil }
func (s *APIKeyService) CreateTeamKey(ctx context.Context, teamID, userID int64, req CreateAPIKeyRequest) (*APIKey, error) {
	if _, _, err := s.teamKeyAccess(ctx, teamID, userID, true); err != nil {
		return nil, err
	}
	if req.CustomKey != nil {
		return nil, ErrTeamInvalidInput
	}
	ids, err := normalizeAPIKeyGroupIDs(req.GroupID, req.GroupIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, ErrTeamInvalidInput
	}
	for _, id := range ids {
		g, e := s.groupRepo.GetByID(ctx, id)
		if e != nil {
			return nil, e
		}
		if g.IsSubscriptionType() {
			return nil, ErrTeamSubscriptionNotSupported
		}
	}
	return s.Create(context.WithValue(ctx, teamKeyContext{}, teamID), userID, req)
}
func (s *APIKeyService) ListTeamKeys(ctx context.Context, teamID, userID int64) ([]APIKey, error) {
	_, m, err := s.teamKeyAccess(ctx, teamID, userID, false)
	if err != nil {
		return nil, err
	}
	r, ok := s.teams.teamRepo.(TeamRuntimeRepository)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	var only *int64
	if m.Role == TeamRoleMember {
		only = &userID
	}
	return r.ListAPIKeys(ctx, teamID, only)
}
func (s *APIKeyService) DeleteTeamKey(ctx context.Context, teamID, userID, keyID int64) error {
	_, m, err := s.teamKeyAccess(ctx, teamID, userID, true)
	if err != nil {
		return err
	}
	k, err := s.apiKeyRepo.GetByID(ctx, keyID)
	if err != nil {
		return err
	}
	if k.TeamID == nil || *k.TeamID != teamID || (m.Role == TeamRoleMember && k.UserID != userID) {
		return ErrTeamForbidden
	}
	return s.Delete(context.WithValue(ctx, teamKeyContext{}, teamID), keyID, k.UserID)
}
func (s *APIKeyService) UpdateTeamKey(ctx context.Context, teamID, userID, keyID int64, req UpdateAPIKeyRequest) (*APIKey, error) {
	_, m, err := s.teamKeyAccess(ctx, teamID, userID, true)
	if err != nil {
		return nil, err
	}
	k, err := s.apiKeyRepo.GetByID(ctx, keyID)
	if err != nil {
		return nil, err
	}
	if k.TeamID == nil || *k.TeamID != teamID || (m.Role == TeamRoleMember && k.UserID != userID) {
		return nil, ErrTeamForbidden
	}
	// Funding scope and group bindings are fixed. Create a new key to change route.
	if req.GroupID != nil || req.GroupIDs != nil {
		requested := []int64{}
		if req.GroupIDs != nil {
			requested = *req.GroupIDs
		}
		ids, err := normalizeAPIKeyGroupIDs(req.GroupID, requested)
		if err != nil {
			return nil, err
		}
		for _, gid := range ids {
			g, err := s.groupRepo.GetByID(ctx, gid)
			if err != nil {
				return nil, err
			}
			if g.IsSubscriptionType() {
				return nil, ErrTeamSubscriptionNotSupported
			}
		}
	}
	return s.Update(context.WithValue(ctx, teamKeyContext{}, teamID), keyID, k.UserID, req)
}
func (s *APIKeyService) lookupTeamCredential(ctx context.Context, raw string) (*APIKey, error) {
	if len(raw) != 67 || !strings.HasPrefix(raw, teamCredentialPrefix) {
		return nil, ErrAPIKeyNotFound
	}
	if _, err := hex.DecodeString(raw[3:]); err != nil {
		return nil, ErrAPIKeyNotFound
	}
	// Never populate shared personal auth caches. A new primary-backed read also
	// covers member suspension and account/site shutdown on every WS turn.
	k, err := s.apiKeyRepo.GetByKey(ctx, teamStoredKey(raw))
	if err != nil {
		return nil, err
	}
	if k.TeamID == nil || k.User == nil {
		return nil, ErrAPIKeyNotFound
	}
	t, m, err := s.teamKeyAccess(ctx, *k.TeamID, k.UserID, false)
	if err != nil {
		return nil, ErrAPIKeyNotFound
	}
	if !int64PointerEqual(t.SubsiteID, k.User.SubsiteID) {
		return nil, ErrAPIKeyNotFound
	}
	if err := CheckSubsiteUser(ctx, k.User); err != nil {
		return nil, err
	}
	if k, err = s.validateSiteKey(ctx, k); err != nil {
		return nil, err
	}
	k.Key = raw
	k.Team = t
	k.TeamMember = m
	u := *k.User
	u.Team = t
	u.Balance = t.Balance
	k.User = &u
	if k.Group != nil && k.Group.IsSubscriptionType() {
		return nil, ErrTeamSubscriptionNotSupported
	}
	s.compileAPIKeyIPRules(k)
	return s.applyGroupPolicy(ctx, k)
}
func int64PointerEqual(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

var ErrTeamSubscriptionNotSupported = teamInvalidInput("team keys require pay-as-you-go groups")

type teamHooks struct {
	repo TeamRepository
	keys *APIKeyService
}

func (h *teamHooks) OnTeamDissolvedTx(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE api_keys SET status='disabled',updated_at=now() WHERE team_id=$1", id)
	return err
}
func (h *teamHooks) OnMemberDeactivatedTx(ctx context.Context, tx *sql.Tx, id, user int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE api_keys SET status='disabled',updated_at=now() WHERE team_id=$1 AND user_id=$2", id, user)
	return err
}
func (h *teamHooks) AfterTeamDissolved(context.Context, int64)            {}
func (h *teamHooks) AfterMemberDeactivated(context.Context, int64, int64) {}
func (h *teamHooks) OnTeamBalanceOrStatusChanged(context.Context, int64)  {}

func (s *APIKeyService) validateSiteKey(ctx context.Context, k *APIKey) (*APIKey, error) {
	if k == nil || s.subsites == nil {
		return k, nil
	}
	u := k.User
	if u == nil {
		return nil, ErrUserNotFound
	}
	if err := CheckSubsiteUser(ctx, u); err != nil {
		return nil, err
	}
	if u.SubsiteID == nil {
		return k, nil
	}
	site, err := s.subsites.repo.Get(ctx, *u.SubsiteID)
	if err != nil {
		return nil, err
	}
	enabled, err := s.subsites.Enabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled || !site.IsActive() {
		return nil, ErrSubsiteForbidden
	}
	copy := *k
	copy.User = u
	for _, id := range k.ConfiguredGroupIDs() {
		if _, err = s.CaptureAgentBillingTerms(ctx, u.ID, id); err != nil {
			return nil, err
		}
	}
	return &copy, nil
}

func (s *APIKeyService) RotateTeamKey(ctx context.Context, teamID, userID, keyID int64) (*APIKey, error) {
	_, m, err := s.teamKeyAccess(ctx, teamID, userID, true)
	if err != nil {
		return nil, err
	}
	k, err := s.apiKeyRepo.GetByID(ctx, keyID)
	if err != nil {
		return nil, err
	}
	if k.TeamID == nil || *k.TeamID != teamID || (m.Role == TeamRoleMember && k.UserID != userID) {
		return nil, ErrTeamForbidden
	}
	r, ok := s.apiKeyRepo.(interface {
		RotateTeamCredential(context.Context, int64, int64, int64, string) error
	})
	if !ok {
		return nil, ErrServiceUnavailable
	}
	token, err := generateTeamRandomHex(32)
	if err != nil {
		return nil, err
	}
	raw := teamCredentialPrefix + token
	if err = r.RotateTeamCredential(ctx, teamID, userID, keyID, teamStoredKey(raw)); err != nil {
		return nil, err
	}
	k.Key = raw
	return k, nil
}
