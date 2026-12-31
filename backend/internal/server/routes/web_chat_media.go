package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const editModel = "gpt-image-2"
const nanoBananaPro = "nano-banana-pro"

func (b *chatBridge) registerMedia(chat *gin.RouterGroup, keys *service.APIKeyService) {
	if !b.ext.media {
		return
	}
	if keys != nil {
		b.ext.mediaKeys = func(ctx context.Context, uid int64) ([]service.APIKey, error) {
			var all []service.APIKey
			for page := 1; ; page++ {
				rows, result, err := keys.List(ctx, uid, pagination.PaginationParams{Page: page, PageSize: 100, SortBy: "id", SortOrder: "asc"}, service.APIKeyListFilters{Status: service.StatusActive})
				if err != nil {
					return nil, err
				}
				all = append(all, rows...)
				if len(rows) == 0 || int64(page*100) >= result.Total {
					return all, nil
				}
			}
		}
	}
	media := chat.Group("/media/v1", b.provider)
	media.GET("/models", b.media)
	media.GET("/model/info", b.media)
	media.POST("/images/generations", b.media)
	media.POST("/images/edits/check", b.media)
	media.POST("/images/edits", b.media)
}

func mediaName(id int64) string { return fmt.Sprintf("WebChat Media (%d)", id) }
func isMediaKey(k *service.APIKey) bool {
	return k.GroupID != nil && k.Name == mediaName(*k.GroupID) && slices.Equal(k.ConfiguredGroupIDs(), []int64{*k.GroupID})
}

func imageModel(platform, id string) bool {
	if platform == "gemini" {
		return id == nanoBananaPro
	}
	return (platform == "openai" || platform == "composite" || platform == "grok") &&
		(strings.HasPrefix(id, "gpt-image-") || strings.HasPrefix(id, "grok-imagine-image")) &&
		!strings.ContainsAny(id, "*?/ \t\n") && !strings.Contains(strings.ToLower(id), "video")
}

type imageChoice struct {
	GroupID int64
	Rate    float64
	key     int64
}

func (b *chatBridge) imageChoices(ctx context.Context, s chatSession, group int64) (map[string]imageChoice, error) {
	p, err := b.policy(ctx, s.uid)
	if err != nil {
		return nil, err
	}
	var keys []service.APIKey
	// A grant opened from a key row cannot authorize charges on another key.
	if b.ext.mode == "manual" || s.key != 0 {
		if s.key > 0 {
			k, err := b.keys.GetByID(ctx, s.key)
			if err != nil {
				return nil, err
			}
			if k != nil && k.ID == s.key {
				keys = []service.APIKey{*k}
			}
		} else {
			keys, err = b.ext.mediaKeys(ctx, s.uid)
			if err != nil {
				return nil, err
			}
		}
	}
	choices := map[string]imageChoice{}
	for i := range p.groups {
		g := &p.groups[i]
		if !g.IsActive() || !g.AllowImageGeneration || g.CodexCLIOnly || group != 0 && g.ID != group {
			continue
		}
		models, err := p.catalog.WebChatModels(ctx, g)
		if err != nil {
			return nil, err
		}
		for _, id := range models {
			if !imageModel(g.Platform, id) || !g.ModelAllowlist.Allows(id) || service.FirstUserGroupDeniedModel(p.denied[g.ID], []string{id}) != "" {
				continue
			}
			o := imageChoice{GroupID: g.ID, Rate: g.RateMultiplier}
			if b.ext.mode == "manual" || s.key != 0 {
				for j := range keys {
					k := &keys[j]
					if usableChatKey(k, s.uid) && slices.Contains(k.ConfiguredGroupIDs(), g.ID) && (p.multi || k.GroupID != nil && *k.GroupID == g.ID) && service.MapAPIKeyModel(k, id) == id {
						o.key = k.ID
						break
					}
				}
				if o.key == 0 {
					continue
				}
			}
			old, ok := choices[id]
			if !ok || o.Rate < old.Rate || o.Rate == old.Rate && o.GroupID < old.GroupID {
				choices[id] = o
			}
		}
	}
	return choices, nil
}

func (b *chatBridge) imageKey(ctx context.Context, s chatSession, o imageChoice, model string) (*service.APIKey, error) {
	id := o.key
	if b.ext.mode != "manual" && s.key == 0 {
		var err error
		id, err = b.withCreationLock(ctx, fmt.Sprintf("webchat:media:%d:%d", s.uid, o.GroupID), func(ctx context.Context) (any, error) {
			keys, err := b.ext.mediaKeys(ctx, s.uid)
			if err != nil {
				return nil, err
			}
			for i := range keys {
				k := &keys[i]
				if isMediaKey(k) && *k.GroupID == o.GroupID {
					if !usableChatKey(k, s.uid) {
						return nil, service.ErrGroupNotAllowed
					}
					return k.ID, nil
				}
			}
			k, err := b.ext.create(ctx, s.uid, service.CreateAPIKeyRequest{Name: mediaName(o.GroupID), GroupID: &o.GroupID})
			if err != nil {
				return nil, err
			}
			if !usableChatKey(k, s.uid) || !isMediaKey(k) || *k.GroupID != o.GroupID {
				return nil, service.ErrGroupNotAllowed
			}
			return k.ID, nil
		})
		if err != nil {
			return nil, err
		}
	}
	k, err := b.keys.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !usableChatKey(k, s.uid) || k.ID != id || !slices.Contains(k.ConfiguredGroupIDs(), o.GroupID) || service.MapAPIKeyModel(k, model) != model || b.ext.mode != "manual" && s.key == 0 && !isMediaKey(k) {
		return nil, service.ErrGroupNotAllowed
	}
	return k, nil
}

func imageFailure(c *gin.Context, err error) {
	status := infraerrors.Code(err)
	if status != 401 && status != 403 && status != 429 {
		status = 503
	}
	c.AbortWithStatus(status)
}

type imageGeneration struct {
	Model  string   `json:"model"`
	Prompt string   `json:"prompt"`
	Size   string   `json:"size,omitempty"`
	N      int      `json:"n"`
	Format string   `json:"response_format"`
	Group  int64    `json:"group_id,omitempty"`
	Rate   *float64 `json:"rate_multiplier,omitempty"`
}

func validSize(v string) bool {
	return slices.Contains([]string{"auto", "1024x1024", "1024x1536", "1536x1024"}, v)
}

func (b *chatBridge) media(c *gin.Context) {
	s, ok := currentChatSession(c)
	if !ok || !b.ext.media {
		c.AbortWithStatus(403)
		return
	}
	ctx := c.Request.Context()
	c.Header("Cache-Control", "no-store")
	path := strings.TrimPrefix(c.Request.URL.Path, "/api/v1/web-chat/media")
	check := path == "/v1/images/edits/check"
	edit := check || path == "/v1/images/edits"
	var in imageGeneration
	var raw []byte
	content := "application/json"
	if c.Request.Method == "POST" && !check {
		var err error
		raw, err = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<20))
		if err != nil {
			c.AbortWithStatus(413)
			return
		}
		if edit {
			content = c.GetHeader("Content-Type")
			raw, err = checkedEdit(raw, content, b.ext.editModel)
			if err != nil {
				c.AbortWithStatus(400)
				return
			}
		} else {
			in.N = 1
			if json.Unmarshal(raw, &in) != nil || in.Model == "" || strings.TrimSpace(in.Prompt) == "" || in.N != 1 || in.Group < 0 || in.Size != "" && !validSize(in.Size) {
				c.AbortWithStatus(400)
				return
			}
		}
	}
	if edit {
		in.Model = b.ext.editModel
		if in.Model == "" || c.Query("model") != "" && c.Query("model") != in.Model {
			c.AbortWithStatus(403)
			return
		}
	}
	if rawGroup, found := c.GetQuery("group_id"); found {
		id, err := strconv.ParseInt(rawGroup, 10, 64)
		if err != nil || id <= 0 || in.Group != 0 && id != in.Group {
			c.AbortWithStatus(400)
			return
		}
		in.Group = id
	}
	if edit && b.ext.editGroup != 0 {
		if b.ext.editGroup < 0 || in.Group != 0 && in.Group != b.ext.editGroup {
			c.AbortWithStatus(403)
			return
		}
		in.Group = b.ext.editGroup
	}
	choices, err := b.imageChoices(ctx, s, in.Group)
	if err != nil {
		imageFailure(c, err)
		return
	}
	if c.Request.Method == "GET" {
		if in.Group != 0 && len(choices) == 0 {
			c.AbortWithStatus(403)
			return
		}
		data := []gin.H{}
		for _, id := range slices.Sorted(maps.Keys(choices)) {
			o := choices[id]
			if path == "/v1/models" {
				data = append(data, gin.H{"object": "model", "id": id, "group_id": o.GroupID, "rate_multiplier": o.Rate})
			} else {
				endpoints := []string{"/v1/images/generations"}
				if id == b.ext.editModel && (b.ext.editGroup == 0 || o.GroupID == b.ext.editGroup) {
					endpoints = append(endpoints, "/v1/images/edits")
				}
				data = append(data, gin.H{"model_name": id, "model_info": gin.H{"mode": "image_generation", "supported_endpoints": endpoints}})
			}
		}
		c.JSON(200, gin.H{"data": data})
		return
	}
	o, ok := choices[in.Model]
	if !ok || in.Rate != nil && *in.Rate != o.Rate {
		c.AbortWithStatus(403)
		return
	}
	if rate, found := c.GetQuery("rate_multiplier"); found {
		v, err := strconv.ParseFloat(rate, 64)
		if err != nil || v != o.Rate {
			c.AbortWithStatus(403)
			return
		}
	}
	if check {
		c.Header("X-WebChat-Model", in.Model)
		c.Header("X-WebChat-Group", strconv.FormatInt(o.GroupID, 10))
		c.Header("X-WebChat-Rate", strconv.FormatFloat(o.Rate, 'g', -1, 64))
		c.Status(204)
		return
	}
	k, err := b.imageKey(ctx, s, o, in.Model)
	if err != nil {
		imageFailure(c, err)
		return
	}
	b.mu.Lock()
	current, ok := b.grants[s.cookie]
	b.mu.Unlock()
	if !ok || current.revision != s.revision || !s.expiry.After(time.Now()) {
		c.AbortWithStatus(401)
		return
	}
	gemini := in.Model == nanoBananaPro
	if gemini {
		path = "/v1beta/models/nano-banana-pro:generateContent"
		raw, err = json.Marshal(gin.H{"contents": []gin.H{{"role": "user", "parts": []gin.H{{"text": in.Prompt}}}}, "generationConfig": gin.H{"responseModalities": []string{"TEXT", "IMAGE"}}})
	} else if !edit {
		in.Group, in.Rate, in.Format = 0, nil, "b64_json"
		raw, err = json.Marshal(in)
	}
	if err != nil {
		c.AbortWithStatus(500)
		return
	}
	ctx = middleware.WithWebChatGroup(ctx, s.uid, k.ID, o.GroupID)
	req, err := http.NewRequestWithContext(ctx, "POST", path, bytes.NewReader(raw))
	if err != nil {
		c.AbortWithStatus(500)
		return
	}
	req.Host, req.RemoteAddr, req.RequestURI = s.host, c.Request.RemoteAddr, path
	req.Header.Set("Content-Type", content)
	if gemini {
		req.Header.Set("x-goog-api-key", k.Key)
		w := &geminiResponse{header: make(http.Header), status: 200}
		b.gateway.ServeHTTP(w, req)
		if w.overflow {
			c.AbortWithStatus(502)
			return
		}
		if w.status != 200 {
			c.Data(w.status, "application/json", w.body.Bytes())
			return
		}
		geminiImage(c, &w.body)
		return
	}
	req.Header.Set("Authorization", "Bearer "+k.Key)
	b.gateway.ServeHTTP(c.Writer, req)
}

// The in-process Gemini adapter needs a complete non-streaming response.
type geminiResponse struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	overflow bool
}

func (w *geminiResponse) Header() http.Header    { return w.header }
func (w *geminiResponse) WriteHeader(status int) { w.status = status }
func (w *geminiResponse) Flush()                 {}
func (w *geminiResponse) Write(p []byte) (int, error) {
	if w.body.Len()+len(p) > 64<<20 {
		w.overflow = true
		return 0, io.ErrShortWrite
	}
	return w.body.Write(p)
}

func geminiImage(c *gin.Context, body io.Reader) {
	var output struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData struct {
						MimeType string
						Data     string
					}
					Thought bool
				}
			}
		}
	}
	if json.NewDecoder(io.LimitReader(body, 64<<20)).Decode(&output) == nil {
		for _, candidate := range output.Candidates {
			for _, part := range candidate.Content.Parts {
				image := part.InlineData
				if !part.Thought && strings.HasPrefix(image.MimeType, "image/") && image.Data != "" {
					c.JSON(http.StatusOK, map[string]any{"created": time.Now().Unix(), "data": []map[string]string{{"b64_json": image.Data}}})
					return
				}
			}
		}
	}
	c.AbortWithStatus(502)
}

// Preserve every image byte. Append only the required output format before the closing boundary.
func checkedEdit(raw []byte, content, model string) ([]byte, error) {
	req, err := http.NewRequest("POST", "/", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", content)
	reader, err := req.MultipartReader()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	count := 0
	invalid := fmt.Errorf("invalid image edit")
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil || part.Header.Get("Content-Transfer-Encoding") != "" {
			return nil, invalid
		}
		field := part.FormName()
		if field == "image" || field == "image[]" {
			count++
			head, err := io.ReadAll(io.LimitReader(part, 512))
			if err != nil || count > 4 || part.FileName() == "" || len(head) < 16 || !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, http.DetectContentType(head)) {
				return nil, invalid
			}
			continue
		}
		if seen[field] || part.FileName() != "" {
			return nil, invalid
		}
		seen[field] = true
		value, err := io.ReadAll(io.LimitReader(part, 65537))
		if err != nil || len(value) > 65536 {
			return nil, invalid
		}
		v := string(value)
		switch {
		case field == "model" && model != "" && v == model, field == "prompt" && strings.TrimSpace(v) != "", field == "n" && v == "1", field == "size" && validSize(v), field == "response_format" && v == "b64_json":
		default:
			return nil, invalid
		}
	}
	if count == 0 || !seen["model"] || !seen["n"] || !seen["prompt"] {
		return nil, invalid
	}
	if !seen["response_format"] {
		_, params, err := mime.ParseMediaType(content)
		if err != nil {
			return nil, invalid
		}
		boundary := "--" + params["boundary"]
		suffix := boundary + "--\r\n"
		if !bytes.HasSuffix(raw, []byte(suffix)) {
			return nil, invalid
		}
		raw = append(raw[:len(raw)-len(suffix)], []byte(boundary+"\r\nContent-Disposition: form-data; name=\"response_format\"\r\n\r\nb64_json\r\n"+suffix)...)
	}
	return raw, nil
}

func workspaceImagePath(path string) bool {
	switch path {
	case "/api/v1/images/models", "/api/v1/images/generations", "/api/v1/images/chat-edit/preflight", "/api/v1/images/chat-edit":
		return true
	}
	return false
}
