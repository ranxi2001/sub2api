package service

import (
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
)

var videoTaskPublicURL = regexp.MustCompile(`(?i)(?:https?://|data:)[^\s<>"']+`)
var videoTaskPublicToken = regexp.MustCompile(`(?i)\b(?:sk-[a-z0-9_-]{8,}|bearer\s+[^\s]+)`)

// Names and model labels are user-controlled text too. Strip link/credential
// forms before returning them as labels, even though Vue also escapes HTML.
func VideoTaskPublicText(value string) string {
	value = videoTaskPublicURL.ReplaceAllString(value, "[redacted]")
	value = videoTaskPublicToken.ReplaceAllString(value, "[redacted]")
	return logredact.RedactText(strings.ReplaceAll(value, "\x00", ""))
}
