package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/tidwall/gjson"
)

// normalizeOpenAIResponsesLegacyIngress accepts the Chat Completions-shaped
// payloads that a few Responses clients still emit. Native Responses input is
// always authoritative because this path has no separate full-replay attempt.
func normalizeOpenAIResponsesLegacyIngress(body []byte) ([]byte, bool, error) {
	return normalizeOpenAIResponsesLegacyIngressWithConfig(nil, body)
}

func normalizeOpenAIResponsesLegacyIngressWithConfig(cfg *config.Config, body []byte) ([]byte, bool, error) {
	if len(body) == 0 {
		return body, false, nil
	}
	// Native requests can contain large image data URLs. Decode the full object
	// only when a legacy top-level field needs compatibility handling.
	view := parseRawJSONView(body)
	if view.IsObject() && gjson.ValidBytes(body) {
		hasLegacyField := false
		view.ForEach(func(key, _ gjson.Result) bool {
			switch key.Str {
			case "messages", "prompt", "commands":
				hasLegacyField = true
			}
			return !hasLegacyField
		})
		if !hasLegacyField {
			return body, false, nil
		}
	}

	var request map[string]any
	if err := decodeOpenAIJSONUseNumber(body, &request); err != nil {
		return body, false, fmt.Errorf("normalize legacy Responses ingress: %w", err)
	}

	changed := false
	messagesValue, hasMessages := request["messages"]
	if hasMessages {
		messages, messagesAreArray := messagesValue.([]any)
		if messagesAreArray && len(messages) > 0 {
			legacy, err := convertLegacyResponsesMessages(cfg, body, request)
			if err != nil {
				return body, false, err
			}

			input, hasInput := request["input"]
			hasNativeInput := hasInput && input != nil
			if !hasNativeInput {
				request["input"] = legacy.input
				applyLegacyResponsesTopLevelFields(request, legacy)
				delete(request, "previous_response_id")
			}
		}
		// messages is not a Responses field. When native input is present but the
		// two histories are ambiguous, retain input and drop only the legacy alias.
		delete(request, "messages")
		changed = true
	}

	if input, hasLegacyPrompt := openAIResponsesInputWithLegacyPrompt(request); hasLegacyPrompt {
		request["input"] = input
		delete(request, "prompt")
		changed = true
	}
	if _, hasCommands := request["commands"]; hasCommands {
		delete(request, "commands")
		changed = true
	}

	if !changed {
		return body, false, nil
	}
	normalized, err := marshalOpenAIUpstreamJSON(request)
	if err != nil {
		return body, false, fmt.Errorf("serialize legacy Responses ingress: %w", err)
	}
	return normalized, true, nil
}

// Both ordinary Codex requests and verified OAuth replays use this projection.
func convertCodexLegacyFunctionControls(body map[string]any) bool {
	functions, hasFunctions := body["functions"]
	call, hasCall := body["function_call"]
	if hasFunctions {
		if declarations, ok := functions.([]any); ok {
			tools := make([]any, 0, len(declarations))
			for _, declaration := range declarations {
				tools = append(tools, map[string]any{"type": "function", "function": declaration})
			}
			body["tools"] = tools
		}
		delete(body, "functions")
	}
	if hasCall {
		switch choice := call.(type) {
		case string:
			body["tool_choice"] = choice
		case map[string]any:
			if name, ok := choice["name"].(string); ok && strings.TrimSpace(name) != "" {
				body["tool_choice"] = map[string]any{"type": "function", "name": name}
			}
		}
		delete(body, "function_call")
	}
	return hasFunctions || hasCall
}

type convertedLegacyResponsesMessages struct {
	input              any
	instructions       string
	maxOutputTokens    *int
	temperature        *float64
	topP               *float64
	tools              any
	reasoning          any
	toolChoice         any
	serviceTier        string
	hasChatToolChoice  bool
	hasReasoningEffort bool
}

func convertLegacyResponsesMessages(cfg *config.Config, body []byte, request map[string]any) (convertedLegacyResponsesMessages, error) {
	var converted convertedLegacyResponsesMessages
	var wire struct {
		apicompat.ChatCompletionsRequest
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return converted, fmt.Errorf("normalize legacy Responses messages: %w", err)
	}
	// Only wrapped functions belong to the Chat converter. Responses-native
	// declarations can have arbitrary fields or use the string shorthand.
	chatRequest := &wire.ChatCompletionsRequest
	var functionIndexes []int
	for i, raw := range wire.Tools {
		tool := gjson.ParseBytes(raw)
		if tool.Get("type").Str != "function" || !tool.Get("function").Exists() {
			continue
		}
		var declaration apicompat.ChatTool
		if err := json.Unmarshal(raw, &declaration); err != nil {
			return converted, fmt.Errorf("normalize legacy Responses tools[%d]: %w", i, err)
		}
		if declaration.Type == "function" && declaration.Function != nil {
			chatRequest.Tools = append(chatRequest.Tools, declaration)
			functionIndexes = append(functionIndexes, i)
		}
	}
	responsesRequest, err := chatCompletionsToResponses(cfg, chatRequest)
	if err == nil {
		err = apicompat.PreserveChatToolFileIDs(chatRequest, responsesRequest, false)
	}
	if err != nil {
		return converted, fmt.Errorf("normalize legacy Responses messages: %w", err)
	}
	if len(responsesRequest.Input) == 0 {
		return converted, fmt.Errorf("normalize legacy Responses messages: empty input")
	}
	if err := json.Unmarshal(responsesRequest.Input, &converted.input); err != nil {
		return converted, fmt.Errorf("decode normalized legacy Responses input: %w", err)
	}

	converted.instructions = strings.TrimSpace(responsesRequest.Instructions)
	converted.maxOutputTokens = responsesRequest.MaxOutputTokens
	converted.temperature = responsesRequest.Temperature
	converted.topP = responsesRequest.TopP
	converted.serviceTier = strings.TrimSpace(responsesRequest.ServiceTier)
	converted.hasReasoningEffort = strings.TrimSpace(chatRequest.ReasoningEffort) != ""
	if responsesRequest.Reasoning != nil {
		converted.reasoning = responsesRequest.Reasoning
	}

	if len(responsesRequest.Tools) > 0 {
		tools := make([]any, len(wire.Tools), len(wire.Tools)+len(chatRequest.Functions))
		for i, raw := range wire.Tools {
			tools[i] = raw
		}
		for i, index := range functionIndexes {
			tools[index] = responsesRequest.Tools[i]
		}
		// The converter appends declarations from legacy functions[] last.
		for _, function := range responsesRequest.Tools[len(functionIndexes):] {
			tools = append(tools, function)
		}
		converted.tools = tools
	}
	converted.hasChatToolChoice = hasChatStyleToolChoice(request) || request["function_call"] != nil
	if converted.hasChatToolChoice && len(responsesRequest.ToolChoice) > 0 {
		choice, err := normalizeLegacyResponsesToolChoice(responsesRequest.ToolChoice)
		if err != nil {
			return converted, err
		}
		converted.toolChoice = choice
	}
	return converted, nil
}

func hasChatStyleToolChoice(request map[string]any) bool {
	choice, _ := request["tool_choice"].(map[string]any)
	_, ok := choice["function"].(map[string]any)
	return ok
}

func normalizeLegacyResponsesToolChoice(raw json.RawMessage) (any, error) {
	var choice any
	if err := json.Unmarshal(raw, &choice); err != nil {
		return nil, fmt.Errorf("normalize legacy Responses tool_choice: %w", err)
	}
	object, ok := choice.(map[string]any)
	if !ok || strings.TrimSpace(firstNonEmptyString(object["type"])) != "function" {
		return choice, nil
	}
	function, ok := object["function"].(map[string]any)
	if !ok {
		return choice, nil
	}
	name := strings.TrimSpace(firstNonEmptyString(function["name"]))
	if name == "" {
		return choice, nil
	}
	return map[string]any{"type": "function", "name": name}, nil
}

func applyLegacyResponsesTopLevelFields(request map[string]any, legacy convertedLegacyResponsesMessages) {
	if legacy.instructions != "" && strings.TrimSpace(firstNonEmptyString(request["instructions"])) == "" {
		request["instructions"] = legacy.instructions
	}
	if legacy.maxOutputTokens != nil {
		request["max_output_tokens"] = *legacy.maxOutputTokens
	}
	if legacy.temperature != nil {
		request["temperature"] = *legacy.temperature
	}
	if legacy.topP != nil {
		request["top_p"] = *legacy.topP
	}
	if legacy.tools != nil {
		request["tools"] = legacy.tools
	}
	if legacy.hasReasoningEffort && legacy.reasoning != nil {
		request["reasoning"] = legacy.reasoning
	}
	if legacy.hasChatToolChoice && legacy.toolChoice != nil {
		request["tool_choice"] = legacy.toolChoice
	}
	if legacy.serviceTier != "" {
		request["service_tier"] = legacy.serviceTier
	}
	for _, key := range []string{"max_tokens", "max_completion_tokens", "reasoning_effort", "functions", "function_call"} {
		delete(request, key)
	}
}
