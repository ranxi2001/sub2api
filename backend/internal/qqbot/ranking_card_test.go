package qqbot

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRankingCardFont(t *testing.T) {
	require.LessOrEqual(t, len(rankingFontData), 300*1024)
	f, err := rankingFont()
	require.NoError(t, err)
	chars := "今日排行榜（北京时间）暂无上榜账号。邮箱不可用" + rankingTitle("tokens") + rankingTitle("amount") + rankingFooter
	for r := ' '; r <= '~'; r++ {
		chars += string(r)
	}
	for _, r := range chars {
		id, err := f.GlyphIndex(nil, r)
		require.NoError(t, err)
		require.NotZero(t, id, "missing %q", r)
	}
}

func TestRankingCardPNG(t *testing.T) {
	b := rankingSnapshot{date: "2026-10-21"}
	for _, kind := range []string{"tokens", "amount"} {
		for i := 1; i <= rankingTopN; i++ {
			b.entries = append(b.entries, rankingEntry{Rank: i, Kind: kind, Email: "31012357@qq.com"})
		}
	}
	data, err := b.render()
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, 1120, img.Bounds().Dx())
	require.Equal(t, 820, img.Bounds().Dy())
	for _, x := range []int{112, 652} {
		for i := 0; i < 10; i++ {
			baseline := 216 + i*56
			pixels := 0
			for y := baseline - 26; y < baseline; y++ {
				for col := x; col < x+200; col++ {
					r, _, _, _ := img.At(col, y).RGBA()
					if r < 0x8000 {
						pixels++
					}
				}
			}
			require.Positive(t, pixels, "empty email row %d at x=%d", i+1, x)
		}
	}
}

func TestRankingDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, email string
		requests    int
		want        string
	}{
		{"image", "31012357@qq.com", 2, ""},
		{"render", "用户测试邮箱@example.com", 1, "用户测**邮箱@example.com"},
		{"upload", "31012357@qq.com", 2, "310**57@qq.com"},
		{"send", "31012357@qq.com", 3, "310**57@qq.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/token":
					_, _ = w.Write([]byte(`{"access_token":"test-only","expires_in":7200}`))
				case "/v2/groups/group/files":
					var upload struct {
						Data []byte `json:"file_data"`
					}
					if err := json.NewDecoder(r.Body).Decode(&upload); err != nil {
						t.Error(err)
					}
					if _, err := png.Decode(bytes.NewReader(upload.Data)); err != nil {
						t.Error(err)
					}
					if tc.name == "upload" {
						w.WriteHeader(502)
						return
					}
					_, _ = w.Write([]byte(`{"file_info":"card"}`))
				case "/v2/groups/group/messages":
					var body struct {
						Type     int `json:"msg_type"`
						Markdown struct{ Content string }
						Media    struct {
							Info string `json:"file_info"`
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if body.Type == 7 {
						if body.Media.Info != "card" || (tc.name != "image" && tc.name != "send") {
							t.Error("unexpected image")
						}
						if tc.name == "send" {
							w.WriteHeader(502)
							return
						}
					} else if body.Type != 2 || tc.want == "" || !strings.Contains(body.Markdown.Content, "1. `"+tc.want+"`") || strings.ContainsAny(body.Markdown.Content, `\`) {
						t.Errorf("unexpected fallback %q", body.Markdown.Content)
					}
					_, _ = w.Write([]byte(`{"id":"sent"}`))
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer server.Close()
			s := newMatureFixtureService(nil, nil, false, nil)
			s.qqURL, s.tokenURL = server.URL, server.URL+"/token"
			c := expectRepairDelivery(t, s, DefaultConfig(), tc.requests)
			j := Job{TransientReply: true, GroupID: "group", MessageID: "ranking", CreatedAt: time.Now()}
			b := rankingSnapshot{date: "2026-10-21", entries: []rankingEntry{{Kind: "tokens", Rank: 1, Email: tc.email}}}
			require.NoError(t, s.sendRanking(context.Background(), c, j, 1, b))
		})
	}
}
