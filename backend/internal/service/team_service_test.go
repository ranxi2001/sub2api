//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type memTeamRepo struct {
	users       map[int64]*TeamUserRecord
	teams       map[int64]*Team
	members     map[int64]map[int64]*TeamMember // teamID -> userID -> member
	invitations map[int64]*TeamInvitationRecord
	ledger      map[int64][]TeamWalletLedgerEntry
	usageDaily  map[int64][]TeamMemberUsageItem

	nextTeamID   int64
	nextMemberID int64
	nextInviteID int64
	nextLedgerID int64
	maxOwnedCap  int
}

func newMemTeamRepo() *memTeamRepo {
	return &memTeamRepo{
		users:        make(map[int64]*TeamUserRecord),
		teams:        make(map[int64]*Team),
		members:      make(map[int64]map[int64]*TeamMember),
		invitations:  make(map[int64]*TeamInvitationRecord),
		ledger:       make(map[int64][]TeamWalletLedgerEntry),
		usageDaily:   make(map[int64][]TeamMemberUsageItem),
		nextTeamID:   1,
		nextMemberID: 1,
		nextInviteID: 1,
		nextLedgerID: 1,
	}
}

func (r *memTeamRepo) GetUserByID(_ context.Context, userID int64) (*TeamUserRecord, error) {
	u, ok := r.users[userID]
	if !ok {
		return nil, ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}

func (r *memTeamRepo) GetUserByEmail(_ context.Context, email string) (*TeamUserRecord, error) {
	for _, u := range r.users {
		if strings.EqualFold(u.Email, email) {
			cp := *u
			return &cp, nil
		}
	}
	return nil, ErrUserNotFound
}

func sameSubsitePtr(a, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func (r *memTeamRepo) CreateTeamAtomic(_ context.Context, input TeamCreateInput) (*Team, *TeamMember, error) {
	u, ok := r.users[input.OwnerUserID]
	if !ok {
		return nil, nil, ErrUserNotFound
	}
	owned := 0
	for _, tm := range r.teams {
		if tm.DeletedAt == nil && tm.OwnerUserID == input.OwnerUserID {
			owned++
		}
	}
	if input.MaxOwnedTeams > 0 && owned >= input.MaxOwnedTeams {
		return nil, nil, ErrTeamLimitReached
	}
	now := time.Now().UTC()
	id := r.nextTeamID
	r.nextTeamID++
	var dailyLim, monthlyLim *float64
	if input.DailyLimitUSD != nil {
		v, _ := input.DailyLimitUSD.Float64()
		dailyLim = &v
	}
	if input.MonthlyLimitUSD != nil {
		v, _ := input.MonthlyLimitUSD.Float64()
		monthlyLim = &v
	}
	t := &Team{
		ID:                     id,
		Name:                   input.Name,
		Description:            input.Description,
		OwnerUserID:            input.OwnerUserID,
		SubsiteID:              u.SubsiteID,
		Status:                 TeamStatusActive,
		MaxMembers:             input.MaxMembers,
		MaxAPIKeys:             input.MaxAPIKeys,
		AllowMemberKeyCreation: input.AllowMemberKeyCreation,
		DailyLimitUSD:          dailyLim,
		MonthlyLimitUSD:        monthlyLim,
		CreatedAt:              now,
		UpdatedAt:              now,
	}
	r.teams[id] = t
	ql, qu := 0.0, 0.0
	m := &TeamMember{
		ID:         r.nextMemberID,
		TeamID:     id,
		UserID:     input.OwnerUserID,
		Email:      u.Email,
		Username:   u.Username,
		Role:       TeamRoleOwner,
		Status:     TeamMemberStatusActive,
		QuotaLimit: &ql,
		QuotaUsed:  &qu,
		JoinedAt:   now,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	r.nextMemberID++
	r.members[id] = map[int64]*TeamMember{input.OwnerUserID: m}
	tcp := *t
	mcp := *m
	return &tcp, &mcp, nil
}

func (r *memTeamRepo) GetTeamByID(_ context.Context, teamID int64) (*Team, error) {
	t, ok := r.teams[teamID]
	if !ok || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	cp := *t
	return &cp, nil
}

func (r *memTeamRepo) GetMember(_ context.Context, teamID, userID int64) (*TeamMember, error) {
	tmMap, ok := r.members[teamID]
	if !ok {
		return nil, ErrTeamNotMember
	}
	m, ok := tmMap[userID]
	if !ok {
		return nil, ErrTeamNotMember
	}
	cp := *m
	return &cp, nil
}

func (r *memTeamRepo) CountActiveMembers(_ context.Context, teamID int64) (int64, error) {
	var cnt int64
	for _, m := range r.members[teamID] {
		if m.Status == TeamMemberStatusActive {
			cnt++
		}
	}
	return cnt, nil
}

func (r *memTeamRepo) ListTeamsByUser(_ context.Context, userID int64) ([]TeamSummary, error) {
	out := make([]TeamSummary, 0)
	for tid, t := range r.teams {
		if t.DeletedAt != nil {
			continue
		}
		m, ok := r.members[tid][userID]
		if !ok || m.Status != TeamMemberStatusActive {
			continue
		}
		cnt, _ := r.CountActiveMembers(context.Background(), tid)
		var ql, qu float64
		if m.QuotaLimit != nil {
			ql = *m.QuotaLimit
		}
		if m.QuotaUsed != nil {
			qu = *m.QuotaUsed
		}
		sum := TeamSummary{
			ID:                     t.ID,
			Name:                   t.Name,
			Description:            t.Description,
			OwnerUserID:            t.OwnerUserID,
			SubsiteID:              t.SubsiteID,
			Status:                 t.Status,
			MyRole:                 m.Role,
			MyStatus:               m.Status,
			MyQuotaLimit:           ql,
			MyQuotaUsed:            qu,
			MemberCount:            cnt,
			AllowMemberKeyCreation: t.AllowMemberKeyCreation,
			CreatedAt:              t.CreatedAt,
			UpdatedAt:              t.UpdatedAt,
		}
		if m.Role == TeamRoleOwner || m.Role == TeamRoleAdmin {
			b := t.Balance
			sum.Balance = &b
		}
		out = append(out, sum)
	}
	return out, nil
}

func (r *memTeamRepo) UpdateTeamAtomic(_ context.Context, teamID, actorUserID int64, input TeamUpdateInput) (*Team, bool, error) {
	t, ok := r.teams[teamID]
	if !ok || t.DeletedAt != nil {
		return nil, false, ErrTeamNotFound
	}
	m, ok := r.members[teamID][actorUserID]
	if !ok || m.Status != TeamMemberStatusActive {
		return nil, false, ErrTeamNotMember
	}
	if m.Role != TeamRoleOwner && m.Role != TeamRoleAdmin {
		return nil, false, ErrTeamForbidden
	}
	if input.Status != nil && m.Role != TeamRoleOwner {
		return nil, false, ErrTeamForbidden
	}
	if input.Name != nil {
		t.Name = *input.Name
	}
	if input.Description != nil {
		t.Description = *input.Description
	}
	if input.AllowMemberKeyCreation != nil {
		t.AllowMemberKeyCreation = *input.AllowMemberKeyCreation
	}
	if input.MaxMembers != nil {
		t.MaxMembers = *input.MaxMembers
	}
	if input.MaxAPIKeys != nil {
		t.MaxAPIKeys = *input.MaxAPIKeys
	}
	if input.ClearDailyLimit {
		t.DailyLimitUSD = nil
	} else if input.DailyLimitUSD != nil {
		v, _ := input.DailyLimitUSD.Float64()
		t.DailyLimitUSD = &v
	}
	if input.ClearMonthlyLimit {
		t.MonthlyLimitUSD = nil
	} else if input.MonthlyLimitUSD != nil {
		v, _ := input.MonthlyLimitUSD.Float64()
		t.MonthlyLimitUSD = &v
	}
	statusChanged := false
	if input.Status != nil && *input.Status != t.Status {
		t.Status = *input.Status
		statusChanged = true
	}
	t.UpdatedAt = time.Now().UTC()
	cp := *t
	return &cp, statusChanged, nil
}

func (r *memTeamRepo) DissolveTeamAtomic(ctx context.Context, teamID, ownerUserID int64, refID string, txHook TeamTxHook) (*TeamDissolveResult, error) {
	t, ok := r.teams[teamID]
	if !ok || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	if t.OwnerUserID != ownerUserID {
		return nil, ErrTeamForbidden
	}
	if t.FrozenBalance != 0 {
		return nil, ErrTeamFrozenBalanceNonZero
	}
	u := r.users[ownerUserID]
	refunded := t.Balance
	stagedUserBal := u.Balance
	var stagedEntry *TeamWalletLedgerEntry
	if refunded > 0 {
		stagedUserBal = u.Balance.Add(decimal.NewFromFloat(refunded)).Truncate(8)
		uBal, _ := stagedUserBal.Float64()
		stagedEntry = &TeamWalletLedgerEntry{
			ID:               r.nextLedgerID,
			TeamID:           teamID,
			ActorUserID:      ownerUserID,
			Action:           TeamWalletActionWithdraw,
			Amount:           -refunded,
			TeamBalanceAfter: 0,
			UserBalanceAfter: &uBal,
			RefID:            refID,
			Note:             "team dissolved refund",
			CreatedAt:        time.Now().UTC(),
		}
	}
	if txHook != nil {
		if err := txHook(ctx, nil); err != nil {
			return nil, err
		}
	}
	if stagedEntry != nil {
		u.Balance = stagedUserBal
		r.ledger[teamID] = append(r.ledger[teamID], *stagedEntry)
		r.nextLedgerID++
	}
	now := time.Now().UTC()
	t.Status = TeamStatusDisabled
	t.Balance = 0
	t.DeletedAt = &now
	delete(r.members, teamID)
	ownerBal, _ := u.Balance.Float64()
	return &TeamDissolveResult{
		TeamID:         teamID,
		RefundedAmount: refunded,
		OwnerBalance:   ownerBal,
	}, nil
}

func (r *memTeamRepo) DepositToTeamAtomic(_ context.Context, teamID, actorUserID int64, amount decimal.Decimal, refID, note string) (*TeamWalletTransferResult, error) {
	t, ok := r.teams[teamID]
	if !ok || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	if t.Status != TeamStatusActive {
		return nil, ErrTeamDisabled
	}
	m, ok := r.members[teamID][actorUserID]
	if !ok || m.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}
	if m.Role != TeamRoleOwner && m.Role != TeamRoleAdmin {
		return nil, ErrTeamForbidden
	}
	amtFloat, _ := amount.Truncate(8).Float64()
	for _, e := range r.ledger[teamID] {
		if e.RefID == refID {
			if e.Action != TeamWalletActionDeposit || e.ActorUserID != actorUserID || e.Amount != amtFloat {
				return nil, ErrTeamRefIDConflict
			}
			var uBal float64
			if e.UserBalanceAfter != nil {
				uBal = *e.UserBalanceAfter
			}
			cp := e
			return &TeamWalletTransferResult{
				Ledger:           &cp,
				TeamBalance:      e.TeamBalanceAfter,
				UserBalance:      uBal,
				IdempotentReplay: true,
			}, nil
		}
	}
	u := r.users[actorUserID]
	if u.Balance.Sub(u.FrozenBalance).LessThan(amount) {
		return nil, ErrTeamUserInsufficientFunds
	}
	u.Balance = u.Balance.Sub(amount).Truncate(8)
	tBalDec := decimal.NewFromFloat(t.Balance).Add(amount).Truncate(8)
	t.Balance, _ = tBalDec.Float64()
	uBal, _ := u.Balance.Float64()
	entry := TeamWalletLedgerEntry{
		ID:               r.nextLedgerID,
		TeamID:           teamID,
		ActorUserID:      actorUserID,
		Action:           TeamWalletActionDeposit,
		Amount:           amtFloat,
		TeamBalanceAfter: t.Balance,
		UserBalanceAfter: &uBal,
		RefID:            refID,
		Note:             note,
		CreatedAt:        time.Now().UTC(),
	}
	r.nextLedgerID++
	r.ledger[teamID] = append(r.ledger[teamID], entry)
	return &TeamWalletTransferResult{
		Ledger:           &entry,
		TeamBalance:      t.Balance,
		UserBalance:      uBal,
		UserBalanceDelta: -amtFloat,
	}, nil
}

func (r *memTeamRepo) WithdrawFromTeamAtomic(_ context.Context, teamID, ownerUserID int64, amount decimal.Decimal, refID, note string) (*TeamWalletTransferResult, error) {
	t, ok := r.teams[teamID]
	if !ok || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	if t.OwnerUserID != ownerUserID {
		return nil, ErrTeamForbidden
	}
	if refID != "" {
		for i := range r.ledger[teamID] {
			e := r.ledger[teamID][i]
			if e.RefID == refID {
				existingAmt := decimal.NewFromFloat(e.Amount).Neg().Truncate(8)
				if e.Action != TeamWalletActionWithdraw || e.ActorUserID != ownerUserID || !existingAmt.Equal(amount.Truncate(8)) {
					return nil, ErrTeamRefIDConflict
				}
				u := r.users[ownerUserID]
				uBal, _ := u.Balance.Float64()
				cp := e
				return &TeamWalletTransferResult{
					Ledger:           &cp,
					TeamBalance:      cp.TeamBalanceAfter,
					UserBalance:      uBal,
					IdempotentReplay: true,
				}, nil
			}
		}
	}
	avail := decimal.NewFromFloat(t.Balance).Sub(decimal.NewFromFloat(t.FrozenBalance))
	if avail.LessThan(amount) {
		return nil, ErrTeamInsufficientBalance
	}
	amtFloat, _ := amount.Truncate(8).Float64()
	u := r.users[ownerUserID]
	u.Balance = u.Balance.Add(amount).Truncate(8)
	tBalDec := decimal.NewFromFloat(t.Balance).Sub(amount).Truncate(8)
	t.Balance, _ = tBalDec.Float64()
	uBal, _ := u.Balance.Float64()
	entry := TeamWalletLedgerEntry{
		ID:               r.nextLedgerID,
		TeamID:           teamID,
		ActorUserID:      ownerUserID,
		Action:           TeamWalletActionWithdraw,
		Amount:           -amtFloat,
		TeamBalanceAfter: t.Balance,
		UserBalanceAfter: &uBal,
		RefID:            refID,
		Note:             note,
		CreatedAt:        time.Now().UTC(),
	}
	r.nextLedgerID++
	r.ledger[teamID] = append(r.ledger[teamID], entry)
	return &TeamWalletTransferResult{
		Ledger:           &entry,
		TeamBalance:      t.Balance,
		UserBalance:      uBal,
		UserBalanceDelta: amtFloat,
	}, nil
}

func (r *memTeamRepo) ListWalletLedger(_ context.Context, teamID int64, _ *int64, params pagination.PaginationParams) ([]TeamWalletLedgerEntry, *pagination.PaginationResult, error) {
	raw := r.ledger[teamID]
	items := make([]TeamWalletLedgerEntry, len(raw))
	for i := range raw {
		items[i] = raw[i]
		if raw[i].UserBalanceAfter != nil {
			v := *raw[i].UserBalanceAfter
			items[i].UserBalanceAfter = &v
		}
	}
	return items, &pagination.PaginationResult{Total: int64(len(items)), Page: params.Page, PageSize: params.Limit(), Pages: 1}, nil
}

func (r *memTeamRepo) ListMembers(_ context.Context, teamID int64) ([]TeamMember, error) {
	out := make([]TeamMember, 0, len(r.members[teamID]))
	for _, m := range r.members[teamID] {
		out = append(out, *m)
	}
	return out, nil
}

func (r *memTeamRepo) UpdateMemberAtomic(ctx context.Context, teamID, actorUserID, targetUserID int64, input TeamMemberUpdateInput, deactivateHook TeamTxHook) (*TeamMember, bool, error) {
	if _, ok := r.teams[teamID]; !ok {
		return nil, false, ErrTeamNotFound
	}
	actor, ok := r.members[teamID][actorUserID]
	if !ok || actor.Status != TeamMemberStatusActive {
		return nil, false, ErrTeamNotMember
	}
	if actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin {
		return nil, false, ErrTeamForbidden
	}
	target, ok := r.members[teamID][targetUserID]
	if !ok {
		return nil, false, ErrTeamNotMember
	}
	if target.Role == TeamRoleOwner && (actor.Role != TeamRoleOwner || input.Role != nil || input.Status != nil) {
		return nil, false, ErrTeamForbidden
	}
	if actor.Role == TeamRoleAdmin && target.Role == TeamRoleAdmin {
		return nil, false, ErrTeamForbidden
	}
	if input.Role != nil && actor.Role != TeamRoleOwner {
		return nil, false, ErrTeamForbidden
	}
	staged := *target
	deactivated := false
	if input.Role != nil {
		staged.Role = *input.Role
	}
	if input.Status != nil {
		if target.Status != TeamMemberStatusActive && *input.Status == TeamMemberStatusActive {
			activeCount, countErr := r.CountActiveMembers(ctx, teamID)
			if countErr != nil {
				return nil, false, countErr
			}
			if activeCount >= int64(r.teams[teamID].MaxMembers) {
				return nil, false, ErrTeamMemberLimitReached
			}
		}
		if target.Status == TeamMemberStatusActive && *input.Status != TeamMemberStatusActive {
			deactivated = true
		}
		staged.Status = *input.Status
	}
	if input.QuotaLimit != nil {
		v, _ := input.QuotaLimit.Float64()
		staged.QuotaLimit = &v
	}
	if deactivated && deactivateHook != nil {
		if err := deactivateHook(ctx, nil); err != nil {
			return nil, false, err
		}
	}
	*target = staged
	cp := staged
	return &cp, deactivated, nil
}

func (r *memTeamRepo) ResetMemberQuotaAtomic(_ context.Context, teamID, actorUserID, targetUserID int64) (*TeamMember, error) {
	actor, ok := r.members[teamID][actorUserID]
	if !ok || (actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin) {
		return nil, ErrTeamForbidden
	}
	target, ok := r.members[teamID][targetUserID]
	if !ok {
		return nil, ErrTeamNotMember
	}
	if actor.Role == TeamRoleAdmin && (target.Role == TeamRoleOwner || target.Role == TeamRoleAdmin) {
		return nil, ErrTeamForbidden
	}
	zero := 0.0
	target.QuotaUsed = &zero
	cp := *target
	return &cp, nil
}

func (r *memTeamRepo) RemoveMemberAtomic(ctx context.Context, teamID, actorUserID, targetUserID int64, deactivateHook TeamTxHook) error {
	actor, ok := r.members[teamID][actorUserID]
	if !ok || (actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin) {
		return ErrTeamForbidden
	}
	target, ok := r.members[teamID][targetUserID]
	if !ok {
		return ErrTeamNotMember
	}
	if target.Role == TeamRoleOwner {
		return ErrTeamForbidden
	}
	if actor.Role == TeamRoleAdmin && target.Role != TeamRoleMember {
		return ErrTeamForbidden
	}
	if deactivateHook != nil {
		if err := deactivateHook(ctx, nil); err != nil {
			return err
		}
	}
	delete(r.members[teamID], targetUserID)
	return nil
}

func (r *memTeamRepo) LeaveTeamAtomic(ctx context.Context, teamID, userID int64, deactivateHook TeamTxHook) error {
	m, ok := r.members[teamID][userID]
	if !ok {
		return ErrTeamNotMember
	}
	if m.Role == TeamRoleOwner {
		return ErrTeamOwnerCannotLeave
	}
	if deactivateHook != nil {
		if err := deactivateHook(ctx, nil); err != nil {
			return err
		}
	}
	delete(r.members[teamID], userID)
	return nil
}

func (r *memTeamRepo) TransferOwnershipAtomic(_ context.Context, teamID, currentOwnerID, targetUserID int64) (*Team, error) {
	t, ok := r.teams[teamID]
	if !ok || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	if t.OwnerUserID != currentOwnerID {
		return nil, ErrTeamForbidden
	}
	if t.Status != TeamStatusActive {
		return nil, ErrTeamDisabled
	}
	if t.FrozenBalance != 0 {
		return nil, ErrTeamFrozenBalanceNonZero
	}
	if t.Balance != 0 {
		return nil, ErrTeamTransferRequiresZeroBalance
	}
	cur := r.members[teamID][currentOwnerID]
	tgt, ok := r.members[teamID][targetUserID]
	if !ok || tgt.Status != TeamMemberStatusActive {
		return nil, ErrTeamNotMember
	}
	u := r.users[targetUserID]
	if !sameSubsitePtr(t.SubsiteID, u.SubsiteID) {
		return nil, ErrTeamSubsiteMismatch
	}
	cur.Role = TeamRoleAdmin
	tgt.Role = TeamRoleOwner
	t.OwnerUserID = targetUserID
	cp := *t
	return &cp, nil
}

func (r *memTeamRepo) CreateInvitationAtomic(_ context.Context, input TeamCreateInvitationInput) (*TeamInvitation, error) {
	t, ok := r.teams[input.TeamID]
	if !ok || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	actor, ok := r.members[input.TeamID][input.InviterUserID]
	if !ok || (actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin) {
		return nil, ErrTeamForbidden
	}
	var resolvedUID *int64
	if input.InviteType == TeamInviteTypeDirect {
		if input.InviteeUserID != nil {
			u, ok := r.users[*input.InviteeUserID]
			if !ok {
				return nil, ErrUserNotFound
			}
			if !sameSubsitePtr(t.SubsiteID, u.SubsiteID) {
				return nil, ErrTeamSubsiteMismatch
			}
			resolvedUID = input.InviteeUserID
		} else if input.InviteeEmail != "" {
			for _, u := range r.users {
				if strings.EqualFold(u.Email, input.InviteeEmail) {
					if !sameSubsitePtr(t.SubsiteID, u.SubsiteID) {
						return nil, ErrTeamSubsiteMismatch
					}
					id := u.ID
					resolvedUID = &id
				}
			}
		}
		if resolvedUID != nil {
			if _, exists := r.members[input.TeamID][*resolvedUID]; exists {
				return nil, ErrTeamAlreadyMember
			}
		}
	}
	id := r.nextInviteID
	r.nextInviteID++
	inv := TeamInvitation{
		ID:            id,
		TeamID:        input.TeamID,
		TeamName:      t.Name,
		InviterUserID: input.InviterUserID,
		InviteeUserID: resolvedUID,
		InviteeEmail:  input.InviteeEmail,
		InviteType:    input.InviteType,
		Role:          input.Role,
		TokenPrefix:   input.TokenPrefix,
		MaxUses:       input.MaxUses,
		Status:        TeamInviteStatusPending,
		ExpiresAt:     input.ExpiresAt,
		CreatedAt:     time.Now().UTC(),
		UpdatedAt:     time.Now().UTC(),
	}
	r.invitations[id] = &TeamInvitationRecord{
		TeamInvitation: inv,
		TokenHash:      input.TokenHash,
		TeamStatus:     t.Status,
		TeamSubsite:    t.SubsiteID,
		MaxMembers:     t.MaxMembers,
	}
	return &inv, nil
}

func (r *memTeamRepo) ListTeamInvitations(_ context.Context, teamID int64, params pagination.PaginationParams) ([]TeamInvitation, *pagination.PaginationResult, error) {
	out := make([]TeamInvitation, 0)
	for _, rec := range r.invitations {
		if rec.TeamID == teamID {
			out = append(out, rec.TeamInvitation)
		}
	}
	return out, &pagination.PaginationResult{Total: int64(len(out)), Page: params.Page, PageSize: params.Limit(), Pages: 1}, nil
}

func (r *memTeamRepo) RevokeInvitationAtomic(_ context.Context, teamID, actorUserID, inviteID int64) error {
	actor, ok := r.members[teamID][actorUserID]
	if !ok || (actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin) {
		return ErrTeamForbidden
	}
	rec, ok := r.invitations[inviteID]
	if !ok || rec.TeamID != teamID {
		return ErrTeamInvitationNotFound
	}
	if rec.Status != TeamInviteStatusPending {
		return ErrTeamInvitationInvalid
	}
	rec.Status = TeamInviteStatusRevoked
	return nil
}

func (r *memTeamRepo) ListMyInvitations(_ context.Context, userID int64, userEmail string) ([]TeamInvitation, error) {
	out := make([]TeamInvitation, 0)
	for _, rec := range r.invitations {
		if rec.Status != TeamInviteStatusPending || rec.InviteType != TeamInviteTypeDirect {
			continue
		}
		if (rec.InviteeUserID != nil && *rec.InviteeUserID == userID) ||
			(rec.InviteeUserID == nil && strings.EqualFold(rec.InviteeEmail, userEmail)) {
			out = append(out, rec.TeamInvitation)
		}
	}
	return out, nil
}

func (r *memTeamRepo) GetInvitationPreviewByTokenHash(_ context.Context, tokenHash string, viewerUserID int64) (*TeamInvitationPreview, error) {
	for _, rec := range r.invitations {
		if rec.TokenHash == tokenHash {
			t := r.teams[rec.TeamID]
			valid := rec.Status == TeamInviteStatusPending && rec.ExpiresAt.After(time.Now()) && rec.UsedCount < rec.MaxUses && t != nil && t.Status == TeamStatusActive
			reason := ""
			if !valid {
				reason = "INVITATION_INVALID"
			}
			already := false
			if viewerUserID > 0 {
				if _, ok := r.members[rec.TeamID][viewerUserID]; ok {
					already = true
				}
				if valid {
					u := r.users[viewerUserID]
					if !sameSubsitePtr(t.SubsiteID, u.SubsiteID) {
						valid = false
						reason = "TEAM_SUBSITE_MISMATCH"
					}
				}
			}
			return &TeamInvitationPreview{
				TeamID:        rec.TeamID,
				TeamName:      rec.TeamName,
				TeamStatus:    t.Status,
				Role:          rec.Role,
				InviteType:    rec.InviteType,
				InviterName:   "owner",
				ExpiresAt:     rec.ExpiresAt,
				Valid:         valid,
				InvalidReason: reason,
				AlreadyMember: already,
			}, nil
		}
	}
	return nil, ErrTeamInvitationNotFound
}

func (r *memTeamRepo) AcceptInvitationByTokenHashAtomic(_ context.Context, tokenHash string, userID int64) (*TeamMember, error) {
	for id, rec := range r.invitations {
		if rec.TokenHash == tokenHash {
			return r.AcceptInvitationByIDAtomic(context.Background(), id, userID)
		}
	}
	return nil, ErrTeamInvitationNotFound
}

func (r *memTeamRepo) AcceptInvitationByIDAtomic(_ context.Context, inviteID, userID int64) (*TeamMember, error) {
	rec, ok := r.invitations[inviteID]
	if !ok {
		return nil, ErrTeamInvitationNotFound
	}
	t := r.teams[rec.TeamID]
	if t == nil || t.DeletedAt != nil {
		return nil, ErrTeamNotFound
	}
	if t.Status != TeamStatusActive {
		return nil, ErrTeamDisabled
	}
	if rec.Status != TeamInviteStatusPending || rec.UsedCount >= rec.MaxUses || !rec.ExpiresAt.After(time.Now()) {
		return nil, ErrTeamInvitationInvalid
	}
	u := r.users[userID]
	if !sameSubsitePtr(t.SubsiteID, u.SubsiteID) {
		return nil, ErrTeamSubsiteMismatch
	}
	if rec.InviteType == TeamInviteTypeDirect {
		if rec.InviteeUserID != nil && *rec.InviteeUserID != userID {
			return nil, ErrTeamInvitationWrongTarget
		}
		if rec.InviteeUserID == nil && !strings.EqualFold(rec.InviteeEmail, u.Email) {
			return nil, ErrTeamInvitationWrongTarget
		}
	}
	if _, exists := r.members[rec.TeamID][userID]; exists {
		return nil, ErrTeamAlreadyMember
	}
	cnt, _ := r.CountActiveMembers(context.Background(), rec.TeamID)
	if int(cnt) >= t.MaxMembers {
		return nil, ErrTeamMemberLimitReached
	}
	ql, qu := 0.0, 0.0
	m := &TeamMember{
		ID:         r.nextMemberID,
		TeamID:     rec.TeamID,
		UserID:     userID,
		Email:      u.Email,
		Username:   u.Username,
		Role:       rec.Role,
		Status:     TeamMemberStatusActive,
		QuotaLimit: &ql,
		QuotaUsed:  &qu,
		JoinedAt:   time.Now().UTC(),
	}
	r.nextMemberID++
	r.members[rec.TeamID][userID] = m
	rec.UsedCount++
	if rec.UsedCount >= rec.MaxUses {
		rec.Status = TeamInviteStatusAccepted
	}
	cp := *m
	return &cp, nil
}

func (r *memTeamRepo) DeclineInvitationAtomic(_ context.Context, inviteID, userID int64) error {
	rec, ok := r.invitations[inviteID]
	if !ok {
		return ErrTeamInvitationNotFound
	}
	u := r.users[userID]
	if rec.InviteeUserID != nil && *rec.InviteeUserID != userID {
		return ErrTeamInvitationWrongTarget
	}
	if rec.InviteeUserID == nil && !strings.EqualFold(rec.InviteeEmail, u.Email) {
		return ErrTeamInvitationWrongTarget
	}
	rec.Status = TeamInviteStatusDeclined
	return nil
}

func (r *memTeamRepo) GetTeamUsageSummary(_ context.Context, teamID int64, startDate, endDate time.Time, onlyUserID *int64) (*TeamUsageSummary, error) {
	items := r.usageDaily[teamID]
	filtered := make([]TeamMemberUsageItem, 0)
	var reqs int64
	var cost float64
	for _, it := range items {
		if onlyUserID != nil && it.UserID != *onlyUserID {
			continue
		}
		filtered = append(filtered, it)
		reqs += it.Requests
		cost += it.ActualCost
	}
	return &TeamUsageSummary{
		TeamID:     teamID,
		StartDate:  startDate.Format("2006-01-02"),
		EndDate:    endDate.Format("2006-01-02"),
		Requests:   reqs,
		ActualCost: cost,
		Members:    filtered,
	}, nil
}

type stubTeamHooks struct {
	dissolvedTx  int
	dissolved    int
	deactTx      int
	deact        int
	statusChange int
}

func (h *stubTeamHooks) OnTeamDissolvedTx(_ context.Context, _ *sql.Tx, _ int64) error {
	h.dissolvedTx++
	return nil
}
func (h *stubTeamHooks) AfterTeamDissolved(_ context.Context, _ int64) { h.dissolved++ }
func (h *stubTeamHooks) OnMemberDeactivatedTx(_ context.Context, _ *sql.Tx, _, _ int64) error {
	h.deactTx++
	return nil
}
func (h *stubTeamHooks) AfterMemberDeactivated(_ context.Context, _, _ int64) { h.deact++ }
func (h *stubTeamHooks) OnTeamBalanceOrStatusChanged(_ context.Context, _ int64) {
	h.statusChange++
}

type stubTeamSettingRepo struct {
	values map[string]string
	getErr error
}

func (s *stubTeamSettingRepo) Get(_ context.Context, key string) (*Setting, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	v, ok := s.values[key]
	if !ok {
		return nil, ErrSettingNotFound
	}
	return &Setting{Key: key, Value: v}, nil
}
func (s *stubTeamSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if s.getErr != nil {
		return "", s.getErr
	}
	v, ok := s.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}
func (s *stubTeamSettingRepo) Set(_ context.Context, key, value string) error {
	s.values[key] = value
	return nil
}
func (s *stubTeamSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := s.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}
func (s *stubTeamSettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		s.values[k] = v
	}
	return nil
}
func (s *stubTeamSettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	return s.values, nil
}
func (s *stubTeamSettingRepo) Delete(_ context.Context, key string) error {
	delete(s.values, key)
	return nil
}

func TestTeamService_FullLifecycleRBACWalletAndSubsiteIsolation(t *testing.T) {
	repo := newMemTeamRepo()
	sub1 := int64(1)
	sub2 := int64(2)
	repo.users[1] = &TeamUserRecord{ID: 1, Email: "owner@example.com", Username: "owner", Status: StatusActive, Balance: decimal.NewFromInt(100)}
	repo.users[2] = &TeamUserRecord{ID: 2, Email: "admin@example.com", Username: "admin", Status: StatusActive, Balance: decimal.NewFromInt(50)}
	repo.users[3] = &TeamUserRecord{ID: 3, Email: "member@example.com", Username: "member", Status: StatusActive, Balance: decimal.NewFromInt(20)}
	repo.users[4] = &TeamUserRecord{ID: 4, Email: "sub1@example.com", Username: "sub1", Status: StatusActive, SubsiteID: &sub1}
	repo.users[5] = &TeamUserRecord{ID: 5, Email: "sub2@example.com", Username: "sub2", Status: StatusActive, SubsiteID: &sub2}

	hooks := &stubTeamHooks{}
	svc := NewTeamService(repo, nil, nil, nil)
	svc.SetPlatformHooks(hooks)
	ctx := context.Background()

	// 1. Create team sanitizes HTML XSS & creates owner
	detail, err := svc.CreateTeam(ctx, 1, CreateTeamRequest{
		Name:        "<b>Core</b> Team",
		Description: "<script>alert(1)</script>Shared workspace",
	})
	require.NoError(t, err)
	require.Equal(t, "Core Team", detail.Name)
	require.Equal(t, "alert(1)Shared workspace", detail.Description)
	require.NotContains(t, detail.Description, "<script>")
	require.Equal(t, TeamRoleOwner, detail.MyRole)
	require.NotNil(t, detail.Balance)

	// 2. Deposit from owner (25) + idempotent replay
	dep1, err := svc.DepositToTeam(ctx, detail.ID, 1, 25, "dep-ref-1", "initial")
	require.NoError(t, err)
	require.False(t, dep1.IdempotentReplay)
	require.InDelta(t, 25.0, dep1.TeamBalance, 1e-6)
	require.InDelta(t, 75.0, dep1.UserBalance, 1e-6)

	depReplay, err := svc.DepositToTeam(ctx, detail.ID, 1, 25, "dep-ref-1", "initial")
	require.NoError(t, err)
	require.True(t, depReplay.IdempotentReplay)

	// Conflicting ref_id rejected
	_, err = svc.DepositToTeam(ctx, detail.ID, 1, 10, "dep-ref-1", "different")
	require.ErrorIs(t, err, ErrTeamRefIDConflict)

	// 3. Admin privileges require a named recipient. The raw token is returned only once.
	_, err = svc.CreateInvitation(ctx, detail.ID, 1, CreateTeamInvitationRequest{InviteType: TeamInviteTypeLink, Role: TeamRoleAdmin})
	require.Error(t, err)
	recipient := int64(2)
	invCreated, err := svc.CreateInvitation(ctx, detail.ID, 1, CreateTeamInvitationRequest{
		InviteType:    TeamInviteTypeDirect,
		InviteeUserID: &recipient,
		Role:          TeamRoleAdmin,
	})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(invCreated.Token, "tinv_"))
	sum := sha256.Sum256([]byte(invCreated.Token))
	expectedHash := hex.EncodeToString(sum[:])
	require.Equal(t, expectedHash, repo.invitations[invCreated.Invitation.ID].TokenHash)

	// Preview works without leaking member emails
	preview, err := svc.GetInvitationPreview(ctx, invCreated.Token, 2)
	require.NoError(t, err)
	require.True(t, preview.Valid)
	require.Equal(t, TeamRoleAdmin, preview.Role)

	// Subsite user (subsite_id=1) cannot preview or accept main-site team invite (subsite_id=nil)
	subPreview, err := svc.GetInvitationPreview(ctx, invCreated.Token, 4)
	require.NoError(t, err)
	require.False(t, subPreview.Valid)
	require.Equal(t, "TEAM_SUBSITE_MISMATCH", subPreview.InvalidReason)

	_, err = svc.AcceptInvitationByToken(ctx, invCreated.Token, 4)
	require.ErrorIs(t, err, ErrTeamSubsiteMismatch)

	// User 2 accepts admin invite
	joinedAdmin, err := svc.AcceptInvitationByToken(ctx, invCreated.Token, 2)
	require.NoError(t, err)
	require.Equal(t, TeamRoleAdmin, joinedAdmin.Role)

	// Token exhausted after max_uses=1
	_, err = svc.AcceptInvitationByToken(ctx, invCreated.Token, 3)
	require.ErrorIs(t, err, ErrTeamInvitationInvalid)

	// Direct invite to user 3 as member
	invDirect, err := svc.CreateInvitation(ctx, detail.ID, 2, CreateTeamInvitationRequest{
		InviteType:   TeamInviteTypeDirect,
		InviteeEmail: "member@example.com",
		Role:         TeamRoleMember,
	})
	require.NoError(t, err)

	// Wrong user cannot accept direct invite
	_, err = svc.AcceptInvitationByToken(ctx, invDirect.Token, 1)
	require.ErrorIs(t, err, ErrTeamInvitationWrongTarget)

	joinedMember, err := svc.AcceptInvitationByID(ctx, invDirect.Invitation.ID, 3)
	require.NoError(t, err)
	require.Equal(t, TeamRoleMember, joinedMember.Role)

	// 4. Member detail redacts team wallet balance & settings
	memberDetail, err := svc.GetTeamDetail(ctx, detail.ID, 3)
	require.NoError(t, err)
	require.Nil(t, memberDetail.Balance)
	require.Nil(t, memberDetail.FrozenBalance)

	// Member cannot deposit, withdraw, list ledger, or invite
	_, err = svc.DepositToTeam(ctx, detail.ID, 3, 5, "", "")
	require.ErrorIs(t, err, ErrTeamForbidden)
	_, err = svc.WithdrawFromTeam(ctx, detail.ID, 2, 5, "", "")
	require.ErrorIs(t, err, ErrTeamForbidden)
	_, _, err = svc.ListWalletLedger(ctx, detail.ID, 3, pagination.DefaultPagination())
	require.ErrorIs(t, err, ErrTeamForbidden)

	// Admin cannot modify owner or change member role
	adminRole := TeamRoleAdmin
	_, err = svc.UpdateMember(ctx, detail.ID, 2, 3, UpdateTeamMemberRequest{Role: &adminRole})
	require.ErrorIs(t, err, ErrTeamForbidden)

	// Admin CAN suspend member -> fires deactivation hooks
	susp := TeamMemberStatusSuspended
	_, err = svc.UpdateMember(ctx, detail.ID, 2, 3, UpdateTeamMemberRequest{Status: &susp})
	require.NoError(t, err)
	require.Equal(t, 1, hooks.deactTx)
	require.Equal(t, 1, hooks.deact)

	// Reactivate member & check usage scoping
	act := TeamMemberStatusActive
	_, err = svc.UpdateMember(ctx, detail.ID, 2, 3, UpdateTeamMemberRequest{Status: &act})
	require.NoError(t, err)
	repo.usageDaily[detail.ID] = []TeamMemberUsageItem{
		{UserID: 1, Username: "owner", Role: TeamRoleOwner, Requests: 10, ActualCost: 5.0},
		{UserID: 3, Username: "member", Role: TeamRoleMember, Requests: 2, ActualCost: 1.0},
	}
	memberUsage, err := svc.GetTeamUsageSummary(ctx, detail.ID, 3, time.Time{}, time.Time{})
	require.NoError(t, err)
	require.Len(t, memberUsage.Members, 1)
	require.Equal(t, int64(3), memberUsage.Members[0].UserID)

	ownerUsage, err := svc.GetTeamUsageSummary(ctx, detail.ID, 1, time.Time{}, time.Time{})
	require.NoError(t, err)
	require.Len(t, ownerUsage.Members, 2)

	// 5. Owner cannot leave without transferring
	err = svc.LeaveTeam(ctx, detail.ID, 1)
	require.ErrorIs(t, err, ErrTeamOwnerCannotLeave)

	// Owner withdraws 10 -> owner balance 75 + 10 = 85, team balance 15
	wd, err := svc.WithdrawFromTeam(ctx, detail.ID, 1, 10, "", "partial withdraw")
	require.NoError(t, err)
	require.InDelta(t, 15.0, wd.TeamBalance, 1e-6)
	require.InDelta(t, 85.0, wd.UserBalance, 1e-6)

	// Transfer ownership with non-zero balance must be rejected to prevent P2P balance laundering
	_, err = svc.TransferOwnership(ctx, detail.ID, 1, 2)
	require.ErrorIs(t, err, ErrTeamTransferRequiresZeroBalance)

	// Withdraw remaining 15 to 0, then transfer ownership from 1 -> 2
	wd2, err := svc.WithdrawFromTeam(ctx, detail.ID, 1, 15, "", "clear before transfer")
	require.NoError(t, err)
	require.InDelta(t, 0.0, wd2.TeamBalance, 1e-6)
	require.InDelta(t, 100.0, wd2.UserBalance, 1e-6)

	transferred, err := svc.TransferOwnership(ctx, detail.ID, 1, 2)
	require.NoError(t, err)
	require.Equal(t, int64(2), transferred.OwnerUserID)

	// New owner (2) deposits 15 (50 -> 35), then dissolves and receives 15 refund (35 -> 50)
	depNewOwner, err := svc.DepositToTeam(ctx, detail.ID, 2, 15, "", "new owner deposit")
	require.NoError(t, err)
	require.InDelta(t, 15.0, depNewOwner.TeamBalance, 1e-6)
	require.InDelta(t, 35.0, depNewOwner.UserBalance, 1e-6)

	dissolved, err := svc.DissolveTeam(ctx, detail.ID, 2)
	require.NoError(t, err)
	require.InDelta(t, 15.0, dissolved.RefundedAmount, 1e-6)
	require.InDelta(t, 50.0, dissolved.OwnerBalance, 1e-6)
	require.Equal(t, 1, hooks.dissolvedTx)
	require.Equal(t, 1, hooks.dissolved)
}

func TestTeamService_TeamsDisabledGate(t *testing.T) {
	repo := newMemTeamRepo()
	repo.users[1] = &TeamUserRecord{ID: 1, Email: "u1@example.com", Status: StatusActive}
	settingSvc := NewSettingService(&stubTeamSettingRepo{
		values: map[string]string{SettingKeyTeamsEnabled: "false"},
	}, nil)
	svc := NewTeamService(repo, nil, nil, settingSvc)

	_, err := svc.ListMyTeams(context.Background(), 1)
	require.ErrorIs(t, err, ErrTeamsDisabled)
}

func TestTeamService_UpdateTeam_BudgetLimitInvalidatesAuthCache(t *testing.T) {
	repo := newMemTeamRepo()
	repo.users[1] = &TeamUserRecord{ID: 1, Email: "owner@example.com", Username: "owner", Status: StatusActive}

	hooks := &stubTeamHooks{}
	svc := NewTeamService(repo, nil, nil, nil)
	svc.SetPlatformHooks(hooks)
	ctx := context.Background()

	detail, err := svc.CreateTeam(ctx, 1, CreateTeamRequest{Name: "Budget Team"})
	require.NoError(t, err)
	require.Equal(t, 0, hooks.statusChange)

	// Non-limit / non-status update must not invalidate auth cache unnecessarily.
	renamed := "Budget Team Renamed"
	updated, err := svc.UpdateTeam(ctx, detail.ID, 1, UpdateTeamRequest{Name: &renamed})
	require.NoError(t, err)
	require.Equal(t, renamed, updated.Name)
	require.Equal(t, 0, hooks.statusChange)

	// Setting daily limit invalidates auth cache.
	dailyLimit := 25.5
	updated, err = svc.UpdateTeam(ctx, detail.ID, 1, UpdateTeamRequest{DailyLimitUSD: &dailyLimit})
	require.NoError(t, err)
	require.NotNil(t, updated.DailyLimitUSD)
	require.InDelta(t, dailyLimit, *updated.DailyLimitUSD, 1e-9)
	require.Equal(t, 1, hooks.statusChange)

	// Clearing daily limit invalidates auth cache.
	updated, err = svc.UpdateTeam(ctx, detail.ID, 1, UpdateTeamRequest{ClearDailyLimit: true})
	require.NoError(t, err)
	require.Nil(t, updated.DailyLimitUSD)
	require.Equal(t, 2, hooks.statusChange)

	// Setting monthly limit invalidates auth cache.
	monthlyLimit := 100.0
	updated, err = svc.UpdateTeam(ctx, detail.ID, 1, UpdateTeamRequest{MonthlyLimitUSD: &monthlyLimit})
	require.NoError(t, err)
	require.NotNil(t, updated.MonthlyLimitUSD)
	require.InDelta(t, monthlyLimit, *updated.MonthlyLimitUSD, 1e-9)
	require.Equal(t, 3, hooks.statusChange)

	// Clearing monthly limit invalidates auth cache.
	updated, err = svc.UpdateTeam(ctx, detail.ID, 1, UpdateTeamRequest{ClearMonthlyLimit: true})
	require.NoError(t, err)
	require.Nil(t, updated.MonthlyLimitUSD)
	require.Equal(t, 4, hooks.statusChange)

	// Status change still invalidates auth cache.
	disabled := TeamStatusDisabled
	updated, err = svc.UpdateTeam(ctx, detail.ID, 1, UpdateTeamRequest{Status: &disabled})
	require.NoError(t, err)
	require.Equal(t, TeamStatusDisabled, updated.Status)
	require.Equal(t, 5, hooks.statusChange)
}

func TestTeamService_LedgerRedactionReactivationCapUsageWindowAndTransientSettingError(t *testing.T) {
	repo := newMemTeamRepo()
	repo.users[1] = &TeamUserRecord{ID: 1, Email: "owner@example.com", Username: "owner", Status: StatusActive, Balance: decimal.NewFromInt(100)}
	repo.users[2] = &TeamUserRecord{ID: 2, Email: "admin@example.com", Username: "admin", Status: StatusActive, Balance: decimal.NewFromInt(50)}
	repo.users[3] = &TeamUserRecord{ID: 3, Email: "m3@example.com", Username: "m3", Status: StatusActive}

	svc := NewTeamService(repo, nil, nil, nil)
	ctx := context.Background()

	maxMembers := 2
	detail, err := svc.CreateTeam(ctx, 1, CreateTeamRequest{Name: "Ledger Cap Team", MaxMembers: &maxMembers})
	require.NoError(t, err)

	// Add admin (user 2) directly and test ledger redaction: service retains caller's UserBalanceAfter and omits others'.
	repo.members[detail.ID][2] = &TeamMember{ID: 20, TeamID: detail.ID, UserID: 2, Role: TeamRoleAdmin, Status: TeamMemberStatusActive}
	_, err = svc.DepositToTeam(ctx, detail.ID, 1, 10, "dep-owner", "")
	require.NoError(t, err)
	_, err = svc.DepositToTeam(ctx, detail.ID, 2, 5, "dep-admin", "")
	require.NoError(t, err)

	ownerLedger, _, err := svc.ListWalletLedger(ctx, detail.ID, 1, pagination.DefaultPagination())
	require.NoError(t, err)
	require.Len(t, ownerLedger, 2)
	for _, entry := range ownerLedger {
		if entry.ActorUserID == 1 {
			require.NotNil(t, entry.UserBalanceAfter)
		} else {
			require.Nil(t, entry.UserBalanceAfter)
		}
	}

	// Reactivation cap: suspend admin (now 1 active: owner), add member 3 (now 2 active = MaxMembers),
	// then reactivating suspended admin 2 must fail with ErrTeamMemberLimitReached; updating active member 3 succeeds.
	susp := TeamMemberStatusSuspended
	_, err = svc.UpdateMember(ctx, detail.ID, 1, 2, UpdateTeamMemberRequest{Status: &susp})
	require.NoError(t, err)
	repo.members[detail.ID][3] = &TeamMember{ID: 21, TeamID: detail.ID, UserID: 3, Role: TeamRoleMember, Status: TeamMemberStatusActive}
	act := TeamMemberStatusActive
	_, err = svc.UpdateMember(ctx, detail.ID, 1, 2, UpdateTeamMemberRequest{Status: &act})
	require.ErrorIs(t, err, ErrTeamMemberLimitReached)
	q := 10.0
	_, err = svc.UpdateMember(ctx, detail.ID, 1, 3, UpdateTeamMemberRequest{Status: &act, QuotaLimit: &q})
	require.NoError(t, err)

	// Calendar dates in team usage summary must not shift backward in negative-offset server timezones.
	origTZ := timezone.Name()
	require.NoError(t, timezone.Init("America/Los_Angeles"))
	t.Cleanup(func() { _ = timezone.Init(origTZ) })
	parsedDate, err := time.Parse("2006-01-02", "2026-11-15")
	require.NoError(t, err)
	summary, err := svc.GetTeamUsageSummary(ctx, detail.ID, 1, parsedDate, parsedDate)
	require.NoError(t, err)
	require.Equal(t, "2026-11-15", summary.StartDate)
	require.Equal(t, "2026-11-15", summary.EndDate)

	// Transient DB error in IsTeamsEnabled must surface ErrServiceUnavailable instead of ErrTeamsDisabled.
	dbErr := errors.New("postgres read timeout")
	errSettingSvc := NewSettingService(&stubTeamSettingRepo{getErr: dbErr}, nil)
	svcWithErrSettings := NewTeamService(repo, nil, nil, errSettingSvc)
	_, err = svcWithErrSettings.ListMyTeams(ctx, 1)
	require.ErrorIs(t, err, ErrServiceUnavailable)

	// TB-06: ListWalletLedger must redact actor identity on admin_adjust entries.
	repo.ledger[detail.ID] = append(repo.ledger[detail.ID], TeamWalletLedgerEntry{
		ID:            999,
		TeamID:        detail.ID,
		ActorUserID:   9999,
		ActorEmail:    "secret-ops-admin@internal.example.com",
		ActorUsername: "secret_ops_admin",
		Action:        TeamWalletActionAdminAdjust,
		Amount:        50,
	})
	ledgerItems, _, err := svc.ListWalletLedger(ctx, detail.ID, 1, pagination.PaginationParams{Page: 1, PageSize: 20})
	require.NoError(t, err)
	var foundAdminAdjust bool
	for _, entry := range ledgerItems {
		if entry.Action == TeamWalletActionAdminAdjust {
			foundAdminAdjust = true
			require.Empty(t, entry.ActorEmail)
			require.Equal(t, "admin", entry.ActorUsername)
		}
	}
	require.True(t, foundAdminAdjust)
}
