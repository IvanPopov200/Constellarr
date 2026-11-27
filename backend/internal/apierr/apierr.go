package apierr

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// tags are the package prefixes wrapped errors carry for logs; readers do not need them.
var tags = map[string]bool{
	"ai": true, "discovery": true, "downloads": true, "library": true, "movies": true, "music": true,
	"operations": true, "subtitles": true, "torrents": true, "tv": true, "usenet": true,
}

// Message renders err as one readable sentence for API clients. It drops package tags, repeated parts,
// and the text of the generic errors when a more specific reason follows, then capitalises the first letter.
// Errors joined with errors.Join stay on their own lines and are cleaned separately.
func Message(err error, generic ...error) string {
	drop := map[string]bool{}
	for _, sentinel := range generic {
		for _, part := range parts(sentinel.Error()) {
			drop[part] = true
		}
	}
	var lines []string
	for _, line := range strings.Split(err.Error(), "\n") {
		if text := sentence(parts(line), drop); text != "" {
			lines = append(lines, text)
		}
	}
	if len(lines) == 0 {
		return "Something went wrong"
	}
	return strings.Join(lines, "\n")
}

func sentence(all []string, drop map[string]bool) string {
	kept := []string{}
	for _, part := range all {
		if !drop[part] && !slices.Contains(kept, part) {
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 && len(all) > 0 {
		kept = all[:1]
	}
	text := strings.Join(kept, ": ")
	if text == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

func parts(text string) []string {
	found := []string{}
	for _, part := range strings.Split(text, ": ") {
		if part = strings.TrimSpace(part); part != "" && !tags[part] {
			found = append(found, part)
		}
	}
	return found
}
