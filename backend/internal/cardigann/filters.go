package cardigann

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

func ApplyFilters(value string, filters []Filter, data TemplateData) (string, error) {
	current := value
	for _, flt := range filters {
		args := make([]string, len(flt.Args))
		for i, a := range flt.Args {
			rendered, err := RenderTemplate(a, data)
			if err != nil {
				return "", err
			}
			args[i] = rendered
		}
		var err error
		current, err = applyFilter(current, flt.Name, args)
		if err != nil {
			return "", err
		}
	}
	return current, nil
}

func applyFilter(value, name string, args []string) (string, error) {
	switch name {
	case "replace":
		if len(args) >= 2 {
			return strings.ReplaceAll(value, args[0], args[1]), nil
		}
		return value, nil
	case "re_replace":
		if len(args) >= 2 {
			return regexReplace(value, args[0], args[1])
		}
		return value, nil
	case "regexp":
		if len(args) < 1 {
			return value, nil
		}
		re, err := regexCompile(args[0])
		if err != nil {
			return "", err
		}
		match, err := re.FindStringMatch(value)
		if err != nil || match == nil {
			return "", nil
		}
		if match.GroupCount() > 1 {
			return match.GroupByNumber(1).String(), nil
		}
		return match.String(), nil
	case "append":
		if len(args) >= 1 {
			return value + args[0], nil
		}
		return value, nil
	case "prepend":
		if len(args) >= 1 {
			return args[0] + value, nil
		}
		return value, nil
	case "trim":
		if len(args) >= 1 && args[0] != "" {
			return strings.Trim(value, args[0]), nil
		}
		return strings.TrimSpace(value), nil
	case "tolower":
		return strings.ToLower(value), nil
	case "toupper":
		return strings.ToUpper(value), nil
	case "split":
		if len(args) < 2 {
			return value, nil
		}
		idx, err := strconv.Atoi(strings.TrimSpace(args[1]))
		if err != nil {
			return value, nil
		}
		parts := strings.Split(value, args[0])
		if idx < 0 {
			idx = len(parts) + idx
		}
		if idx < 0 || idx >= len(parts) {
			return "", nil
		}
		return parts[idx], nil
	case "querystring":
		if len(args) < 1 {
			return value, nil
		}
		u, err := url.Parse(value)
		if err != nil {
			return "", nil
		}
		return u.Query().Get(args[0]), nil
	case "urldecode":
		if decoded, err := url.QueryUnescape(value); err == nil {
			return decoded, nil
		}
		return value, nil
	case "urlencode":
		return url.QueryEscape(value), nil
	case "htmldecode":
		return html.UnescapeString(value), nil
	case "diacritics":
		t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
		if out, _, err := transform.String(t, value); err == nil {
			return out, nil
		}
		return value, nil
	case "validate":
		if len(args) < 1 {
			return value, nil
		}
		allowed := map[string]bool{}
		for _, tok := range strings.Split(strings.ToLower(args[0]), ",") {
			if tok = strings.TrimSpace(tok); tok != "" {
				allowed[tok] = true
			}
		}
		var kept []string
		for _, word := range strings.Fields(value) {
			if allowed[strings.ToLower(word)] {
				kept = append(kept, word)
			}
		}
		return strings.Join(kept, " "), nil
	case "validfilename":
		return strings.Map(func(r rune) rune {
			if strings.ContainsRune(`<>:"/\|?*`, r) || r < 0x20 {
				return -1
			}
			return r
		}, strings.TrimSpace(value)), nil
	case "dateparse", "timeparse":
		if len(args) >= 1 {
			if parsed, ok := parseDateFormat(value, args[0]); ok {
				return parsed.UTC().Format(time.RFC3339), nil
			}
		}
		return value, nil
	case "timeago", "fuzzytime":
		if parsed, ok := parseFuzzyTime(value, time.Now().UTC()); ok {
			return parsed.UTC().Format(time.RFC3339), nil
		}
		return value, nil
	default:
		return value, nil
	}
}

// dotnetToGoLayout translates .NET/Cardigann custom date format tokens to Go's reference time layout.
func dotnetToGoLayout(pattern string) string {
	var b strings.Builder
	for i := 0; i < len(pattern); {
		if pattern[i] == '\'' || pattern[i] == '"' {
			quote := pattern[i]
			i++
			for i < len(pattern) && pattern[i] != quote {
				b.WriteByte(pattern[i])
				i++
			}
			if i < len(pattern) {
				i++
			}
			continue
		}
		switch {
		case strings.HasPrefix(pattern[i:], "yyyy"):
			b.WriteString("2006")
			i += 4
		case strings.HasPrefix(pattern[i:], "yy"):
			b.WriteString("06")
			i += 2
		case strings.HasPrefix(pattern[i:], "MMMM"):
			b.WriteString("January")
			i += 4
		case strings.HasPrefix(pattern[i:], "MMM"):
			b.WriteString("Jan")
			i += 3
		case strings.HasPrefix(pattern[i:], "MM"):
			b.WriteString("01")
			i += 2
		case pattern[i] == 'M':
			b.WriteString("1")
			i++
		case strings.HasPrefix(pattern[i:], "dddd"):
			b.WriteString("Monday")
			i += 4
		case strings.HasPrefix(pattern[i:], "ddd"):
			b.WriteString("Mon")
			i += 3
		case strings.HasPrefix(pattern[i:], "dd"):
			b.WriteString("02")
			i += 2
		case pattern[i] == 'd':
			b.WriteString("2")
			i++
		case strings.HasPrefix(pattern[i:], "HH"):
			b.WriteString("15")
			i += 2
		case pattern[i] == 'H':
			b.WriteString("15")
			i++
		case strings.HasPrefix(pattern[i:], "hh"):
			b.WriteString("03")
			i += 2
		case pattern[i] == 'h':
			b.WriteString("3")
			i++
		case strings.HasPrefix(pattern[i:], "mm"):
			b.WriteString("04")
			i += 2
		case pattern[i] == 'm':
			b.WriteString("4")
			i++
		case strings.HasPrefix(pattern[i:], "ss"):
			b.WriteString("05")
			i += 2
		case pattern[i] == 's':
			b.WriteString("5")
			i++
		case strings.HasPrefix(pattern[i:], "tt"):
			b.WriteString("PM")
			i += 2
		case strings.HasPrefix(pattern[i:], "zzz"):
			b.WriteString("-07:00")
			i += 3
		case strings.HasPrefix(pattern[i:], "zz"):
			b.WriteString("-07")
			i += 2
		case pattern[i] == 'K':
			b.WriteString("Z07:00")
			i++
		default:
			b.WriteByte(pattern[i])
			i++
		}
	}
	return b.String()
}

var tzNoColon = regexp.MustCompile(`([+-]\d{2})(\d{2})$`)

func parseDateFormat(raw, format string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	layouts := []string{dotnetToGoLayout(format), format}
	candidates := []string{raw}
	if tzNoColon.MatchString(raw) {
		candidates = append(candidates, tzNoColon.ReplaceAllString(raw, "$1:$2"))
	}
	for _, layout := range layouts {
		for _, candidate := range candidates {
			if t, err := time.Parse(layout, candidate); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

var relativePart = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(years?|yrs?|y|months?|mos?|weeks?|wks?|w|days?|d|hours?|hrs?|h|minutes?|mins?|m|seconds?|secs?|s)\b`)
var timeOfDay = regexp.MustCompile(`(\d{1,2}):(\d{2})(?::(\d{2}))?(?:\s*([ap]m))?`)

func parseFuzzyTime(raw string, now time.Time) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if secs, err := strconv.ParseInt(s, 10, 64); err == nil && secs > 946684800 && secs < 4102444800 {
		return time.Unix(secs, 0).UTC(), true
	}
	for _, layout := range []string{
		time.RFC3339, time.RFC1123Z, time.RFC1123,
		"2006-01-02 15:04:05 -07:00", "2006-01-02 15:04:05",
		"2006-01-02 15:04", "2006-01-02", "01/02/2006 15:04:05",
		"02/01/2006 15:04:05", "Jan 2, 2006", "Jan 2 2006 15:04",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	lower := strings.ToLower(s)
	if strings.Contains(lower, "just now") || lower == "now" {
		return now, true
	}
	if strings.Contains(lower, "today") || strings.Contains(lower, "yesterday") {
		base := now
		if strings.Contains(lower, "yesterday") {
			base = base.AddDate(0, 0, -1)
		}
		h, m, sec := 0, 0, 0
		if parts := timeOfDay.FindStringSubmatch(lower); len(parts) >= 3 {
			h, _ = strconv.Atoi(parts[1])
			m, _ = strconv.Atoi(parts[2])
			sec, _ = strconv.Atoi(parts[3])
			if parts[4] == "pm" && h < 12 {
				h += 12
			} else if parts[4] == "am" && h == 12 {
				h = 0
			}
		}
		return time.Date(base.Year(), base.Month(), base.Day(), h, m, sec, 0, time.UTC), true
	}
	matches := relativePart.FindAllStringSubmatch(lower, -1)
	if len(matches) == 0 {
		return time.Time{}, false
	}
	var delta time.Duration
	for _, m := range matches {
		val, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(m[2], "y"):
			delta += time.Duration(val * float64(365*24*time.Hour))
		case strings.HasPrefix(m[2], "mo"):
			delta += time.Duration(val * float64(30*24*time.Hour))
		case strings.HasPrefix(m[2], "w"):
			delta += time.Duration(val * float64(7*24*time.Hour))
		case strings.HasPrefix(m[2], "d"):
			delta += time.Duration(val * float64(24*time.Hour))
		case strings.HasPrefix(m[2], "h"):
			delta += time.Duration(val * float64(time.Hour))
		case strings.HasPrefix(m[2], "m"):
			delta += time.Duration(val * float64(time.Minute))
		case strings.HasPrefix(m[2], "s"):
			delta += time.Duration(val * float64(time.Second))
		}
	}
	if delta > 0 {
		return now.Add(-delta), true
	}
	return time.Time{}, false
}

var wordTokens = regexp.MustCompile(`[\p{L}\p{N}]+`)

func MatchesAndMatch(title, query string, minMatch int) bool {
	if strings.TrimSpace(query) == "" {
		return true
	}
	qTokens := wordTokens.FindAllString(strings.ToLower(query), -1)
	if len(qTokens) == 0 {
		return true
	}
	titleLower := strings.ToLower(title)
	matched := 0
	for _, tok := range qTokens {
		if strings.Contains(titleLower, tok) {
			matched++
		}
	}
	if minMatch > 0 && minMatch <= 100 {
		return matched*100 >= len(qTokens)*minMatch
	}
	return matched == len(qTokens)
}

func ParseSize(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	s = strings.ReplaceAll(s, ",", "")
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0
	}
	// Handle both "1.5 GB" and "1.5GB" as well as raw byte integers.
	var numStr, unit string
	if len(fields) >= 2 {
		numStr, unit = fields[0], strings.ToUpper(fields[1])
	} else {
		i := 0
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
			i++
		}
		numStr, unit = s[:i], strings.ToUpper(strings.TrimSpace(s[i:]))
	}
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || val < 0 {
		return 0
	}
	mult := 1.0
	switch unit {
	case "", "B", "BYTE", "BYTES":
		mult = 1
	case "K", "KB", "KIB":
		mult = 1024
	case "M", "MB", "MIB":
		mult = 1024 * 1024
	case "G", "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	case "P", "PB", "PIB":
		mult = 1024 * 1024 * 1024 * 1024 * 1024
	default:
		return 0
	}
	return int64(val * mult)
}

func ParseIntField(raw string) int {
	s := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if s == "" {
		return -1
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		if m := regexp.MustCompile(`\d+`).FindString(s); m != "" {
			if n2, err2 := strconv.Atoi(m); err2 == nil {
				return n2
			}
		}
		return -1
	}
	return n
}

func formatFieldError(name string, err error) error {
	return fmt.Errorf("cardigann: field %q: %w", name, err)
}
