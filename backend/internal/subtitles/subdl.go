package subtitles

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	providerTypeSubDL = "subdl"
	subDLEndpoint     = "https://api.subdl.com"
)

// subDLInterval paces each account; SubDL documents daily quotas but no per-second limit.
var subDLInterval = time.Second

var subDLFileID = regexp.MustCompile(fmt.Sprintf(`^[A-Za-z0-9_-]{1,%d}$`, maxFileIDBytes))

// subDLLanguages maps SubDL language codes (subdl.com/api-files/language_list.json) to BCP-47; bilingual codes are left out.
var subDLLanguages = map[string]string{
	"AR": "ar", "BR_PT": "pt-BR", "DA": "da", "NL": "nl", "EN": "en", "FA": "fa", "FI": "fi", "FR": "fr",
	"FR_CA": "fr-CA", "GA": "ga", "EU": "eu", "GL": "gl", "ID": "id", "IT": "it", "NO": "no", "RO": "ro",
	"ES": "es", "SV": "sv", "VI": "vi", "SQ": "sq", "AZ": "az", "BE": "be", "BN": "bn", "ZH_BG": "zh-Hant",
	"BS": "bs", "BG": "bg", "MY": "my", "CA": "ca", "ZH": "zh", "HR": "hr", "CS": "cs", "EO": "eo",
	"ET": "et", "KA": "ka", "DE": "de", "EL": "el", "KL": "kl", "HE": "he", "HI": "hi", "HU": "hu",
	"IS": "is", "JA": "ja", "JV": "jv", "KO": "ko", "KU": "ku", "LV": "lv", "LT": "lt", "MK": "mk",
	"MS": "ms", "ML": "ml", "MN": "mn", "MNI": "mni", "PL": "pl", "PT": "pt", "RU": "ru", "SR": "sr",
	"SR_CYRL": "sr-Cyrl", "SI": "si", "SK": "sk", "SL": "sl", "SU": "su", "TL": "fil", "TA": "ta", "TE": "te",
	"TH": "th", "TR": "tr", "UK": "uk", "UR": "ur",
}

// subDLNames maps the language names SubDL also returns, such as "english" or "farsi_persian", to BCP-47.
var subDLNames = map[string]string{
	"arabic": "ar", "brazillian portuguese": "pt-BR", "danish": "da", "dutch": "nl", "english": "en", "farsi_persian": "fa",
	"finnish": "fi", "french": "fr", "french canadian": "fr-CA", "irish": "ga", "basque": "eu", "galician": "gl",
	"indonesian": "id", "italian": "it", "norwegian": "no", "romanian": "ro", "spanish": "es", "swedish": "sv",
	"vietnamese": "vi", "albanian": "sq", "azerbaijani": "az", "belarusian": "be", "bengali": "bn", "big 5 code": "zh-Hant",
	"bosnian": "bs", "bulgarian": "bg", "burmese": "my", "catalan": "ca", "chinese bg code": "zh", "croatian": "hr",
	"czech": "cs", "esperanto": "eo", "estonian": "et", "georgian": "ka", "german": "de", "greek": "el",
	"greenlandic": "kl", "hebrew": "he", "hindi": "hi", "hungarian": "hu", "icelandic": "is", "japanese": "ja",
	"javanese": "jv", "korean": "ko", "kurdish": "ku", "latvian": "lv", "lithuanian": "lt", "macedonian": "mk",
	"malay": "ms", "malayalam": "ml", "mongolian": "mn", "manipuri": "mni", "polish": "pl", "portuguese": "pt",
	"russian": "ru", "serbian": "sr", "serbian cyrillic": "sr-Cyrl", "sinhala": "si", "slovak": "sk", "slovenian": "sl",
	"sundanese": "su", "tagalog": "fil", "tamil": "ta", "telugu": "te", "thai": "th", "turkish": "tr",
	"ukranian": "uk", "urdu": "ur",
}

// subDLCode finds the SubDL code for a BCP-47 language, falling back from a region or script to the base language.
func subDLCode(language string) string {
	for _, candidate := range []string{language, strings.Split(language, "-")[0]} {
		for code, tag := range subDLLanguages {
			if strings.EqualFold(tag, candidate) {
				return code
			}
		}
	}
	return ""
}

func subDLLanguage(code, name string) string {
	if tag, ok := subDLLanguages[strings.ToUpper(strings.TrimSpace(code))]; ok {
		return tag
	}
	return subDLNames[strings.ToLower(strings.TrimSpace(name))]
}

type subDL struct {
	id   string
	name string
	api  *keyedAPI
}

func newSubDL(cfg Provider, client *http.Client) (*subDL, error) {
	api, err := newKeyedAPI("SubDL", cfg, client, subDLEndpoint, "Authorization", "Bearer ", subDLInterval)
	if err != nil {
		return nil, err
	}
	return &subDL{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *subDL) ID() string   { return p.id }
func (p *subDL) Name() string { return p.name }

type subDLSearchResponse struct {
	Subtitles []struct {
		NID         flexString `json:"n_id"`
		ReleaseName string     `json:"release_name"`
		Name        string     `json:"name"`
		Lang        string     `json:"lang"`
		Language    string     `json:"language"`
		Season      int        `json:"season"`
		Episode     int        `json:"episode"`
		EpisodeFrom int        `json:"episode_from"`
		EpisodeEnd  int        `json:"episode_end"`
		FullSeason  bool       `json:"full_season"`
		HI          bool       `json:"hi"`
		FPS         flexString `json:"fps"`
	} `json:"subtitles"`
}

func (p *subDL) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	params := url.Values{"unpack": {"0"}, "subs_per_page": {strconv.Itoa(min(30, boundedResults(query.Limit)))}}
	codes := []string{}
	for _, language := range query.Languages {
		if code := subDLCode(language); code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return []Result{}, nil
	}
	params.Set("languages", strings.Join(codes, ","))
	imdb := query.IMDbID
	params.Set("type", "movie")
	if query.Type == KindEpisode {
		imdb = query.ParentIMDbID
		params.Set("type", "tv")
		if query.Season > 0 {
			params.Set("season", strconv.Itoa(query.Season))
		}
		if query.Episode > 0 {
			params.Set("episode", strconv.Itoa(query.Episode))
		}
	}
	matchedBy := matchID
	switch {
	case imdb != "":
		params.Set("imdb_id", imdb)
	case query.Query != "":
		params.Set("film_name", query.Query)
		matchedBy = matchTitle
	default:
		return nil, fmt.Errorf("%w: a video title or IMDb ID is needed to search", ErrInvalid)
	}
	var body subDLSearchResponse
	if err := p.api.getJSON(ctx, "/api/v2/subtitles/search", params, &body); err != nil {
		return nil, err
	}
	results := []Result{}
	for _, item := range body.Subtitles {
		language := subDLLanguage(item.Language, item.Lang)
		if item.Language == "" && item.Lang == "" && len(codes) == 1 {
			// The search was filtered to this one language.
			language = subDLLanguages[codes[0]]
		}
		if !subDLFileID.MatchString(item.NID.String()) || language == "" {
			continue
		}
		if query.Type == KindEpisode && !episodeCovered(query, item.Season, item.Episode, item.EpisodeFrom, item.EpisodeEnd, item.FullSeason) {
			continue
		}
		fps, _ := strconv.ParseFloat(item.FPS.String(), 64)
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       item.NID.String(),
			SubtitleID:   item.NID.String(),
			Language:     language,
			Format:       string(sidecarFormats[strings.ToLower(path.Ext(item.Name))]),
			HI:           item.HI,
			FPS:          fps,
			Release:      truncate(item.ReleaseName, maxTextRunes),
			FileName:     truncate(item.Name, maxTextRunes),
			MatchedBy:    matchedBy,
		})
	}
	return results, nil
}

// episodeCovered drops results the provider labels as another season or episode; packs covering the episode stay.
func episodeCovered(query SearchQuery, season, episode, from, end int, fullSeason bool) bool {
	if season > 0 && query.Season > 0 && season != query.Season {
		return false
	}
	if query.Episode > 0 && from > 0 && end >= from {
		return from <= query.Episode && query.Episode <= end
	}
	return fullSeason || episode == 0 || query.Episode == 0 || episode == query.Episode
}

func (p *subDL) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !subDLFileID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a SubDL subtitle ID is required", ErrInvalid)
	}
	return p.api.download(ctx, "/api/v2/subtitles/"+url.PathEscape(fileID)+"/download", url.Values{"format": {"zip"}})
}

// Test reads the account, which SubDL does not count against the search quota.
func (p *subDL) Test(ctx context.Context) (string, error) {
	var body struct {
		Plan struct {
			Name string `json:"name"`
		} `json:"plan"`
		Usage struct {
			Downloads struct {
				Remaining *int `json:"remaining"`
			} `json:"downloads"`
		} `json:"usage"`
	}
	if err := p.api.getJSON(ctx, "/api/v2/me", nil, &body); err != nil {
		return "", err
	}
	message := "API key accepted"
	if body.Plan.Name != "" {
		message += " (" + truncate(body.Plan.Name, 40) + " plan)"
	}
	if remaining := body.Usage.Downloads.Remaining; remaining != nil {
		message += fmt.Sprintf(", %d downloads left today", *remaining)
	}
	return message, nil
}
