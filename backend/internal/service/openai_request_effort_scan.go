package service

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"
)

func scanRequestedReasoningEffortFields(body []byte) requestedReasoningEffortScan {
	_, raw := latestResponsesInputEffort(body, nil)
	return scanRequestedFieldsWithInput(body, raw)
}

// The selector sees every nonempty effort in input order. Track the raw
// request even when a trailing unknown update fails the policy predicate.
func upstreamInputEfforts(body []byte) (raw, recognized string) {
	accept := recognizedResponsesEffort("gpt-6.3-astra")
	_, recognized = latestResponsesInputEffort(body, func(value string) bool {
		raw = value
		return accept(value)
	})
	return raw, recognized
}

func (fields requestedReasoningEffortScan) explicit() string {
	if fields.inputEffort != "" {
		return fields.inputEffort
	}
	if fields.topOpenAIEffort != "" {
		return fields.topOpenAIEffort
	}
	return fields.outputConfigEffort
}

type requestedReasoningEffortScan struct {
	bodyModel                 string
	inputEffort               string
	topOpenAIEffort           string
	outputConfigEffort        string
	hasExperimentalPersistent bool
}

func scanRequestedFieldsWithInput(body []byte, inputEffort string) requestedReasoningEffortScan {
	var scan requestedReasoningEffortScan
	if len(body) == 0 {
		return scan
	}
	scan.inputEffort = inputEffort
	needTopScan := bytes.Contains(body[:min(len(body), 512)], []byte("model")) ||
		bytes.Contains(body, []byte("reasoning")) ||
		bytes.Contains(body, []byte("output_config")) ||
		bytes.Contains(body, []byte("model")) ||
		JSONMayEscapePlainASCII(body)
	if !needTopScan {
		return scan
	}
	root := parseRawJSONView(body)
	if !root.IsObject() {
		return scan
	}
	var (
		reasoningEffort    string
		reasoningEffortTop string
		seenModel          bool
		seenReasoning      bool
		seenReasoningTop   bool
		seenOutputConfig   bool
	)
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "model":
			if !seenModel {
				seenModel = true
				scan.bodyModel = strings.Clone(strings.TrimSpace(value.String()))
			}
		case "reasoning":
			if !scan.hasExperimentalPersistent && value.Get("experimental.persistent").IsObject() {
				scan.hasExperimentalPersistent = true
			}
			if !seenReasoning {
				if effort := value.Get("effort"); effort.Exists() {
					seenReasoning = true
					reasoningEffort = strings.TrimSpace(effort.String())
				}
			}
		case "reasoning_effort":
			if !seenReasoningTop {
				seenReasoningTop = true
				reasoningEffortTop = strings.TrimSpace(value.String())
			}
		case "output_config":
			if !seenOutputConfig {
				if effort := value.Get("effort"); effort.Exists() {
					seenOutputConfig = true
					scan.outputConfigEffort = strings.Clone(strings.TrimSpace(effort.String()))
				}
			}
		}
		return true
	})
	if reasoningEffort != "" {
		scan.topOpenAIEffort = strings.Clone(reasoningEffort)
	} else if reasoningEffortTop != "" {
		scan.topOpenAIEffort = strings.Clone(reasoningEffortTop)
	}
	return scan
}

func (scan requestedReasoningEffortScan) canonical(modelCandidates ...string) *string {
	effort, _ := evaluateRequestedReasoningEffort(
		scan.inputEffort, scan.topOpenAIEffort, scan.outputConfigEffort,
		scan.hasExperimentalPersistent, scan.bodyModel, "", modelCandidates...,
	)
	return effort
}

// Standard Base64 contains no underscore. Check each possible start, then
// resume the original search if underscores are frequent.
func hasConfigurationUpdateLiteral(body []byte) bool {
	if len(body) >= largeOpenAIRequestBytes {
		const prefix = len("configuration")
		for range 128 {
			// Searching from prefix makes i the possible start in body.
			// Even a final underscore leaves prefix bytes after advancing.
			i := bytes.IndexByte(body[prefix:], '_')
			if i < 0 {
				return false
			}
			body = body[i:]
			if bytes.HasPrefix(body, []byte(responsesConfigurationUpdate)) {
				return true
			}
			body = body[1:]
		}
	}
	return bytes.Contains(body, []byte(responsesConfigurationUpdate))
}
