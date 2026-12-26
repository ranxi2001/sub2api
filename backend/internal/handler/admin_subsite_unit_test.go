//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type adminSubsiteRepoStub struct {
	service.SubsiteRepository
	all      bool
	groupIDs []int64
}

func (repo *adminSubsiteRepoStub) Get(context.Context, int64) (*service.Subsite, error) {
	return &service.Subsite{Status: "active"}, nil
}

func (repo *adminSubsiteRepoStub) AuthorizeGroups(_ context.Context, _ int64, all bool, groupIDs []int64) (int64, error) {
	repo.all, repo.groupIDs = all, groupIDs
	return 2, nil
}

func TestAdminSubsiteAuthorizeGroups(t *testing.T) {
	repo := &adminSubsiteRepoStub{}
	admin := NewAdminSubsiteHandler(service.NewSubsiteService(repo, nil))
	router := gin.New()
	router.PUT("/subsites/:id/groups", admin.AuthorizeGroups)
	put := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/subsites/7/groups", strings.NewReader(body)))
		return response
	}
	for _, body := range []string{
		`{}`, `{"group_ids":[]}`, `{"group_ids":[0]}`, `{"all":true,"group_ids":[1]}`,
		`{"all":true,"purchase_multiplier":1}`, `{"group_ids":[1],"sell_multiplier":2}`, `{"all":true}{}`,
	} {
		require.Equal(t, http.StatusBadRequest, put(body).Code, body)
	}
	require.False(t, repo.all)
	require.Nil(t, repo.groupIDs)
	response := put(`{"all":true}`)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), `"added":2`)
	require.True(t, repo.all)
	require.Equal(t, http.StatusOK, put(`{"group_ids":[1,2]}`).Code)
	require.False(t, repo.all)
	require.Equal(t, []int64{1, 2}, repo.groupIDs)
}
