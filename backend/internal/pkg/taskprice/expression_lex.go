package taskprice

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	expressionEOF    = "end of expression"
	expressionName   = "identifier"
	expressionNumber = "number"
	expressionString = "string literal"
)

type expressionToken struct {
	kind string
	text string
	at   int
}

// Tokens use byte offsets so diagnostics can identify the offending source span.
type expressionLexer struct {
	source string
	at     int
}

func (l *expressionLexer) next() (expressionToken, error) {
	for l.at < len(l.source) && strings.ContainsRune(" \n\r\t", rune(l.source[l.at])) {
		l.at++
	}
	start := l.at
	if start == len(l.source) {
		return expressionToken{kind: expressionEOF, at: start}, nil
	}
	ch := l.source[start]
	l.at++
	switch {
	case expressionDigit(ch) || (ch == '.' && l.at < len(l.source) && expressionDigit(l.source[l.at])):
		// Start at the first byte so both .5 and 5. have the same scanning rules.
		l.at = start
		l.advanceDigits()
		if l.consume('.') {
			l.advanceDigits()
		}
		if l.consume('e') || l.consume('E') {
			if !l.consume('+') {
				l.consume('-')
			}
			l.advanceDigits()
		}
		return expressionToken{kind: expressionNumber, text: l.source[start:l.at], at: start}, nil
	case expressionNameStart(ch):
		for l.at < len(l.source) && (expressionNameStart(l.source[l.at]) || expressionDigit(l.source[l.at])) {
			l.at++
		}
		return expressionToken{kind: expressionName, text: l.source[start:l.at], at: start}, nil
	case ch == '"':
		return l.quoted(start)
	}

	switch ch {
	case '!', '<', '>', '=':
		l.consume('=')
	case '&', '|':
		if !l.consume(ch) {
			return expressionToken{}, expressionErrorAt(start, "unexpected operator %q", ch)
		}
	case '+', '-', '*', '/', '%', '(', ')', '?', ':', ',':
	default:
		return expressionToken{}, expressionErrorAt(start, "unexpected character %q", ch)
	}
	return expressionToken{kind: l.source[start:l.at], at: start}, nil
}

func (l *expressionLexer) quoted(start int) (expressionToken, error) {
	for l.at < len(l.source) {
		ch := l.source[l.at]
		l.at++
		switch ch {
		case '\\':
			if l.at < len(l.source) {
				l.at++
			}
		case '"':
			var value string
			if err := json.Unmarshal([]byte(l.source[start:l.at]), &value); err != nil {
				return expressionToken{}, expressionErrorAt(start, "invalid string literal")
			}
			return expressionToken{kind: expressionString, text: value, at: start}, nil
		}
	}
	return expressionToken{}, expressionErrorAt(start, "unterminated string literal")
}

func (l *expressionLexer) consume(ch byte) bool {
	if l.at == len(l.source) || l.source[l.at] != ch {
		return false
	}
	l.at++
	return true
}

func (l *expressionLexer) advanceDigits() {
	for l.at < len(l.source) && expressionDigit(l.source[l.at]) {
		l.at++
	}
}

func expressionDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func expressionNameStart(ch byte) bool {
	return ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z'
}

func expressionErrorAt(at int, format string, args ...any) error {
	return fmt.Errorf("price expression at byte %d: %s", at, fmt.Sprintf(format, args...))
}
