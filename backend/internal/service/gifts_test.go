//go:build unit

package service

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"testing"
	"time"
)

func TestGiftValidation(t *testing.T) {
	newInput := func() GiftInput {
		return GiftInput{Kind: "gift", Label: " example ", IDs: []int64{3, 2}, Batch: "37b17a37-f134-41fc-b020-57ec87da32ad", Amount: "10.1", Hours: 72, Confirm: true}
	}
	good := newInput()
	if good.validate() != nil || good.Amount != "10.10" || good.Label != "example" || good.IDs[0] != 2 {
		t.Fatal(good)
	}
	for _, x := range []string{"-2", "0", "0.00", "12.345", "1e4", "NaN", "Infinity", "9.", ".50", "100000000"} {
		g := newInput()
		g.Amount = x
		if g.validate() == nil {
			t.Error(x)
		}
	}
	for _, bad := range []func(*GiftInput){
		func(g *GiftInput) { g.Confirm = false }, func(g *GiftInput) { g.Batch = "" }, func(g *GiftInput) { g.IDs = nil }, func(g *GiftInput) { g.IDs = []int64{1, 1} }, func(g *GiftInput) { g.IDs = []int64{0} },
		func(g *GiftInput) { g.Hours = 0 }, func(g *GiftInput) { g.Hours = -1 }, func(g *GiftInput) { g.Permanent = true }, func(g *GiftInput) { g.Label = "  " }, func(g *GiftInput) { g.Kind = "balance" },
	} {
		g := newInput()
		bad(&g)
		if g.validate() == nil {
			t.Error("accepted invalid input", g)
		}
	}
	good.Permanent = true
	good.Hours = 0
	if good.validate() != nil {
		t.Fatal("permanent")
	}
}

type fakeGiftStore struct {
	UserRepository
	GiftStore
	items []GiftRow
}

func (f *fakeGiftStore) GiftRows(ctx context.Context, uid int64) ([]GiftRow, error) {
	return append([]GiftRow(nil), f.items...), nil
}
func TestGiftReadOnlyProjection(t *testing.T) {
	issued := time.Now().Add(-time.Hour)
	closed := time.Now()
	r := &fakeGiftStore{items: []GiftRow{{ID: -2, UserID: 2, Kind: "compensation", Label: "migration", Amount: "100", Spent: "30.1", Reclaimed: "69.90", Issued: issued, Expires: &closed, Closed: &closed, Actor: 1, Batch: "test"}}}
	s := &adminServiceImpl{userRepo: r}
	history, err := s.giftHistory(context.Background(), 2)
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	entries := mergeBalanceHistoryCodes(nil, nil, pagination.PaginationParams{Page: 1, PageSize: 2}, history)
	if entries[0].Type != "gift_expiry" || entries[0].Value != -69.9 || entries[1].Type != "compensation" || entries[1].Value != 100 {
		t.Fatal(entries)
	}
	svc := &UserService{userRepo: r}
	panel, err := svc.GiftPanel(context.Background(), 2)
	if err != nil || panel.Rows[0].Actor != 0 || panel.Rows[0].Batch != "" || len(panel.People) > 0 {
		t.Fatal(panel, err)
	}
}
