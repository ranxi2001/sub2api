package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type GiftInput struct {
	Batch     string  `json:"batch_id"`
	IDs       []int64 `json:"user_ids"`
	Kind      string  `json:"kind"`
	Label     string  `json:"label"`
	Amount    string  `json:"amount"`
	Hours     int     `json:"hours"`
	Permanent bool    `json:"permanent"`
	Confirm   bool    `json:"confirm"`
}
type GiftRow struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	Batch     string     `json:"batch_id,omitempty"`
	Actor     int64      `json:"actor_id,omitempty"`
	Label     string     `json:"label"`
	Kind      string     `json:"kind"`
	Amount    string     `json:"amount"`
	Issued    time.Time  `json:"issued_at"`
	Expires   *time.Time `json:"expires_at"`
	Closed    *time.Time `json:"closed_at"`
	Spent     string     `json:"used"`
	Left      string     `json:"remaining"`
	Reclaimed string     `json:"reclaimed"`
}
type GiftCandidate struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Busy bool   `json:"has_timed"`
}
type GiftPanel struct {
	Now    time.Time       `json:"now"`
	People []GiftCandidate `json:"people,omitempty"`
	Rows   []GiftRow       `json:"rows"`
}
type GiftStore interface {
	GiftRows(context.Context, int64) ([]GiftRow, error)
	GiftCandidates(context.Context) ([]GiftCandidate, error)
	IssueGifts(context.Context, int64, GiftInput) (bool, error)
	DueGifts(context.Context) ([]int64, error)
	CloseGift(context.Context, int64) error
	DirtyGifts(context.Context) ([]int64, error)
	CleanGifts(context.Context, int64, time.Time) error
}

var ErrGiftConflict = errors.New("duplicate activity, user unavailable or unsettled credit")
var ErrBadGift = errors.New("invalid gift request")
var giftMoney = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})(\.[0-9]{1,2})?$`)

func (g *GiftInput) validate() error {
	g.Label = strings.TrimSpace(g.Label)
	_, err := uuid.Parse(g.Batch)
	if err != nil || g.Batch == uuid.Nil.String() || len(g.Batch) != 36 || !g.Confirm || len(g.IDs) == 0 || len(g.IDs) > 500 ||
		(g.Kind != "compensation" && g.Kind != "gift") || g.Label == "" || utf8.RuneCountInString(g.Label) > 100 || strings.IndexFunc(g.Label, unicode.IsControl) >= 0 ||
		!giftMoney.MatchString(g.Amount) || g.Hours < 0 || g.Hours > 87600 || g.Permanent != (g.Hours == 0) {
		return ErrBadGift
	}
	amount, err := decimal.NewFromString(g.Amount)
	if err != nil || !amount.IsPositive() {
		return ErrBadGift
	}
	g.Amount = amount.StringFixed(2)
	sort.Slice(g.IDs, func(i, j int) bool { return g.IDs[i] < g.IDs[j] })
	for i, id := range g.IDs {
		if id <= 0 || i > 0 && id == g.IDs[i-1] {
			return ErrBadGift
		}
	}
	return nil
}
func (s *UserService) GiftPanel(ctx context.Context, uid int64) (*GiftPanel, error) {
	repo, ok := s.userRepo.(GiftStore)
	if !ok || uid < 0 {
		return nil, ErrBadGift
	}
	data := &GiftPanel{}
	var err error
	if uid == 0 {
		data.People, err = repo.GiftCandidates(ctx)
		if err != nil {
			return nil, err
		}
	}
	data.Rows, err = repo.GiftRows(ctx, uid)
	if err != nil {
		return nil, err
	}
	if uid > 0 {
		for i := range data.Rows {
			data.Rows[i].Actor = 0
			data.Rows[i].Batch = ""
		}
	}
	data.Now = time.Now()
	return data, nil
}
func (s *UserService) GrantGifts(ctx context.Context, actor int64, g GiftInput) (bool, error) {
	if actor <= 0 || g.validate() != nil {
		return false, ErrBadGift
	}
	repo, ok := s.userRepo.(GiftStore)
	if !ok {
		return false, ErrBadGift
	}
	replay, err := repo.IssueGifts(ctx, actor, g)
	if err != nil {
		return false, err
	}
	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	refreshGifts(syncCtx, repo, s.billingCache, s.authCacheInvalidator)
	return replay, nil
}

type giftBalanceCache interface {
	InvalidateUserBalance(context.Context, int64) error
}

func refreshGifts(ctx context.Context, r GiftStore, cache giftBalanceCache, auth APIKeyAuthCacheInvalidator) {
	if cache == nil || auth == nil {
		return
	}
	cutoff := time.Now()
	ids, err := r.DirtyGifts(ctx)
	if err != nil {
		slog.Warn("gift cache refresh pending")
		return
	}
	for _, id := range ids {
		if err := cache.InvalidateUserBalance(ctx, id); err != nil {
			continue
		}
		if checked, ok := auth.(interface {
			InvalidateAuthCacheByUserIDChecked(context.Context, int64) error
		}); ok {
			if err := checked.InvalidateAuthCacheByUserIDChecked(ctx, id); err != nil {
				continue
			}
		} else {
			auth.InvalidateAuthCacheByUserID(ctx, id)
		}
		if err := r.CleanGifts(ctx, id, cutoff); err != nil {
			slog.Warn("gift cache ack pending", "user_id", id)
		}
	}
}

// Shares the normal billing worker lifecycle. Catch up overdue rows after restarts.
func (p *UsageRecordWorkerPool) startGifts(ctx context.Context, cache *BillingCacheService, auth APIKeyAuthCacheInvalidator) {
	if cache == nil {
		return
	}
	repo, ok := cache.userRepo.(GiftStore)
	if !ok {
		return
	}
	p.lifecycleWg.Add(1)
	go func() {
		defer p.lifecycleWg.Done()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			tick, cancel := context.WithTimeout(ctx, 12*time.Second)
			ids, err := repo.DueGifts(tick)
			if err != nil && ctx.Err() == nil {
				slog.Warn("gift expiry scan deferred")
			}
			for _, id := range ids {
				if tick.Err() != nil {
					break
				}
				if err := repo.CloseGift(tick, id); err != nil {
					slog.Warn("gift expiry deferred", "gift", id)
				}
			}
			refreshGifts(tick, repo, cache, auth)
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Projection only. No redeemable code or paid recharge entry is created.
func (s *adminServiceImpl) giftHistory(ctx context.Context, uid int64) ([]RedeemCode, error) {
	r, ok := s.userRepo.(GiftStore)
	if !ok {
		return nil, nil
	}
	rows, err := r.GiftRows(ctx, uid)
	if err != nil {
		return nil, err
	}
	var out []RedeemCode
	for _, g := range rows {
		kind := "gift"
		if g.Kind == "compensation" {
			kind = "compensation"
		}
		amount, err := decimal.NewFromString(g.Amount)
		if err != nil {
			return nil, err
		}
		note := g.Label + " · 永久有效"
		if g.Expires != nil {
			if g.Closed != nil {
				note = fmt.Sprintf("%s · 已结算，抵扣 $%s", g.Label, g.Spent)
			} else {
				note = fmt.Sprintf("%s · 剩余 $%s · 到期 %s", g.Label, g.Left, g.Expires.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05"))
			}
		}
		out = append(out, RedeemCode{ID: g.ID, Type: kind, Status: StatusUsed, Value: amount.InexactFloat64(), CreatedAt: g.Issued, UsedAt: &g.Issued, UsedBy: &uid, Notes: note})
		if g.Closed != nil {
			back, err := decimal.NewFromString(g.Reclaimed)
			if err != nil {
				return nil, err
			}
			if back.IsPositive() {
				out = append(out, RedeemCode{ID: g.ID, Type: "gift_expiry", Status: StatusUsed, Value: -back.InexactFloat64(), CreatedAt: *g.Closed, UsedAt: g.Closed, UsedBy: &uid, Notes: g.Label + " · 未用额度到期回收"})
			}
		}
	}
	return out, nil
}
