package routes

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

type ChatFamilies interface {
	WebChatSessionActive(context.Context, int64, string) (bool, error)
	RevokeSessionFamily(context.Context, string) error
}

type ChatStorage struct {
	Redis    *redis.Client
	Families ChatFamilies
}

type chatExtensions struct {
	ChatStorage
	mode                            string
	media                           bool
	editGroup                       int64
	editModel                       string
	mediaKeys                       func(context.Context, int64) ([]service.APIKey, error)
	remember, userHistory, extended bool
	flight                          singleflight.Group
	create                          func(context.Context, int64, service.CreateAPIKeyRequest) (*service.APIKey, error)
}

func chatConfig(stores []ChatStorage) *chatExtensions {
	e := &chatExtensions{
		mode:        "manual",
		media:       os.Getenv("WEB_CHAT_MEDIA_ENABLED") == "true",
		remember:    os.Getenv("WEB_CHAT_REMEMBER_GROUP") == "true",
		userHistory: os.Getenv("WEB_CHAT_HISTORY_SCOPE") == "user",
		extended:    os.Getenv("WEB_CHAT_EXTENDED_SYNC") == "true",
	}
	e.editModel = os.Getenv("WEB_CHAT_IMAGE_EDIT_MODEL")
	switch e.editModel {
	case "":
		e.editModel = editModel
	case editModel, "gpt-image-1", "gpt-image-1.5":
	default:
		e.editModel = ""
	}
	if raw := os.Getenv("WEB_CHAT_IMAGE_EDIT_GROUP"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			id = -1
		}
		e.editGroup = id
	}
	if len(stores) > 0 {
		e.ChatStorage = stores[0]
	}
	if m := os.Getenv("WEB_CHAT_KEY_MODE"); m == "auto" || m == "hybrid" {
		e.mode = m
	}
	return e
}

func (b *chatBridge) identity(uid, key int64) string {
	if b.ext != nil && b.ext.userHistory {
		return fmt.Sprintf("u%d@chat.example.com", uid)
	}
	return fmt.Sprintf("u%d-k%d@chat.example.com", uid, key)
}

func autoName(group int64) string { return fmt.Sprintf("WebChat (Auto) [%d]", group) }

func dedicated(k *service.APIKey, group int64) bool {
	ids := k.ConfiguredGroupIDs()
	return k.GroupID != nil && *k.GroupID == group && k.Name == autoName(group) && len(ids) == 1 && ids[0] == group
}

// A zero ID is a proposal, never accepted by the provider. Discovery is read-only.
func (e *chatExtensions) proposals(p chatPolicy, uid int64, models []string, choices []chatChoice) []chatChoice {
	if e.mode == "manual" {
		return choices
	}
	for _, g := range p.groups {
		probe := service.APIKey{UserID: uid, Key: "proposal", Name: autoName(g.ID), Status: service.StatusActive, GroupID: &g.ID}
		single := p
		single.groups = []service.Group{g}
		for _, candidate := range single.options(&probe, uid, models) {
			candidate.Models = slices.DeleteFunc(candidate.Models, func(model string) bool {
				return slices.ContainsFunc(choices, chatSelection{GroupID: g.ID, Model: model}.matches)
			})
			if len(candidate.Models) > 0 {
				choices = append(choices, candidate)
			}
		}
	}
	return choices
}

type chatSelection struct {
	KeyID    int64    `json:"key_id"`
	GroupID  int64    `json:"group_id"`
	Model    string   `json:"model"`
	Revision string   `json:"revision"`
	Rate     *float64 `json:"rate_multiplier,omitempty"`
}

func (r chatSelection) matches(o chatChoice) bool {
	return o.GroupID == r.GroupID && slices.Contains(o.Models, r.Model) && (r.Rate == nil || *r.Rate == o.Rate)
}

func (b *chatBridge) prepare(ctx context.Context, s chatSession, r chatSelection) (int64, error) {
	if s.key != 0 || b.ext.mode == "manual" {
		return 0, service.ErrGroupNotAllowed
	}
	name := fmt.Sprintf("webchat:create:%d:%d", s.uid, r.GroupID)
	return b.withCreationLock(ctx, name, func(ctx context.Context) (any, error) {
		options, err := b.choices(ctx, s)
		if err != nil {
			return nil, err
		}
		for _, o := range options {
			if !r.matches(o) {
				continue
			}
			if o.KeyID > 0 {
				return o.KeyID, nil
			}
			k, err := b.ext.create(ctx, s.uid, service.CreateAPIKeyRequest{Name: autoName(r.GroupID), GroupID: &r.GroupID})
			if err != nil {
				return nil, err
			}
			if !usableChatKey(k, s.uid) || !dedicated(k, r.GroupID) {
				return nil, service.ErrGroupNotAllowed
			}
			return k.ID, nil
		}
		return nil, service.ErrGroupNotAllowed
	})
}

func (b *chatBridge) withCreationLock(ctx context.Context, name string, fn func(context.Context) (any, error)) (int64, error) {
	v, err, _ := b.ext.flight.Do(name, func() (any, error) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if db := b.ext.Redis; db != nil {
			token := rand.Text()
			for {
				ok, err := db.SetNX(ctx, name, token, 30*time.Second).Result()
				if err != nil {
					return nil, err
				}
				if ok {
					break
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(50 * time.Millisecond):
				}
			}
			defer db.Eval(ctx, "if redis.call('get', KEYS[1]) == ARGV[1] then return redis.call('del', KEYS[1]) end", []string{name}, token)
		}
		return fn(ctx)
	})
	if err != nil {
		return 0, err
	}
	id, ok := v.(int64)
	if !ok {
		return 0, fmt.Errorf("unexpected web chat key ID type %T", v)
	}
	return id, nil
}

func groupMemory(uid int64) string { return fmt.Sprintf("webchat:groups:%d", uid) }

func (b *chatBridge) remembered(ctx context.Context, s chatSession, options []chatChoice) (map[string]int64, error) {
	out := map[string]int64{}
	if b.ext.Redis == nil {
		return nil, fmt.Errorf("web chat group storage unavailable")
	}
	rows, err := b.ext.Redis.HGetAll(ctx, groupMemory(s.uid)).Result()
	if err != nil {
		return nil, err
	}
	for model, value := range rows {
		id, err := strconv.ParseInt(value, 10, 64)
		if err == nil && slices.ContainsFunc(options, chatSelection{GroupID: id, Model: model}.matches) {
			out[model] = id
		}
	}
	return out, nil
}

func (b *chatBridge) confirm(c *gin.Context) {
	s, ok := currentChatSession(c)
	subject, auth := middleware.GetAuthSubjectFromContext(c)
	var r chatSelection
	if !ok || !auth || subject.UserID != s.uid || c.ShouldBindJSON(&r) != nil || r.Revision != s.revision || r.GroupID <= 0 || r.KeyID < 0 || r.Model == "" {
		c.AbortWithStatus(403)
		return
	}
	ctx := c.Request.Context()
	if r.KeyID == 0 {
		id, err := b.prepare(ctx, s, r)
		if response.ErrorFrom(c, err) {
			return
		}
		r.KeyID = id
	}
	// Every caller rechecks its own model and key after the shared creation.
	choices, err := b.choices(ctx, s)
	if err != nil {
		c.AbortWithStatus(503)
		return
	}
	if r.KeyID <= 0 || !slices.ContainsFunc(choices, func(o chatChoice) bool { return o.KeyID == r.KeyID && r.matches(o) }) {
		c.AbortWithStatus(403)
		return
	}
	if b.ext.remember {
		db := b.ext.Redis
		if db == nil || db.HSet(ctx, groupMemory(s.uid), r.Model, r.GroupID).Err() != nil {
			c.AbortWithStatus(503)
			return
		}
	}
	response.Success(c, r)
}
