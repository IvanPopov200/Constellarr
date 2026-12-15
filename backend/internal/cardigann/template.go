package cardigann

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/dlclark/regexp2"
)

const regexTimeout = 250 * time.Millisecond

type QueryData struct {
	Q           string
	Keywords    string
	Type        string
	IMDBID      string
	IMDBIDShort string
	TMDBID      string
	TVDBID      string
	DoubanID    string
	Season      string
	Ep          string
}

type TodayData struct {
	Year  int
	Month int
	Day   int
}

type DownloadURIData struct {
	AbsoluteUri  string
	AbsolutePath string
	PathAndQuery string
	Query        map[string]string
}

type TemplateData struct {
	Keywords    string
	Categories  []string
	Config      map[string]any
	Query       QueryData
	Result      map[string]string
	Today       TodayData
	True        bool
	False       bool
	DownloadUri DownloadURIData
}

func NewTemplateData(cfg map[string]any, keywords string, categories []string) TemplateData {
	now := time.Now().UTC()
	normalized := make(map[string]any, len(cfg)*2)
	for k, v := range cfg {
		normalized[k] = v
		if strings.Contains(k, "-") {
			normalized[strings.ReplaceAll(k, "-", "_")] = v
		}
	}
	return TemplateData{
		Keywords:   keywords,
		Categories: categories,
		Config:     normalized,
		Query:      QueryData{Q: keywords, Keywords: keywords, Type: "search"},
		Result:     make(map[string]string),
		Today:      TodayData{Year: now.Year(), Month: int(now.Month()), Day: now.Day()},
		True:       true,
		False:      false,
	}
}

func (d TemplateData) WithDownloadURI(raw string) TemplateData {
	u, err := url.Parse(raw)
	if err != nil {
		return d
	}
	q := make(map[string]string, len(u.Query()))
	for k, vals := range u.Query() {
		if len(vals) > 0 {
			q[k] = vals[0]
		}
	}
	d.DownloadUri = DownloadURIData{
		AbsoluteUri:  u.String(),
		AbsolutePath: u.Path,
		PathAndQuery: u.RequestURI(),
		Query:        q,
	}
	return d
}

var hyphenField = regexp.MustCompile(`\.(Config|Result|Query)\.([a-zA-Z0-9_]+-[a-zA-Z0-9_-]+)`)
var templateBlock = regexp.MustCompile(`\{\{.*?\}\}`)
var invalidEscape = regexp.MustCompile(`\\([^\\'"abfnrtvxuU0-7])`)

func normalizeTemplate(src string) string {
	return templateBlock.ReplaceAllStringFunc(src, func(block string) string {
		block = hyphenField.ReplaceAllStringFunc(block, func(m string) string {
			parts := strings.SplitN(m, ".", 3)
			if len(parts) != 3 {
				return m
			}
			return "." + parts[1] + "." + strings.ReplaceAll(parts[2], "-", "_")
		})
		return invalidEscape.ReplaceAllString(block, `\\$1`)
	})
}

var templateFuncs = template.FuncMap{
	"join": func(values any, sep string) string {
		switch v := values.(type) {
		case []string:
			return strings.Join(v, sep)
		case []any:
			parts := make([]string, 0, len(v))
			for _, item := range v {
				parts = append(parts, fmt.Sprint(item))
			}
			return strings.Join(parts, sep)
		default:
			return fmt.Sprint(v)
		}
	},
	"re_replace": func(input any, pattern, replacement string) (string, error) {
		return regexReplace(fmt.Sprint(input), pattern, replacement)
	},
	"eq": func(a, b any) bool {
		return toString(a) == toString(b)
	},
	"ne": func(a, b any) bool {
		return toString(a) != toString(b)
	},
}

func toString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func RenderTemplate(src string, data TemplateData) (string, error) {
	if !strings.Contains(src, "{{") {
		return src, nil
	}
	normalized := normalizeTemplate(src)
	t, err := template.New("").Funcs(templateFuncs).Option("missingkey=zero").Parse(normalized)
	if err != nil {
		return "", fmt.Errorf("cardigann: template parse %q: %w", src, err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("cardigann: template exec %q: %w", src, err)
	}
	return buf.String(), nil
}

var dotNetUnicodeBlock = regexp.MustCompile(`\\([pP])\{Is([A-Za-z0-9_-]+)\}`)

// Cardigann definitions use .NET \p{Is...} block names that regexp2 does not recognize.
var dotNetUnicodeScripts = map[string]string{
	"CJKUnifiedIdeographs": "Han",
	"Cyrillic":             "Cyrillic",
	"Hiragana":             "Hiragana",
	"Katakana":             "Katakana",
	"HangulSyllables":      "Hangul",
	"Greek":                "Greek",
	"Arabic":               "Arabic",
	"Hebrew":               "Hebrew",
	"Thai":                 "Thai",
	"Devanagari":           "Devanagari",
}

func normalizeRegex(pattern string) string {
	if !strings.Contains(pattern, `{Is`) {
		return pattern
	}
	return dotNetUnicodeBlock.ReplaceAllStringFunc(pattern, func(match string) string {
		parts := dotNetUnicodeBlock.FindStringSubmatch(match)
		if script, ok := dotNetUnicodeScripts[parts[2]]; ok {
			return `\` + parts[1] + `{` + script + `}`
		}
		return match
	})
}

func regexCompile(pattern string) (*regexp2.Regexp, error) {
	re, err := regexp2.Compile(normalizeRegex(pattern), regexp2.None)
	if err != nil {
		return nil, err
	}
	re.MatchTimeout = regexTimeout
	return re, nil
}

func regexReplace(input, pattern, replacement string) (string, error) {
	re, err := regexCompile(pattern)
	if err != nil {
		return "", err
	}
	return re.Replace(input, replacement, -1, -1)
}
