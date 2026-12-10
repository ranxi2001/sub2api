package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

var videoTaskResolution = regexp.MustCompile(`^(?:[1-9][0-9]{1,4}x[1-9][0-9]{1,4}|[1-9][0-9]{2,3}p|4k)$`)

type VideoTaskOutput struct {
	ID           string `json:"id"`
	Availability string `json:"availability"`
	SourceURL    string `json:"-"`
	ContentProxy bool   `json:"-"`
}

type VideoTaskReceipt struct {
	Status          string            `json:"status"`
	Outputs         []VideoTaskOutput `json:"outputs"`
	OutputCount     *int              `json:"output_count"`
	Resolution      *string           `json:"resolution"`
	DurationSeconds *float64          `json:"duration_seconds"`
}

func VideoTaskTerminal(status string) bool {
	return status == "completed" || status == "failed" || status == "cancelled"
}

// ParseVideoTaskReceipt reads only known protocol fields. Source locations live
// for this request only; they are never JSON fields or persisted metadata.
func ParseVideoTaskReceipt(task *VideoTask, endpoint GrokMediaEndpoint, raw []byte) (*VideoTaskReceipt, error) {
	invalid := errors.New("invalid video task receipt")
	if !gjson.ValidBytes(raw) || !gjson.ParseBytes(raw).IsObject() {
		return nil, invalid
	}
	for _, field := range []string{"id", "task_id", "request_id"} {
		if id := gjson.GetBytes(raw, field).String(); id != "" && id != task.TaskID &&
			id != strings.TrimPrefix(strings.TrimPrefix(task.TaskID, "seedance:"), "minimax-h3:") {
			return nil, invalid
		}
	}
	r := &VideoTaskReceipt{Status: "unknown", Outputs: []VideoTaskOutput{}}
	switch strings.ToLower(gjson.GetBytes(raw, "status").String()) {
	case "pending", "queued", "submitted":
		r.Status = "queued"
	case "running", "processing", "in_progress":
		r.Status = "in_progress"
	case "completed", "done", "succeeded":
		r.Status = "completed"
	case "failed", "error":
		r.Status = "failed"
	case "canceled", "cancelled":
		r.Status = "cancelled"
	}
	if r.Status != "completed" {
		return r, nil
	}
	for _, field := range []string{"video.duration", "duration", "seconds"} {
		v := gjson.GetBytes(raw, field)
		if value := v.Float(); v.Exists() && value > 0 && value <= 86400 {
			r.DurationSeconds = &value
			break
		}
	}
	// Billed seconds (e.g. Wan reference input + output) are NOT video duration.
	for _, field := range []string{"size", "resolution", "video.resolution"} {
		value := gjson.GetBytes(raw, field).String()
		if videoTaskResolution.MatchString(value) {
			r.Resolution = &value
			break
		}
	}
	var sources []string
	for _, field := range []string{"data", "videos", "outputs"} {
		array := gjson.GetBytes(raw, field)
		if !array.IsArray() {
			continue
		}
		if len(array.Array()) > 16 {
			return nil, invalid
		}
		for _, item := range array.Array() {
			source := item.Get("url").String()
			if source == "" {
				source = item.Get("video_url").String()
			}
			if source != "" {
				sources = append(sources, source)
			}
		}
		if len(sources) > 0 {
			break
		}
	}
	if len(sources) == 0 {
		for _, field := range []string{"video.url", "content.video_url", "metadata.url", "video_url", "url"} {
			if source := gjson.GetBytes(raw, field).String(); source != "" {
				sources = append(sources, source)
				break
			}
		}
	}
	for i, source := range sources {
		u, err := url.Parse(source)
		if err != nil || u.User != nil {
			return nil, invalid
		}
		proxy := isGrokMediaVideoContentURL(source, task.TaskID) ||
			isGrokMediaVideoContentURL(source, strings.TrimPrefix(strings.TrimPrefix(task.TaskID, "seedance:"), "minimax-h3:"))
		// The legacy content proxy has no per-output selector. Never pretend
		// several entries referring to that one endpoint are distinct videos.
		if proxy && len(sources) > 1 {
			return nil, invalid
		}
		if !proxy && (u.Scheme != "https" || u.Hostname() == "") {
			return nil, invalid
		}
		query := u.Query()
		for key := range query {
			lower := strings.ToLower(key)
			if strings.HasPrefix(lower, "x-amz-") || strings.HasPrefix(lower, "x-goog-") {
				query.Del(key)
				continue
			}
			switch lower {
			case "sig", "signature", "token", "expires", "policy", "key-pair-id":
				query.Del(key)
			}
		}
		identity := fmt.Sprintf("%s:%d:%s:%s:%s", task.ID, i, u.Hostname(), u.EscapedPath(), query.Encode())
		sum := sha256.Sum256([]byte(identity))
		r.Outputs = append(r.Outputs, VideoTaskOutput{ID: hex.EncodeToString(sum[:12]), Availability: "unverified", SourceURL: source, ContentProxy: proxy})
	}
	if len(r.Outputs) > 0 {
		count := len(r.Outputs)
		r.OutputCount = &count
	} else if endpoint == OpenAIVideoEndpointStatus || endpoint == MiniMaxH3EndpointStatus {
		// An advertised content endpoint is only a candidate, not a proven file.
		r.Outputs = append(r.Outputs, VideoTaskOutput{ID: "content", Availability: "unverified", ContentProxy: true})
	}
	return r, nil
}
