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
	"subtitles": true, "torrents": true, "tv": true, "usenet": true,
}

// Message renders err as one readable sentence for API clients. It drops package tags, repeated parts,
// and the text of the generic errors when a more specific reason follows, then capitalises the first letter.
func Message(err error, generic ...error) string {
	drop := map[string]bool{}
	for _, sentinel := range generic {
		for _, part := range parts(sentinel.Error()) {
			drop[part] = true
		}
	}
	all := parts(err.Error())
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
		return "Something went wrong"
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
