package qqbot

import (
	"regexp"
	"slices"
	"strings"
)

const chatBehaviorInstructions = `你就是小T本人。遇到不知道的站务问题，坦诚说明不清楚，建议对方直接问群主或站长。绝不能建议用户 @小T、@机器人 或 @你自己 来提问。回答时不要重复同一句话。`

// Both direct and autonomous turns keep built-in rules after the operator
// prompt and before reference data, even with history and knowledge disabled.
func withChatInstructions(messages []Message, knowledge SiteKnowledgeConfig, question string) []Message {
	boundary := 0
	for boundary < len(messages) && (messages[boundary].Role == "system" || messages[boundary].Role == "developer") {
		boundary++
	}
	instructions := []Message{{Role: "system", Content: chatBehaviorInstructions}}
	if message, ok := siteKnowledgeMessageForQuestion(knowledge, question); ok {
		instructions = append(instructions, message)
	}
	return slices.Insert(messages, boundary, instructions...)
}

// Run once on the complete reply. A chunk may start in the middle of code.
func formatReplyText(kind, text string) string {
	text = normalizeReplyLineBreaks(text)
	if kind != "chat" && kind != "ambient_chat" {
		return text
	}
	return dedupeChatSentences(text)
}

// Leave structured replies intact, including indented code and list continuations.
var structuredChatReply = regexp.MustCompile("(?m)`|~~~|^(?:\\t| {4}|[ \\t]*(?:[>•●]|[-+*]\\s|[0-9]+[.)、]|[一二三四五六七八九十]+、))")

func dedupeChatSentences(text string) string {
	if structuredChatReply.MatchString(text) {
		return text
	}
	var out strings.Builder
	var previous string
	// Keep byte offsets into the original so whitespace and punctuation on
	// untouched sentences never need to be reconstructed.
	start, copied := 0, 0
	consume := func(end int) {
		raw := text[start:end]
		sentence := strings.TrimSpace(raw)
		if sentence == "" {
			return
		}
		if previous == sentence {
			_, _ = out.WriteString(text[copied:start])
			copied = end
		} else {
			previous = sentence
		}
		start = end
	}
	// A run like “？！” belongs to one sentence. Split only when the
	// next rune is known, so emphatic punctuation stays byte-for-byte intact.
	punctuated := false
	for i, r := range text {
		switch r {
		case '。', '！', '？', '；':
			punctuated = true
			continue
		case '\n', '\r':
			consume(i)
		default:
			if punctuated {
				consume(i)
			}
		}
		punctuated = false
	}
	consume(len(text))
	if copied == 0 {
		return text
	}
	_, _ = out.WriteString(text[copied:])
	result := out.String()
	if strings.TrimSpace(result) == "" {
		return text
	}
	return result
}
