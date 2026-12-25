package service

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/tidwall/gjson"
)

// Only fixed outcomes and aggregate sizes are exposed to the request logger.
type ResponsesHistoryImageReport struct {
	Outcome                         string
	Before, After, Reduced, Omitted int
}

// Limit peak decode memory across all users. Never queue large request bodies.
var responsesHistoryWorkers = make(chan struct{}, 2)

const (
	maxHistoryFields  = 256
	maxHistoryInputs  = 32768
	maxHistoryImages  = 1024
	maxHistoryDecodes = 32
)

// A signed entity, a restored continuation or a provider-specific checkpoint
// must not acquire new bytes. The original body is also used for session identity.
func historyImageRewriteAllowed(req *http.Request, root gjson.Result) bool {
	if req == nil || len(req.Trailer) != 0 || !root.IsObject() ||
		HasRecoveredContextPrivacy(req.Context()) ||
		strings.HasPrefix(req.Header.Get("Authorization"), "AWS4-") {
		return false
	}
	for key := range req.Header {
		switch strings.ToLower(key) {
		case "signature", "signature-input", "digest", "content-digest", "repr-digest", "content-md5", "x-amz-content-sha256":
			return false
		}
	}
	for _, field := range []string{"previous_response_id", "conversation", "conversation_id"} {
		if value := root.Get(field); value.Type != gjson.Null {
			return false
		}
	}
	return true
}

type historyImageCandidate struct {
	url, part gjson.Result
}

// Collect only complete function/custom tool pairs. Calls outstanding at the
// same time form a batch, even when results arrive out of order. Protect the
// whole newest image-bearing batch, including tiny or unsupported images.
func historyImageCandidates(ctx context.Context, root gjson.Result) []historyImageCandidate {
	if hasDuplicateOrExcessJSONObjectKeys(root, maxHistoryFields) {
		return nil
	}
	input := root.Get("input")
	if !input.IsArray() {
		return nil
	}
	var images []historyImageCandidate
	var batchStart, protected, items, parts int
	pending := make(map[string]string)
	seen := make(map[string]bool)
	valid := true
	input.ForEach(func(_, item gjson.Result) bool {
		items++
		if items > maxHistoryInputs || ctx.Err() != nil || !item.IsObject() || hasDuplicateOrExcessJSONObjectKeys(item, maxHistoryFields) {
			valid = false
			return false
		}
		kind := item.Get("type").Str
		switch kind {
		case "item_reference", "compaction_trigger":
			valid = false
			return false
		case "function_call", "custom_tool_call", "function_call_output", "custom_tool_call_output":
		default:
			return true
		}
		// A standalone agent text input is not a result or a call anchor.
		if isStandaloneResponseInput(item) {
			return true
		}
		id := item.Get("call_id").Str
		status := item.Get("status")
		if item.Get("role").Exists() || item.Get("encrypted_content").Exists() ||
			strings.TrimSpace(id) == "" || (status.Exists() && status.Str != "completed") {
			valid = false
			return false
		}
		if !strings.HasSuffix(kind, "_output") {
			if seen[id] {
				valid = false
				return false
			}
			if len(pending) == 0 {
				batchStart = len(images)
			}
			seen[id] = true
			pending[id] = kind + "_output"
			return true
		}
		if pending[id] != kind {
			valid = false
			return false
		}
		delete(pending, id)
		out := item.Get("output")
		if !out.IsArray() {
			return true
		}
		out.ForEach(func(_, part gjson.Result) bool {
			parts++
			if parts > maxHistoryInputs || ctx.Err() != nil || !part.IsObject() {
				valid = false
				return false
			}
			if part.Get("type").Str != "input_image" {
				return true
			}
			protected = batchStart
			// GJSON unescapes strings on access. Do not keep a second copy
			// of an escaped data URL outside the request memory budget.
			if strings.Contains(part.Raw, `\`) {
				return true
			}
			if hasDuplicateOrExcessJSONObjectKeys(part, maxHistoryFields) {
				valid = false
				return false
			}
			url := part.Get("image_url")
			if url.Type == gjson.String && historyInlineImageCandidate(url.Str) &&
				!part.Get("file_id").Exists() && !part.Get("encrypted_content").Exists() {
				if len(images) >= maxHistoryImages {
					valid = false
					return false
				}
				images = append(images, historyImageCandidate{url: url, part: part})
			}
			return true
		})
		return valid
	})
	if !valid || len(pending) != 0 {
		return nil
	}
	return images[:protected]
}

func historyInlineImageCandidate(data string) bool {
	header, payload, ok := strings.Cut(data, ",")
	return ok && len(payload) > 0 && len(payload) <= (historyImageMaxBytes/3)*4 &&
		(strings.EqualFold(header, "data:image/png;base64") || strings.EqualFold(header, "data:image/jpeg;base64"))
}

// AllowsResponsesHistoryImageRewrite is checked on the candidate snapshot and
// again on each selected account, which may be newer or a neutral gateway.
func (a *Account) AllowsResponsesHistoryImageRewrite(platform string) bool {
	if a == nil || a.Platform != platform || a.IsGateway() || a.IsExcelBPSEnabled() || a.IsOpenAIPassthroughEnabled() {
		return false
	}
	return platform == PlatformOpenAI || (platform == PlatformDeepseek && a.Type == AccountTypeAPIKey && a.UsesNativeCNResponses())
}

// PrepareResponsesHistoryImages runs once before the canonical forward body,
// recovery digests and retry copies are frozen. The caller has validated JSON.
// No source bytes are edited in place. A failed reduction is never retried by
// sending the original oversized input to another account.
func (s *OpenAIGatewayService) PrepareResponsesHistoryImages(req *http.Request, key *APIKey, body []byte, policy config.ResponsesHistoryImagesConfig) ([]byte, ResponsesHistoryImageReport, error) {
	n := len(body)
	report := ResponsesHistoryImageReport{Before: n, After: n}
	if key == nil || !policy.AppliesToAPIKey(key.ID) || n < policy.WarnMiB<<20 {
		return body, report, nil
	}
	platform := PlatformOpenAI
	if key.Group != nil {
		platform = key.Group.Platform
		if platform != PlatformOpenAI && (platform != PlatformDeepseek || !policy.EnableDeepSeek) {
			return body, report, nil
		}
	}
	report.Outcome = "warn"
	if policy.Mode != config.ResponsesHistoryImagesModeCompact || n < policy.CompactMiB<<20 {
		return body, report, nil
	}
	unchanged := func(outcome string) ([]byte, ResponsesHistoryImageReport, error) {
		if n > policy.MaxMiB<<20 {
			report.Outcome = "too_large"
			return nil, report, nil
		}
		report.Outcome = outcome
		return body, report, nil
	}
	root := parseRawJSONView(body)
	if !historyImageRewriteAllowed(req, root) {
		return unchanged("protected")
	}
	ctx := req.Context()
	if err := ctx.Err(); err != nil {
		return nil, report, err
	}
	// BPS maintains its own image-history prefix digests. Never compact a
	// mixed group where one selection could consume such a checkpoint.
	model := root.Get("model").Str
	selectionCtx := WithGatewayOpenAISelection(ctx, model, model)
	accounts, err := s.listSchedulableAccounts(selectionCtx, key.GroupID, platform)
	if err != nil {
		// A failed account precheck is an internal error, not a client
		// fault: forward the body unchanged unless it exceeds the cap.
		return unchanged("error_skipped")
	}
	for i := range accounts {
		if !accounts[i].AllowsResponsesHistoryImageRewrite(platform) {
			return unchanged("route_skipped")
		}
	}
	return compactResponsesHistoryImages(ctx, root, body, policy, report)
}

// skipResponsesHistoryOnInternalError degrades an internal failure (memory
// reservation) to forwarding the original body unchanged. Only a body that
// itself exceeds the policy cap stays rejected.
func skipResponsesHistoryOnInternalError(body []byte, limit int, report ResponsesHistoryImageReport) ([]byte, ResponsesHistoryImageReport, error) {
	if len(body) > limit {
		report.Outcome = "too_large"
		return nil, report, nil
	}
	report.Outcome = "error_skipped"
	return body, report, nil
}

func compactResponsesHistoryImages(ctx context.Context, root gjson.Result, body []byte, policy config.ResponsesHistoryImagesConfig, report ResponsesHistoryImageReport) ([]byte, ResponsesHistoryImageReport, error) {
	limit := policy.MaxMiB << 20
	report.Outcome = "unchanged"
	candidates := historyImageCandidates(ctx, root)
	if err := ctx.Err(); err != nil {
		return nil, report, err
	}
	if len(candidates) == 0 {
		if len(body) > limit {
			report.Outcome = "too_large"
			return nil, report, nil
		}
		return body, report, nil
	}
	select {
	case responsesHistoryWorkers <- struct{}{}:
		defer func() { <-responsesHistoryWorkers }()
	default:
		report.Outcome = "busy"
		if len(body) > limit {
			return nil, report, httputil.ErrRequestBodyMemoryBudget
		}
		return body, report, nil
	}
	// Prefer the biggest savings. Break ties by age, and preserve wire order
	// when applying edits. Bound work for long runs of tiny screenshots.
	slices.SortStableFunc(candidates, func(a, b historyImageCandidate) int { return len(b.url.Raw) - len(a.url.Raw) })
	var decoder historyImageDecoder
	var edits []jsonSpanEdit
	editCtx, release := httputil.WithRequestBodyMemoryScope(ctx)
	defer release()
	size := len(body)
	for _, candidate := range candidates[:min(len(candidates), maxHistoryDecodes)] {
		url := candidate.url
		if ctx.Err() != nil || size < policy.CompactMiB<<20 {
			break
		}
		thumb, ok := decoder.thumbnail(ctx, url.Str)
		if decoder.err != nil {
			return nil, report, decoder.err
		}
		if !ok {
			continue
		}
		if err := httputil.ReserveRequestBodyMemory(editCtx, int64(len(thumb)+2)); err != nil {
			return skipResponsesHistoryOnInternalError(body, limit, report)
		}
		// The codec only emits a fixed MIME header and standard base64.
		edit, ok := newJSONSpanEdit(url, `"`+thumb+`"`)
		if !ok || len(edit.replacement) >= len(url.Raw) {
			continue
		}
		size -= len(url.Raw) - len(edit.replacement)
		edits = append(edits, edit)
	}
	if err := ctx.Err(); err != nil {
		return nil, report, err
	}
	omitted := 0
	if size > limit && policy.OmitOldImages {
		edits, size, omitted = omitOldHistoryImages(candidates, edits, size, limit)
		if err := ctx.Err(); err != nil {
			return nil, report, err
		}
	}
	if size > limit {
		report.Outcome = "too_large"
		return nil, report, nil
	}
	if len(edits) == 0 {
		return body, report, nil
	}
	if err := httputil.ReserveRequestBodyMemory(ctx, int64(size)); err != nil {
		return skipResponsesHistoryOnInternalError(body, limit, report)
	}
	out, ok := applyJSONSpanEdits(body, edits)
	if !ok {
		httputil.ReleaseRequestBodyMemory(ctx, int64(size))
		if len(body) > limit {
			report.Outcome = "too_large"
			return nil, report, nil
		}
		return body, report, nil
	}
	report.Outcome = "compacted"
	if omitted > 0 {
		report.Outcome = "omitted"
	}
	report.Reduced = len(edits) - omitted
	report.Omitted = omitted
	report.After = len(out)
	return out, report, nil
}

// Omission is a separate opt-in after thumbnailing. Replace whole image parts
// in wire order, superseding any pending thumbnail for the same part. Apply all
// edits together so we never allocate a second intermediate request body.
func omitOldHistoryImages(candidates []historyImageCandidate, edits []jsonSpanEdit, size, limit int) ([]jsonSpanEdit, int, int) {
	const marker = `{"type":"input_text","text":"[Older tool image omitted to fit the request size limit.]"}`
	byURL := make(map[int]int, len(edits))
	for i, edit := range edits {
		byURL[edit.start] = i
	}
	slices.SortFunc(candidates, func(a, b historyImageCandidate) int { return a.part.Index - b.part.Index })
	omitted := 0
	for _, candidate := range candidates {
		if size <= limit {
			break
		}
		// A URL-only edit can preserve extensions. Replacing the entire part
		// must not discard text, signatures or unknown provider fields.
		safe := true
		candidate.part.ForEach(func(k, v gjson.Result) bool {
			switch k.Str {
			case "type", "image_url":
			case "detail":
				safe = v.Type == gjson.String
			default:
				safe = false
			}
			return safe
		})
		if !safe {
			continue
		}
		edit, ok := newJSONSpanEdit(candidate.part, marker)
		if !ok {
			continue
		}
		saved := len(candidate.part.Raw) - len(marker)
		idx, exists := byURL[candidate.url.Index]
		if exists {
			saved -= len(candidate.url.Raw) - len(edits[idx].replacement)
		}
		if saved <= 0 {
			continue
		}
		if exists {
			edits[idx] = edit
		} else {
			edits = append(edits, edit)
		}
		size -= saved
		omitted++
	}
	return edits, size, omitted
}
