package service

import (
	"bytes"
	"strings"
)

// JSON markers are only a negative shortcut for unescaped input. A backslash
// can hide a key or value behind a JSON escape; let the semantic parser decide.
func jsonMayContain(data, marker []byte) bool {
	return bytes.Contains(data, marker) || bytes.IndexByte(data, '\\') >= 0
}

func jsonStringMayContain(data, marker string) bool {
	return strings.Contains(data, marker) || strings.IndexByte(data, '\\') >= 0
}
