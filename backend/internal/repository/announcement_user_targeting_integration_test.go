//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAnnouncementRepo_PersistsUserTargeting(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	repo := NewAnnouncementRepository(client)
	user := mustCreateUser(t, client, &service.User{Email: "announcement-target@test.com"})

	targeting := service.AnnouncementTargeting{AnyOf: []service.AnnouncementConditionGroup{{AllOf: []service.AnnouncementCondition{
		{Type: service.AnnouncementConditionTypeUser, Operator: service.AnnouncementOperatorIn, UserIDs: []int64{user.ID}},
	}}}}
	a := &service.Announcement{
		Title: "使用警告", Content: "请遵守使用条例", Status: service.AnnouncementStatusActive,
		NotifyMode: service.AnnouncementNotifyModePopup, Targeting: targeting,
	}
	require.NoError(t, repo.Create(ctx, a))

	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, targeting, got.Targeting)
	require.True(t, got.Targeting.Matches(user.ID, 0, nil))
	require.False(t, got.Targeting.Matches(user.ID+1, 0, nil))
}

func TestUserRepo_ListWithFilters_UserIDs(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	repo := NewUserRepository(client, integrationDB)

	alice := mustCreateUser(t, client, &service.User{Email: "ids-filter-alice@test.com"})
	bob := mustCreateUser(t, client, &service.User{Email: "ids-filter-bob@test.com"})
	mustCreateUser(t, client, &service.User{Email: "ids-filter-carol@test.com"})
	params := pagination.PaginationParams{Page: 1, PageSize: 50, SortBy: "email", SortOrder: "asc"}

	users, page, err := repo.ListWithFilters(ctx, params,
		service.UserListFilters{Search: "ids-filter-", UserIDs: []int64{bob.ID, alice.ID}})
	require.NoError(t, err)
	require.EqualValues(t, 2, page.Total, "Count 必须与结果集行数一致")
	require.Len(t, users, 2)
	require.Equal(t, alice.ID, users[0].ID)
	require.Equal(t, bob.ID, users[1].ID)

	users, page, err = repo.ListWithFilters(ctx, params, service.UserListFilters{Search: "ids-filter-"})
	require.NoError(t, err)
	require.EqualValues(t, 3, page.Total, "不传 UserIDs 时不按用户过滤")
	require.Len(t, users, 3)
}

func TestAnnouncementRepo_PersistsHeaderVisibility(t *testing.T) {
	ctx := context.Background()
	repo := NewAnnouncementRepository(testEntTx(t).Client())
	a := &service.Announcement{
		Title: "维护通知", Content: "今晚维护", Status: service.AnnouncementStatusActive,
		NotifyMode: service.AnnouncementNotifyModeSilent, ShowInHeader: true,
	}
	require.NoError(t, repo.Create(ctx, a))
	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, got.ShowInHeader)

	got.ShowInHeader = false
	require.NoError(t, repo.Update(ctx, got))
	got, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, got.ShowInHeader)
}

func TestAnnouncementRepo_SubsiteScopeBeforeLimit(t *testing.T) {
	ctx := t.Context()
	repo := NewAnnouncementRepository(testEntTx(t).Client())
	a := &service.Announcement{Title: "Shared", Content: "Maintenance", Status: service.AnnouncementStatusActive,
		NotifyMode: service.AnnouncementNotifyModePopup, Targeting: service.AnnouncementTargeting{IncludeSubsites: true}}
	require.NoError(t, repo.Create(ctx, a))
	id := a.ID
	a.Targeting.IncludeSubsites = false
	for range 200 {
		require.NoError(t, repo.Create(ctx, a))
	}
	rows, err := repo.ListActive(ctx, time.Now(), new(int64(7)))
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	require.Equal(t, id, rows[0].ID)
}

func TestAnnouncementRepo_OwnerScope(t *testing.T) {
	ctx := t.Context()
	client := testEntTx(t).Client()
	repo := NewAnnouncementRepository(client)
	siteA, siteB := int64(1<<33), int64(12)
	create := func(site *int64, shared bool) int64 {
		a := &service.Announcement{
			Title: "Site notice", Content: "Support hours", Status: service.AnnouncementStatusActive,
			NotifyMode: service.AnnouncementNotifyModeSilent,
			Targeting:  service.AnnouncementTargeting{SubsiteID: site, IncludeSubsites: shared},
		}
		require.NoError(t, repo.Create(ctx, a))
		return a.ID
	}
	main, shared := create(nil, false), create(nil, true)
	local, other := create(&siteA, false), create(&siteB, false)
	row, err := client.Announcement.Get(ctx, local)
	require.NoError(t, err)
	require.NotEqual(t, service.AnnouncementStatusActive, row.Status, "legacy readers must not broadcast a local notice")

	for _, tc := range []struct {
		site          *int64
		feed, managed []int64
	}{
		{nil, []int64{shared, main}, []int64{shared, main}},
		{&siteA, []int64{local, shared}, []int64{local}},
		{&siteB, []int64{other, shared}, []int64{other}},
	} {
		items, err := repo.ListActive(ctx, time.Now(), tc.site)
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(items), 2)
		require.Equal(t, tc.feed, []int64{items[0].ID, items[1].ID})
		params := pagination.PaginationParams{Page: 1, PageSize: 10, SortBy: "id", SortOrder: "desc"}
		owned, page, err := repo.List(ctx, params, service.AnnouncementListFilters{
			SubsiteID: tc.site, Status: service.AnnouncementStatusActive, Search: "Site notice",
		})
		require.NoError(t, err)
		require.EqualValues(t, len(tc.managed), page.Total)
		require.Len(t, owned, len(tc.managed))
		for i, item := range owned {
			require.Equal(t, tc.managed[i], item.ID)
			require.Equal(t, service.AnnouncementStatusActive, item.Status)
		}
	}

	a, err := repo.GetByID(ctx, local)
	require.NoError(t, err)
	a.Targeting.SubsiteID = &siteB
	require.ErrorIs(t, repo.Update(ctx, a), service.ErrAnnouncementNotFound)
	require.ErrorIs(t, repo.Delete(ctx, local, &siteB), service.ErrAnnouncementNotFound)
	require.ErrorIs(t, repo.Delete(ctx, shared, &siteA), service.ErrAnnouncementNotFound)
	a.Targeting.SubsiteID = &siteA
	a.Status = service.AnnouncementStatusArchived
	require.NoError(t, repo.Update(ctx, a))
	items, err := repo.ListActive(ctx, time.Now(), &siteA)
	require.NoError(t, err)
	require.Equal(t, shared, items[0].ID)
	require.NoError(t, repo.Delete(ctx, local, &siteA))
	_, err = repo.GetByID(ctx, local)
	require.ErrorIs(t, err, service.ErrAnnouncementNotFound)
}

func TestAnnouncementRepo_LocalReadLifecycle(t *testing.T) {
	ctx := t.Context()
	client := testEntTx(t).Client()
	owner := mustCreateUser(t, client, &service.User{})
	customer := mustCreateUser(t, client, &service.User{})
	_, err := client.ExecContext(ctx, `WITH site AS (
		INSERT INTO subsites(owner_user_id, status, site_name) VALUES ($1, 'active', 'Example') RETURNING id
	) UPDATE users SET subsite_id = site.id FROM site WHERE users.id = $2`, owner.ID, customer.ID)
	require.NoError(t, err)
	users := NewUserRepository(client, integrationDB)
	customer, err = users.GetByID(ctx, customer.ID)
	require.NoError(t, err)
	require.NotNil(t, customer.SubsiteID)
	site := customer.SubsiteID
	reads := NewAnnouncementReadRepository(client)
	svc := service.NewAnnouncementService(NewAnnouncementRepository(client), reads, users, NewUserSubscriptionRepository(client))
	a, err := svc.Create(ctx, &service.CreateAnnouncementInput{
		SubsiteID: site, ActorID: &owner.ID, Title: "Support", Content: "Weekdays",
		Status: service.AnnouncementStatusActive, NotifyMode: service.AnnouncementNotifyModePopup, ShowInHeader: true,
	})
	require.NoError(t, err)
	siteCtx := service.WithSubsiteTenant(ctx, &service.Subsite{ID: *site, Status: "active"})
	items, err := svc.ListForUser(siteCtx, customer.ID, true)
	require.NoError(t, err)
	require.NotEmpty(t, items)
	require.Equal(t, a.ID, items[0].Announcement.ID)
	require.True(t, items[0].Announcement.ShowInHeader)
	require.ErrorIs(t, svc.MarkRead(ctx, owner.ID, a.ID), service.ErrAnnouncementNotFound)
	require.NoError(t, svc.MarkRead(siteCtx, customer.ID, a.ID))
	_, err = svc.Update(ctx, a.ID, &service.UpdateAnnouncementInput{SubsiteID: site, Content: new("Every day")})
	require.NoError(t, err)
	items, err = svc.ListForUser(ctx, customer.ID, true)
	require.NoError(t, err)
	for _, item := range items {
		require.NotEqual(t, a.ID, item.Announcement.ID, "editing preserves read receipts")
	}
	require.NoError(t, svc.Delete(ctx, a.ID, site))
	count, err := reads.CountByAnnouncementID(ctx, a.ID)
	require.NoError(t, err)
	require.Zero(t, count)
}
