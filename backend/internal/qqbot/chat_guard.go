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

	sentences := splitChatSentences(text)
	if len(sentences) == 0 {
		return text
	}

	dropped := make([]bool, len(sentences))
	for i := 1; i < len(sentences); i++ {
		if sentences[i-1].text == sentences[i].text {
			dropped[i] = true
		}
	}
	for i := 0; i < len(sentences); i++ {
		blockLength := repeatedChatBlockLength(sentences, i)
		if blockLength < 2 {
			continue
		}
		for j := i + blockLength; j < len(sentences); j++ {
			if sentences[j].text != sentences[i+(j-i)%blockLength].text {
				break
			}
			dropped[j] = true
		}
	}

	var out strings.Builder
	copied := 0
	for i, sentence := range sentences {
		if !dropped[i] {
			continue
		}
		if copied < sentence.start {
			_, _ = out.WriteString(text[copied:sentence.start])
		}
		copied = sentence.end
	}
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

type chatSentence struct {
	start int
	end   int
	text  string
}

func splitChatSentences(text string) []chatSentence {
	var sentences []chatSentence
	start := 0
	appendSentence := func(end int) {
		sentence := strings.TrimSpace(text[start:end])
		if sentence != "" {
			sentences = append(sentences, chatSentence{start: start, end: end, text: sentence})
		}
		start = end
	}

	punctuated := false
	for i, r := range text {
		switch r {
		case '。', '！', '？', '；':
			punctuated = true
			continue
		case '\n', '\r':
			appendSentence(i)
		default:
			if punctuated {
				appendSentence(i)
			}
		}
		punctuated = false
	}
	appendSentence(len(text))
	return sentences
}

func repeatedChatBlockLength(sentences []chatSentence, start int) int {
	for repeatStart := start + 1; repeatStart+1 < len(sentences); repeatStart++ {
		blockLength := repeatStart - start
		if sentences[start].text != sentences[repeatStart].text ||
			sentences[start+1].text != sentences[repeatStart+1].text {
			continue
		}
		return blockLength
	}
	return 0
}
