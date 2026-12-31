package service

import (
	"context"
	"testing"
	"time"
)

type webTestCache struct {
	RefreshTokenCache
	data map[string]*RefreshTokenData
}

func (c webTestCache) GetFamilyTokenHashes(_ context.Context, f string) ([]string, error) {
	return []string{f}, nil
}
func (c webTestCache) GetRefreshToken(_ context.Context, k string) (*RefreshTokenData, error) {
	d := c.data[k]
	if d == nil {
		return nil, ErrRefreshTokenNotFound
	}
	return d, nil
}
func TestWebChatSession(t *testing.T) {
	c := webTestCache{data: map[string]*RefreshTokenData{}}
	s := &AuthService{refreshTokenCache: c}
	for _, f := range []string{"A", "B"} {
		c.data[f] = &RefreshTokenData{UserID: 1, FamilyID: f, ExpiresAt: time.Now().Add(time.Minute)}
	}
	check := func(id int64, device string, want bool) {
		ok, err := s.WebChatSessionActive(context.Background(), id, device)
		if err != nil || ok != want {
			t.Fatal(device, ok, err)
		}
	}
	check(1, "A", true)
	delete(c.data, "A")
	check(1, "A", false)
	check(1, "B", true)
	check(2, "B", false)
	c.data["B"].ExpiresAt = time.Now()
	check(1, "B", false)
}
