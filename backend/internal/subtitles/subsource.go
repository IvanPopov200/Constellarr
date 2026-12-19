package subtitles

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeSubsource = "subsource"
	subsourceEndpoint     = "https://api.subsource.net/api/v1"
)

// subsourceInterval keeps a free key under its documented 60 requests a minute and 1,800 an hour.
var subsourceInterval = 2 * time.Second

// subsourceLanguages pairs the language values Subsource documents with BCP-47; the first pair for a tag is the one searched.
var subsourceLanguages = [][2]string{
	{"english", "en"}, {"farsi_persian", "fa"}, {"arabic", "ar"}, {"bengali", "bn"}, {"indonesian", "id"},
	{"abkhazian", "ab"}, {"afrikaans", "af"}, {"albanian", "sq"}, {"amharic", "am"}, {"aragonese", "an"},
	{"armenian", "hy"}, {"assamese", "as"}, {"asturian", "ast"}, {"azerbaijani", "az"}, {"basque", "eu"},
	{"belarusian", "be"}, {"bosnian", "bs"}, {"brazilian_portuguese", "pt-BR"}, {"breton", "br"},
	{"bulgarian", "bg"}, {"burmese", "my"}, {"catalan", "ca"}, {"chinese", "zh"}, {"chinese_cantonese", "yue"},
	{"chinese_simplified", "zh-Hans"}, {"chinese_traditional", "zh-Hant"}, {"big_5_code", "zh-Hant"},
	{"chinese_bg_code", "zh-Hans"}, {"croatian", "hr"}, {"czech", "cs"}, {"danish", "da"}, {"dari", "prs"},
	{"dutch", "nl"}, {"espranto", "eo"}, {"estonian", "et"}, {"extremaduran", "ext"}, {"filipino", "fil"},
	{"finnish", "fi"}, {"french", "fr"}, {"french_canada", "fr-CA"}, {"french_france", "fr-FR"},
	{"gaelic", "gd"}, {"gaelician", "gl"}, {"georgian", "ka"}, {"german", "de"}, {"greek", "el"},
	{"greenlandic", "kl"}, {"hebrew", "he"}, {"hindi", "hi"}, {"hungarian", "hu"}, {"icelandic", "is"},
	{"igbo", "ig"}, {"interlingua", "ia"}, {"irish", "ga"}, {"italian", "it"}, {"japanese", "ja"},
	{"kannada", "kn"}, {"kazakh", "kk"}, {"khmer", "km"}, {"korean", "ko"}, {"kurdish", "ku"}, {"kyrgyz", "ky"},
	{"latvian", "lv"}, {"lithuanian", "lt"}, {"luxembourgish", "lb"}, {"macedonian", "mk"}, {"malay", "ms"},
	{"malayalam", "ml"}, {"manipuri", "mni"}, {"marathi", "mr"}, {"mongolian", "mn"}, {"montenegrin", "cnr"},
	{"navajo", "nv"}, {"nepali", "ne"}, {"northen_sami", "se"}, {"norwegian", "no"}, {"occitan", "oc"},
	{"odia", "or"}, {"pashto", "ps"}, {"pushto", "ps"}, {"polish", "pl"}, {"portuguese", "pt"},
	{"romanian", "ro"}, {"russian", "ru"}, {"santli", "sat"}, {"serbian", "sr"}, {"sindhi", "sd"},
	{"sinhala", "si"}, {"sinhalese", "si"}, {"slovak", "sk"}, {"slovenian", "sl"}, {"somali", "so"},
	{"spanish", "es"}, {"spanish_latin_america", "es-419"}, {"spanish_spain", "es-ES"}, {"swahili", "sw"},
	{"swedish", "sv"}, {"sylheti", "syl"}, {"syriac", "syr"}, {"tagalog", "tl"}, {"tamil", "ta"},
	{"tatar", "tt"}, {"telugu", "te"}, {"tetum", "tet"}, {"thai", "th"}, {"toki_pona", "tok"},
	{"turkish", "tr"}, {"turkmen", "tk"}, {"ukrainian", "uk"}, {"urdu", "ur"}, {"uzbek", "uz"},
	{"vietnamese", "vi"}, {"welsh", "cy"},
}

// subsourceName finds the Subsource value for a BCP-47 language, falling back from a region or script to the base language.
func subsourceName(language string) string {
	for _, candidate := range []string{language, strings.Split(language, "-")[0]} {
		for _, pair := range subsourceLanguages {
			if strings.EqualFold(pair[1], candidate) {
				return pair[0]
			}
		}
	}
	return ""
}

func subsourceLanguage(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, pair := range subsourceLanguages {
		if pair[0] == name {
			return pair[1]
		}
	}
	return ""
}

type subsource struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubsource(cfg Provider, client *http.Client) (*subsource, error) {
	api, err := newKeyedAPI("Subsource", cfg, client, subsourceEndpoint, "X-API-Key", "", subsourceInterval)
	if err != nil {
		return nil, err
	}
	return &subsource{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subsource) ID() string   { return p.id }
func (p *subsource) Name() string { return p.name }

type subsourceTitle struct {
	MovieID flexInt `json:"movieId"`
	Season  int     `json:"season"`
}

type subsourceSubtitles struct {
	Data []struct {
		SubtitleID      flexInt    `json:"subtitleId"`
		Language        string     `json:"language"`
		ReleaseInfo     []string   `json:"releaseInfo"`
		HearingImpaired bool       `json:"hearingImpaired"`
		ForeignParts    bool       `json:"foreignParts"`
		Framerate       flexString `json:"framerate"`
		Downloads       int        `json:"downloads"`
		Rating          struct {
			Good  int `json:"good"`
			Total int `json:"total"`
		} `json:"rating"`
	} `json:"data"`
}

// Search resolves the title (one entry per season for series), then lists its subtitles once per language.
func (p *subsource) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	names := []string{}
	for _, language := range query.Languages {
		if name := subsourceName(language); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return []Result{}, nil
	}
	params := url.Values{"type": {"movie"}}
	imdb := query.IMDbID
	if query.Type == KindEpisode {
		imdb = query.ParentIMDbID
		params.Set("type", "series")
		if query.Season > 0 {
			params.Set("season", strconv.Itoa(query.Season))
		}
	}
	matchedBy := matchID
	switch {
	case imdb != "":
		params.Set("searchType", "imdb")
		params.Set("imdb", imdb)
	case query.Query != "":
		params.Set("searchType", "text")
		params.Set("q", query.Query)
		matchedBy = matchTitle
		if query.Type != KindEpisode && query.Year > 0 {
			params.Set("year", strconv.Itoa(query.Year))
		}
	default:
		return nil, fmt.Errorf("%w: a video title or IMDb ID is needed to search", ErrInvalid)
	}
	var titles struct {
		Data []subsourceTitle `json:"data"`
	}
	if err := p.api.getJSON(ctx, "/movies/search", params, &titles); err != nil {
		return nil, err
	}
	index := slices.IndexFunc(titles.Data, func(title subsourceTitle) bool {
		return title.MovieID > 0 && (query.Type != KindEpisode || query.Season == 0 || title.Season == query.Season)
	})
	if index < 0 {
		return []Result{}, nil
	}
	results := []Result{}
	for _, name := range names {
		var subtitles subsourceSubtitles
		list := url.Values{"movieId": {titles.Data[index].MovieID.String()}, "language": {name}, "sort": {"popular"}}
		list.Set("limit", strconv.Itoa(min(100, boundedResults(query.Limit))))
		if err := p.api.getJSON(ctx, "/subtitles", list, &subtitles); err != nil {
			return nil, err
		}
		for _, item := range subtitles.Data {
			language := subsourceLanguage(item.Language)
			release, ok := episodeRelease(query, item.ReleaseInfo)
			if item.SubtitleID <= 0 || language == "" || !ok {
				continue
			}
			fps, _ := strconv.ParseFloat(item.Framerate.String(), 64)
			rating := 0.0
			if item.Rating.Total > 0 {
				rating = 10 * float64(item.Rating.Good) / float64(item.Rating.Total)
			}
			results = append(results, Result{
				ProviderID:   p.id,
				ProviderName: p.name,
				FileID:       item.SubtitleID.String(),
				SubtitleID:   item.SubtitleID.String(),
				Language:     language,
				Forced:       item.ForeignParts,
				HI:           item.HearingImpaired,
				FPS:          fps,
				Downloads:    item.Downloads,
				Rating:       rating,
				Release:      truncate(release, maxTextRunes),
				MatchedBy:    matchedBy,
			})
		}
	}
	return results, nil
}

// episodeRelease picks the release name to score; for an episode it skips subtitles whose releases all name other episodes or seasons.
func episodeRelease(query SearchQuery, releases []string) (string, bool) {
	if len(releases) == 0 {
		return "", true
	}
	if query.Type != KindEpisode || query.Episode == 0 {
		return releases[0], true
	}
	other := false
	for _, release := range releases {
		identity, ok := library.ParseEpisode(release)
		if ok && identity.Season == query.Season && (identity.Pack || slices.Contains(identity.Numbers, query.Episode)) {
			return release, true
		}
		other = other || ok
	}
	return releases[0], !other
}

func (p *subsource) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if id, err := strconv.ParseUint(fileID, 10, 63); err != nil || id == 0 {
		return Downloaded{}, fmt.Errorf("%w: a Subsource subtitle ID is required", ErrInvalid)
	}
	return p.api.download(ctx, "/subtitles/"+fileID+"/download", nil)
}

// Test spends one request listing the most recent subtitle.
func (p *subsource) Test(ctx context.Context) (string, error) {
	var body subsourceSubtitles
	if err := p.api.getJSON(ctx, "/subtitles/recent", url.Values{"limit": {"1"}}, &body); err != nil {
		return "", err
	}
	return "API key accepted", nil
}
