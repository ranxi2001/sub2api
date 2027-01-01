package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func normalizeGPT6ResponsesSampling(body []byte, model string) ([]byte, bool, error) {
	if (!openai.IsGPT6SolOrLunaModelSpelling(model) && !openai.IsGPT61SolModelSpelling(model) && openai.GPT62ModelID(model) == "" && openai.GPT63ModelID(model) == "") || gjson.GetBytes(body, "reasoning.effort").String() == "none" || noGPT6SamplingEdits(body) {
		return body, false, nil
	}
	out := body
	changed := false
	for _, key := range []string{"temperature", "top_p", "top_logprobs", "logprobs"} {
		if !gjson.GetBytes(out, key).Exists() {
			continue
		}
		var err error
		out, err = sjson.DeleteBytes(out, key)
		if err != nil {
			return body, false, fmt.Errorf("remove GPT-6 sampling parameter %s: %w", key, err)
		}
		changed = true
	}
	if include := parseRawJSONView(out).Get("include"); include.IsArray() {
		var kept []string
		removed := false
		include.ForEach(func(_, item gjson.Result) bool {
			if item.String() == "message.output_text.logprobs" {
				removed = true
				return true
			}
			kept = append(kept, item.Raw)
			return true
		})
		if removed {
			rewrittenInclude := "[" + strings.Join(kept, ",") + "]"
			edit, ok := newJSONSpanEdit(include, rewrittenInclude)
			if !ok {
				return body, false, fmt.Errorf("remove GPT-6 logprobs include: invalid span")
			}
			next, applied := applyJSONSpanEdits(out, []jsonSpanEdit{edit})
			if !applied {
				return body, false, fmt.Errorf("remove GPT-6 logprobs include: splice failed")
			}
			out = next
			changed = true
		}
	}
	return out, changed, nil
}

// Never treat a hit as an instruction to edit. Even a nested key or a value
// with this spelling sends the request back through the original path.
func noGPT6SamplingEdits(body []byte) bool {
	if len(body) < largeOpenAIRequestBytes {
		return false
	}
	// Bound the extra work on token-dense requests. IndexByte skips long
	// base64 segments without decoding or copying any JSON string.
	rest := body
	for range 8192 {
		i := bytes.IndexByte(rest, '"')
		if i < 0 {
			// Escaped ASCII could spell a key or the logprobs include.
			return !JSONMayEscapePlainASCII(body) && json.Valid(body)
		}
		rest = rest[i+1:]
		if bytes.HasPrefix(rest, []byte(`temperature"`)) ||
			bytes.HasPrefix(rest, []byte(`top_p"`)) ||
			bytes.HasPrefix(rest, []byte(`top_logprobs"`)) ||
			bytes.HasPrefix(rest, []byte(`logprobs"`)) ||
			bytes.HasPrefix(rest, []byte(`message.output_text.logprobs"`)) {
			return false
		}
	}
	return false
}
