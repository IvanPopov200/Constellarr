package apierr

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const (
	maxReasonRunes = 300
	genericReason  = "The download or import failed; its history has the details"
)

var (
	urlPattern  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`)
	pathPattern = regexp.MustCompile(`(^|[\s"'(=])(?:/|~/|[A-Za-z]:\\)[^\s"'():]*`)
)

// Reason renders a stored failure for any client: one line, URLs cut to scheme and host, and absolute paths replaced, falling back to a generic sentence.
func Reason(text string) string {
	text = urlPattern.ReplaceAllStringFunc(text, func(raw string) string {
		if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
			return parsed.Scheme + "://" + parsed.Host
		}
		return "…"
	})
	text = pathPattern.ReplaceAllString(text, "${1}…")
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if runes := []rune(text); len(runes) > maxReasonRunes {
		text = strings.TrimSpace(string(runes[:maxReasonRunes]))
	}
	if !strings.ContainsFunc(text, unicode.IsLetter) {
		return genericReason
	}
	return text
}
