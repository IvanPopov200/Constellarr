package subtitles

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwaples/rardecode/v2"
	"golang.org/x/time/rate"

	"github.com/IvanPopov200/Constellarr/backend/internal/db"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/operations"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const (
	providerTypeOpenSubtitles = "opensubtitles"
	openSubtitlesEndpoint     = "https://api.opensubtitles.com/api/v1"
	userAgent                 = "Constellarr/1.0"
	providerClientTimeout     = 60 * time.Second
	maxProviderRedirects      = 5
	searchBodyLimit           = 4 << 20
	downloadBodyLimit         = maxSubtitleBytes
	tokenLifetime             = 23 * time.Hour
	maxArchiveMembers         = 200
	maxArchiveBytes           = 64 << 20
)

// SearchQuery carries the identifiers used to find candidate subtitles.
type SearchQuery struct {
	Type         string
	IMDbID       string
	ParentIMDbID string
	Query        string
	Year         int
	Season       int
	Episode      int
	Languages    []string
	Limit        int
	// MovieHash is the video's OpenSubtitles hash, empty when the file could not be hashed.
	MovieHash string
	// VideoName and Video describe the file for providers that verify releases themselves.
	VideoName string
	Video     videoRelease
	// fileName is the video's base name with its extension, and fileSize its catalog size, for lookups by file.
	fileName string
	fileSize int64
	// Verify lets those providers download a few archives to read their file names; only unattended searches set it.
	Verify  bool
	hearing Hearing
	blocked map[string]bool

	// napiHash computes the NapiProjekt file hash once, only when a provider asks for it.
	napiHash func() string
}

// Downloaded is a provider subtitle payload with quota context; prepareDownload sets Format.
type Downloaded struct {
	scriptLanguage string
	memberLanguage string
	Data           []byte
	FileName       string
	Format         Format
	Remaining      int
	Requests       int
	ResetAt        string
}

type provider interface {
	ID() string
	Name() string
	Search(ctx context.Context, query SearchQuery) ([]Result, error)
	Download(ctx context.Context, fileID string) (Downloaded, error)
	Test(ctx context.Context) (string, error)
}

// ProviderField is one setting a provider type declares.
type ProviderField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
	// Default fills a blank value when the provider is saved.
	Default string `json:"default,omitempty"`
	// Only settings that cannot change the destination may vary when reusing credentials.
	allowSecretReuse bool
}

// ProviderType declares one kind of subtitle provider, what it covers, and its settings.
type ProviderType struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Movies      bool            `json:"movies"`
	TV          bool            `json:"tv"`
	Fields      []ProviderField `json:"fields"`
	manualOnly  bool
	// open builds a client from normalized settings without network I/O, rejecting settings it cannot use.
	open func(cfg Provider, client *http.Client) (provider, error)
}

// providerTypes is the registry, in the order Settings lists them.
var providerTypes = []ProviderType{{
	ID:          providerTypeOpenSubtitles,
	Name:        "OpenSubtitles",
	Description: "OpenSubtitles.com needs a free API key; signing in raises the daily download limit.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "username", Label: "Username", allowSecretReuse: true},
		{Key: "password", Label: "Password", Secret: true},
		{Key: "endpoint", Label: "API endpoint", Default: openSubtitlesEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newOpenSubtitles(cfg, client) },
}, {
	ID:          providerTypeSubDL,
	Name:        "SubDL",
	Description: "A free SubDL API key allows 2,000 searches and 50 downloads a day.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: subDLEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newSubDL(cfg, client) },
}, {
	ID:          providerTypeSubsource,
	Name:        "Subsource",
	Description: "A free Subsource API key allows 60 requests a minute and 7,200 a day.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: subsourceEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newSubsource(cfg, client) },
}, {
	ID:          providerTypeSubsSab,
	Name:        "Subs.sab.bz",
	Description: "Bulgarian and English subtitles. Automatic downloads need a matching IMDb link or release file name. This site uses unencrypted HTTP.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site address", Default: htmlSites[providerTypeSubsSab].endpoint}},
	open:        openHTMLSite(providerTypeSubsSab),
}, {
	ID:          providerTypeSubsunacs,
	Name:        "Subsunacs",
	Description: "Bulgarian and English subtitles. Automatic downloads need a matching release file name. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site address", Default: htmlSites[providerTypeSubsunacs].endpoint}},
	open:        openHTMLSite(providerTypeSubsunacs),
}, {
	ID:          providerTypeSubvault,
	Name:        "Subvault",
	Description: "TV episode subtitles from Subvault (formerly Gestdown), found by series title and year. No account needed.",
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "API endpoint", Default: subvaultEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubvault(cfg, client) },
}, {
	ID:          providerTypeSubsRo,
	Name:        "Subs.ro",
	Description: "Romanian and other subtitles found by IMDb ID. A Subs.ro API key from your account page has a daily request quota.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: subsRoEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newSubsRo(cfg, client) },
}, {
	ID:          providerTypeSubX,
	Name:        "SubX",
	Description: "Spanish subtitles from the Subdivx archive. Create an API key in your SubX profile.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: subXEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newSubX(cfg, client) },
}, {
	ID:          providerTypeBetaSeries,
	Name:        "BetaSeries",
	Description: "English and French TV episode subtitles found by the series' IMDb ID. Needs a BetaSeries API key.",
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: betaSeriesEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newBetaSeries(cfg, client) },
}, {
	ID:          providerTypeAssrt,
	Name:        "Assrt",
	Description: "Chinese and other subtitles from Assrt, found by title. Requires an Assrt API token.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API token", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: assrtEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newAssrt(cfg, client) },
}, {
	ID:          providerTypePrijevodi,
	Name:        "Prijevodi-Online",
	Description: "Croatian, Serbian, Bosnian and other subtitles found by IMDb ID or title and year. Needs a Prijevodi-Online API key; only free and already bought translations are downloaded.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: prijevodiEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newPrijevodi(cfg, client) },
}, {
	ID:          providerTypeTitlovi,
	Name:        "Titlovi",
	Description: "Serbian, Croatian, Bosnian, Slovenian, Macedonian and English subtitles from Titlovi.com, found by title. Sign in with a Titlovi account that has API access.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "username", Label: "Username", Required: true},
		{Key: "password", Label: "Password", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: titloviEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newTitlovi(cfg, client) },
}, {
	ID:          providerTypeHDBits,
	Name:        "HDBits",
	Description: "Subtitles uploaded for HDBits.org torrents, found by IMDb ID or title. Needs an HDBits username and passkey; torrents are never downloaded.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "username", Label: "Username", Required: true},
		{Key: "passkey", Label: "Passkey", Secret: true, Required: true},
		{Key: "endpoint", Label: "Site URL", Default: hdbitsEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newHDBits(cfg, client) },
}, {
	ID:          providerTypeLegendasNet,
	Name:        "Legendas.net",
	Description: "Brazilian Portuguese subtitles found by IMDb ID or title. Sign in with a Legendas.net account; free accounts download 15 subtitles a day.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "email", Label: "Email", Required: true},
		{Key: "password", Label: "Password", Secret: true, Required: true},
		{Key: "endpoint", Label: "API endpoint", Default: legendasEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newLegendasNet(cfg, client) },
}, {
	ID:          providerTypeSubtis,
	Name:        "Subtis",
	Description: "Spanish movie subtitles matched to the video file by hash, size or name. No account needed.",
	Movies:      true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "API endpoint", Default: subtisEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubtis(cfg, client) },
}, {
	ID:          providerTypeWizdom,
	Name:        "Wizdom",
	Description: "Hebrew subtitles for movies and TV found by IMDb ID. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: wizdomEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newWizdom(cfg, client) },
}, {
	ID:          providerTypeNapiProjekt,
	Name:        "NapiProjekt",
	Description: "Polish movie and episode subtitles matched to the exact video file by hash. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "API endpoint", Default: napiProjektEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newNapiProjekt(cfg, client) },
}, {
	ID:          providerTypeNapisy24,
	Name:        "Napisy24",
	manualOnly:  true,
	Description: "Polish and English subtitles for individual titles. Sign in with your Napisy24 account to download. Available in Find and Try another only.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "username", Label: "Username or email", Required: true},
		{Key: "password", Label: "Password", Secret: true, Required: true},
		{Key: "endpoint", Label: "Site URL", Default: napisy24Endpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newNapisy24(cfg, client) },
}, {
	ID:          providerTypeSuperSubtitles,
	Name:        "SuperSubtitles",
	Description: "Hungarian and English subtitles from feliratok.eu, found by title. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: superSubtitlesEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSuperSubtitles(cfg, client) },
}, {
	ID:          providerTypeSubtitulamos,
	Name:        "Subtitulamos.tv",
	Description: "English and Spanish (Spain and Latin America) TV episode subtitles, found by series title. No account needed.",
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: subtitulamosEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubtitulamos(cfg, client) },
}, {
	ID:          providerTypeTVSubtitles,
	Name:        "TVsubtitles.net",
	Description: "TV episode subtitles in many languages, found by series title. No account needed. This site uses unencrypted HTTP.",
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: tvSubtitlesEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newTVSubtitles(cfg, client) },
}, {
	ID:          providerTypeTitrari,
	Name:        "Titrari.ro",
	Description: "Romanian and English movie and episode subtitles, found by IMDb ID. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: titrariEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newTitrari(cfg, client) },
}, {
	ID:          providerTypeSubtitrariNoi,
	Name:        "Subtitrari-noi.ro",
	Description: "Romanian movie and episode subtitles, found by IMDb ID. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: subtitrariNoiEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubtitrariNoi(cfg, client) },
}, {
	ID:          providerTypeGreekSubs,
	Name:        "GreekSubs",
	Description: "Greek movie and episode subtitles, found by IMDb ID. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: greekSubsEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newGreekSubs(cfg, client) },
}, {
	ID:          providerTypeGreekSubtitles,
	Name:        "GreekSubtitles",
	Description: "Greek and English movie and episode subtitles, found by title. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: greekSubtitlesEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newGreekSubtitles(cfg, client) },
}, {
	ID:          providerTypeVladoon,
	Name:        "Vladoon Mooo",
	Description: "Bulgarian movie and episode subtitles, found by title and IMDb ID. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: vladoonEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newVladoon(cfg, client) },
}, {
	ID:          providerTypeBayflix,
	Name:        "Bayflix",
	Description: "Bulgarian movie and episode subtitles, found by title. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: bayflixEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newBayflix(cfg, client) },
}, {
	ID:          providerTypeNekur,
	Name:        "Nekur",
	Description: "Latvian movie subtitles from subtitri.nekur.net, found by title. No account needed.",
	Movies:      true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: nekurEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newNekur(cfg, client) },
}, {
	ID:          providerTypeSubtitriID,
	Name:        "subtitri.id.lv",
	Description: "Latvian movie subtitles, found by title. No account needed.",
	Movies:      true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: subtitriIDEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubtitriID(cfg, client) },
}, {
	ID:          providerTypeSousTitres,
	Name:        "Sous-Titres.eu",
	Description: "French and English movie and TV subtitles, found by title. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: sousTitresEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSousTitres(cfg, client) },
}, {
	ID:          providerTypeSubSynchro,
	Name:        "SubSynchro",
	Description: "French movie subtitles, found by title and year. No account needed.",
	Movies:      true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: subSynchroEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubSynchro(cfg, client) },
}, {
	ID:          providerTypeSubClub,
	Name:        "SubClub.eu",
	Description: "Estonian movie and TV subtitles, found by IMDb ID or title. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: subClubEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubClub(cfg, client) },
}, {
	ID:          providerTypePipocas,
	Name:        "Pipocas.tv",
	Description: "Portuguese, Brazilian Portuguese, English and Spanish movie and TV subtitles, found by title. Sign in with a Pipocas.tv account.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "username", Label: "Username", Required: true},
		{Key: "password", Label: "Password", Secret: true, Required: true},
		{Key: "endpoint", Label: "Site URL", Default: pipocasEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newPipocas(cfg, client) },
}, {
	ID:          providerTypeLegendasDivx,
	Name:        "LegendasDivx",
	Description: "European and Brazilian Portuguese movie and TV subtitles, found by IMDb ID or title. Sign in with a LegendasDivx account.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "username", Label: "Username", Required: true},
		{Key: "password", Label: "Password", Secret: true, Required: true},
		{Key: "endpoint", Label: "Site URL", Default: legendasDivxEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newLegendasDivx(cfg, client) },
}, {
	ID:          providerTypeTitulky,
	Name:        "Titulky.com",
	Description: "Czech and Slovak movie and TV subtitles, found by IMDb ID. Sign in with a Titulky.com account that has VIP access.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "username", Label: "Username", Required: true},
		{Key: "password", Label: "Password", Secret: true, Required: true},
		{Key: "endpoint", Label: "Site URL", Default: titulkyEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newTitulky(cfg, client) },
}, {
	ID:          providerTypeKaragarga,
	Name:        "Karagarga",
	Description: "English movie subtitles from Karagarga's completed subtitle requests and forum, found by title and year. Sign in with your Karagarga site and forum accounts.",
	Movies:      true,
	Fields: []ProviderField{
		{Key: "username", Label: "Site username", Required: true},
		{Key: "password", Label: "Site password", Secret: true, Required: true},
		{Key: "forumUsername", Label: "Forum username", Required: true},
		{Key: "forumPassword", Label: "Forum password", Secret: true, Required: true},
		{Key: "endpoint", Label: "Site URL", Default: karagargaEndpoint},
		{Key: "forumEndpoint", Label: "Forum URL", Default: karagargaForumEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newKaragarga(cfg, client) },
}, {
	ID:          providerTypeSubf2m,
	Name:        "Subf2m",
	Description: "Movie and TV subtitles in many languages from subf2m.co, found by title. No account needed.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: subf2mEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubf2m(cfg, client) },
}, {
	ID:          providerTypeYify,
	Name:        "YIFY Subtitles",
	Description: "Movie subtitles in many languages from yifysubtitles.ch, found by IMDb ID. No account needed.",
	Movies:      true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: yifyEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newYify(cfg, client) },
}, {
	ID:          providerTypeSubtitleCat,
	Name:        "SubtitleCat",
	Description: "Movie and TV subtitles from subtitlecat.com, found by title. Only uploaded originals are used unless machine translations are included, and those stay manual. No account needed.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "endpoint", Label: "Site URL", Default: subtitleCatEndpoint},
		{Key: "machineTranslations", Label: "Machine translations (include or exclude)", Default: "exclude"},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newSubtitleCat(cfg, client) },
}, {
	ID:          providerTypeAnimeKalesi,
	Name:        "AnimeKalesi",
	manualOnly:  true,
	Description: "Turkish anime episode subtitles, found by series title. No account needed. The site lists no release names, so it is available in Find and Try another only.",
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: animeKalesiEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newAnimeKalesi(cfg, client) },
}, {
	ID:          providerTypeAnimeSubInfo,
	Name:        "AnimeSub.info",
	Description: "Polish anime movie and episode subtitles, found by title. No account needed. Episodes use the site's numbering from the series start, so only season 1 is searched. Automatic downloads need a subtitle page naming the video's release.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Site URL", Default: animeSubInfoEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newAnimeSubInfo(cfg, client) },
}, {
	ID:          providerTypeAnimeTosho,
	Name:        "AnimeTosho",
	Description: "Subtitle tracks extracted from anime movie and episode releases, found by title. No account needed. Automatic downloads need a release file naming the exact movie and year, or the series and only the episode.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "API URL", Default: animeToshoEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newAnimeTosho(cfg, client) },
}, {
	ID:          providerTypeJimaku,
	Name:        "Jimaku",
	Description: "Japanese subtitles for anime and live-action movies and series from Jimaku.cc, found by title. Needs a free account's API key. Automatic downloads need a file naming only the episode, or the movie's year.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "apiKey", Label: "API key", Secret: true, Required: true},
		{Key: "endpoint", Label: "API URL", Default: jimakuEndpoint},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newJimaku(cfg, client) },
}, {
	ID:          providerTypeTsukiHime,
	Name:        "TsukiHime",
	Description: "Subtitle tracks extracted from anime movie and episode releases indexed by TsukiHime, found by title. No account needed. Automatic downloads need a release naming the exact series, season and only the episode, or the movie title and year.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "API URL", Default: tsukiHimeEndpoint}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newTsukiHime(cfg, client) },
}, {
	ID:          providerTypeSubsarr,
	Name:        "Subsarr",
	Description: "Movie and TV subtitles from your own Subsarr server, a self-hosted Subscene archive. Automatic downloads need a matching release and an IMDb ID or unambiguous title. Movies matched by title also need the year. Episodes must match individually.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Server URL", Required: true}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubsarr(cfg, client) },
}, {
	ID:          providerTypeSubsDump,
	Name:        "SubsDump",
	Description: "Movie and TV subtitles from your own SubsDump server, a self-hosted Subscene archive. The API key is only needed when the server sets one. Automatic downloads need a matching release and an IMDb ID or unambiguous title. Movies matched by title also need the year. Episodes must match individually.",
	Movies:      true,
	TV:          true,
	Fields:      []ProviderField{{Key: "endpoint", Label: "Server URL", Required: true}, {Key: "apiKey", Label: "API key", Secret: true}},
	open:        func(cfg Provider, client *http.Client) (provider, error) { return newSubsDump(cfg, client) },
}, {
	ID:          providerTypeWhisper,
	Name:        "Whisper",
	manualOnly:  true,
	Description: "Generate subtitles in Find using your own Whisper ASR webservice. Download sends the selected audio track to your server for transcription or translation into English. This can take hours. Test sends no audio. Enter an API key if your server requires one.",
	Movies:      true,
	TV:          true,
	Fields: []ProviderField{
		{Key: "endpoint", Label: "Server URL", Required: true},
		{Key: "apiKey", Label: "API key", Secret: true},
		{Key: "timeoutMinutes", Label: "Transcription timeout (minutes)", Default: strconv.Itoa(whisperTimeoutMinutes), allowSecretReuse: true},
	},
	open: func(cfg Provider, client *http.Client) (provider, error) { return newWhisper(cfg, client) },
}}

func providerType(id string) (ProviderType, bool) {
	for _, kind := range providerTypes {
		if kind.ID == id {
			return kind, true
		}
	}
	return ProviderType{}, false
}

// missing names the first required setting without a value.
func (t ProviderType) missing(settings map[string]string) string {
	for _, field := range t.Fields {
		if field.Required && strings.TrimSpace(settings[field.Key]) == "" {
			return field.Label
		}
	}
	return ""
}

func (t ProviderType) covers(kind string) bool {
	return kind == "" || (kind == KindMovie && t.Movies) || (kind == KindEpisode && t.TV)
}

// normalize trims, bounds, and defaults declared settings, dropping blanks and rejecting undeclared keys.
func (t ProviderType) normalize(settings map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for _, field := range t.Fields {
		value, limit := settings[field.Key], 512
		if !field.Secret {
			value, limit = strings.TrimSpace(value), maxPathBytes
		}
		if value == "" {
			value = field.Default
		}
		if len(value) > limit {
			return nil, fmt.Errorf("%w: %s %s is too long", ErrInvalid, t.Name, strings.ToLower(field.Label))
		}
		if value != "" {
			out[field.Key] = value
		}
	}
	for key := range settings {
		if !slices.ContainsFunc(t.Fields, func(field ProviderField) bool { return field.Key == key }) {
			return nil, fmt.Errorf("%w: %s has no setting %q", ErrInvalid, t.Name, truncate(key, 64))
		}
	}
	return out, nil
}

// view replaces secret settings with the names of those that are stored.
func (t ProviderType) view(item Provider) Provider {
	settings := map[string]string{}
	item.SecretsSet = nil
	for _, field := range t.Fields {
		value := item.Settings[field.Key]
		if value == "" {
			continue
		}
		if field.Secret {
			item.SecretsSet = append(item.SecretsSet, field.Key)
		} else {
			settings[field.Key] = value
		}
	}
	item.Settings = settings
	return item
}

// withSecrets fills blank secret settings from the stored provider; callers decide whether stored may be reused.
func (t ProviderType) withSecrets(item, stored Provider) Provider {
	settings := maps.Clone(item.Settings)
	if settings == nil {
		settings = map[string]string{}
	}
	for _, field := range t.Fields {
		if field.Secret && settings[field.Key] == "" && stored.Settings[field.Key] != "" {
			settings[field.Key] = stored.Settings[field.Key]
		}
	}
	item.Settings = settings
	return item
}

func (p Provider) sameSettings(other Provider) bool {
	return p.Type == other.Type && maps.Equal(p.Settings, other.Settings)
}

// sameConnection compares the type and all settings that may affect the destination.
func (t ProviderType) sameConnection(a, b Provider) bool {
	if a.Type != b.Type {
		return false
	}
	for _, field := range t.Fields {
		if !field.Secret && !field.allowSecretReuse && a.Settings[field.Key] != cmp.Or(b.Settings[field.Key], field.Default) {
			return false
		}
	}
	return true
}

// UnmarshalJSON folds the top-level OpenSubtitles fields of older rows and clients into Settings.
func (p *Provider) UnmarshalJSON(raw []byte) error {
	type plain Provider
	var legacy struct {
		plain
		Endpoint    string `json:"endpoint"`
		Username    string `json:"username"`
		Password    string `json:"password"`
		APIKey      string `json:"apiKey"`
		APIKeySet   bool   `json:"apiKeySet"`
		PasswordSet bool   `json:"passwordSet"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&legacy); err != nil {
		return err
	}
	*p = Provider(legacy.plain)
	for key, value := range map[string]string{"endpoint": legacy.Endpoint, "username": legacy.Username, "password": legacy.Password, "apiKey": legacy.APIKey} {
		if value == "" || p.Settings[key] != "" {
			continue
		}
		if p.Settings == nil {
			p.Settings = map[string]string{}
		}
		p.Settings[key] = value
	}
	if p.Type == "" {
		p.Type = providerTypeOpenSubtitles
	}
	return nil
}

func newProvider(cfg Provider, client *http.Client) (provider, error) {
	kind, ok := providerType(cfg.Type)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported provider type %q", ErrInvalid, truncate(cfg.Type, 64))
	}
	return kind.open(cfg, client)
}

type openSubtitles struct {
	id       string
	name     string
	endpoint string
	username string
	password string
	apiKey   string
	client   *http.Client

	mu    sync.Mutex
	token string
	until time.Time
}

func newOpenSubtitles(cfg Provider, client *http.Client) (*openSubtitles, error) {
	endpoint, err := providerEndpoint(cfg, openSubtitlesEndpoint)
	if err != nil {
		return nil, err
	}
	return &openSubtitles{
		id:       cfg.ID,
		name:     cfg.Name,
		endpoint: endpoint,
		username: strings.TrimSpace(cfg.Settings["username"]),
		password: cfg.Settings["password"],
		apiKey:   strings.TrimSpace(cfg.Settings["apiKey"]),
		client:   guardedClient(client),
	}, nil
}

// providerEndpoint validates a provider's endpoint setting, falling back to its default.
func providerEndpoint(cfg Provider, fallback string) (string, error) {
	endpoint := cmp.Or(strings.TrimSpace(cfg.Settings["endpoint"]), fallback)
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", fmt.Errorf("%w: provider endpoint must be an http(s) URL", ErrInvalid)
	}
	if len(endpoint) > maxPathBytes {
		return "", fmt.Errorf("%w: provider endpoint is too long", ErrInvalid)
	}
	return strings.TrimRight(endpoint, "/"), nil
}

// guardedClient copies a provider client with a finite timeout and the credential-safe redirect policy.
func guardedClient(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	guarded := *client
	if guarded.Transport == nil {
		guarded.Transport = http.DefaultTransport
	}
	guarded.Timeout = providerClientTimeout
	guarded.CheckRedirect = guardedRedirects(client.CheckRedirect)
	return &guarded
}

// accountLimiters paces each provider account across the short-lived clients built for every search and download.
var accountLimiters sync.Map

// keyedAPI is the request path of JSON API providers: optional header auth, per-account pacing, bounded bodies and typed errors.
type keyedAPI struct {
	provider string
	name     string
	endpoint string
	apiKey   string
	header   string
	prefix   string
	client   *http.Client
	limiter  *rate.Limiter
	// A status handler can return nil for an expected empty search response.
	status func(route string, response *http.Response) error
	// dailyQuota marks a provider whose HTTP 429 means the key's daily quota is spent.
	dailyQuota bool
	// headers are fixed request headers a site expects, such as those of its own search form.
	headers http.Header
}

func newKeyedAPI(provider string, cfg Provider, client *http.Client, fallback, header, prefix string, every time.Duration) (*keyedAPI, error) {
	endpoint, err := providerEndpoint(cfg, fallback)
	if err != nil {
		return nil, err
	}
	key, account := strings.TrimSpace(cfg.Settings["apiKey"]), endpoint
	if key != "" {
		account = key
	}
	// Keyless public APIs are paced per endpoint, keyed ones per account.
	limiterKey := sha256.Sum256([]byte(provider + "\x00" + account))
	limiter, _ := accountLimiters.LoadOrStore(limiterKey, rate.NewLimiter(rate.Every(every), 1))
	return &keyedAPI{
		provider: provider, name: cfg.Name, endpoint: endpoint, apiKey: key, header: header, prefix: prefix,
		client: guardedClient(client), limiter: limiter.(*rate.Limiter),
	}, nil
}

// get sends one paced GET to the endpoint and returns at most limit bytes of a successful body.
func (a *keyedAPI) get(ctx context.Context, route string, params url.Values, limit int) ([]byte, http.Header, error) {
	return a.send(ctx, http.MethodGet, route, params, nil, limit)
}

// send makes one paced request with an optional JSON payload; it never retries, so one-use requests are never repeated.
func (a *keyedAPI) send(ctx context.Context, method, route string, params url.Values, payload any, limit int) ([]byte, http.Header, error) {
	data, header, err := a.attempt(ctx, method, route, params, payload, limit)
	operations.ReportProvider("subtitles", a.name, err)
	return data, header, err
}

func (a *keyedAPI) attempt(ctx context.Context, method, route string, params url.Values, payload any, limit int) ([]byte, http.Header, error) {
	if err := a.limiter.Wait(ctx); err != nil {
		return nil, nil, fmt.Errorf("%s request waited for its rate limit: %w", a.provider, cmp.Or(ctx.Err(), context.DeadlineExceeded))
	}
	target := a.endpoint + route
	if len(params) > 0 {
		target += "?" + params.Encode()
	}
	var body io.Reader
	if form, ok := payload.(url.Values); ok {
		body = strings.NewReader(form.Encode())
	} else if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, errors.New("subtitles: provider request could not be built")
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, nil, errors.New("subtitles: provider request could not be built")
	}
	request.Header.Set("User-Agent", userAgent)
	for key, values := range a.headers {
		request.Header[key] = values
	}
	if _, ok := payload.(url.Values); ok {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if a.header != "" {
		request.Header.Set(a.header, a.prefix+a.apiKey)
	}
	response, err := a.client.Do(request)
	if err != nil {
		// Even a malformed redirect can quote a password, passkey, token or ticket from the query.
		if failure, ok := err.(*url.Error); ok && errors.Is(failure.Err, ErrUnsafe) {
			return nil, nil, fmt.Errorf("%s request failed: %w", a.provider, failure.Err)
		}
		if params.Has("username") || params.Has("password") || params.Has("passkey") || params.Has("token") || params.Has("ticket") {
			err = errors.New("provider connection failed")
		}
		return nil, nil, sanitizeProviderError(ctx, a.provider+" request failed", err, a.apiKey)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if a.status != nil {
			return nil, nil, a.status(route, response)
		}
		err := providerStatusError(a.provider, response, a.apiKey)
		var limit *limitError
		if a.dailyQuota && errors.As(err, &limit) {
			limit.kind = ErrQuota
		}
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil {
		return nil, nil, sanitizeProviderError(ctx, a.provider+" request failed", err, a.apiKey)
	}
	if len(data) > limit {
		return nil, nil, fmt.Errorf("%w: %s response exceeds %d bytes", ErrInvalid, a.provider, limit)
	}
	return data, response.Header, nil
}

func (a *keyedAPI) getJSON(ctx context.Context, route string, params url.Values, out any) error {
	return a.sendJSON(ctx, http.MethodGet, route, params, nil, out)
}

func (a *keyedAPI) sendJSON(ctx context.Context, method, route string, params url.Values, payload, out any) error {
	data, _, err := a.send(ctx, method, route, params, payload, searchBodyLimit)
	if err != nil || data == nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s returned an unreadable response", a.provider)
	}
	return nil
}

// download fetches a subtitle or archive with its attachment name.
func (a *keyedAPI) download(ctx context.Context, route string, params url.Values) (Downloaded, error) {
	data, header, err := a.get(ctx, route, params, downloadBodyLimit)
	if err != nil {
		return Downloaded{}, err
	}
	return Downloaded{Data: data, FileName: attachmentName(header)}, nil
}

// fetchLink downloads a file link from an API response without the account header.
// File links may be signed. Keep the URL out of errors and redirects to other hosts.
func (a *keyedAPI) fetchLink(ctx context.Context, link string) (Downloaded, *url.URL, error) {
	target, err := url.Parse(link)
	if err != nil || !a.trusted(target, true) {
		return Downloaded{}, nil, fmt.Errorf("%w: %s returned a download link outside its own site", ErrUnsafe, a.provider)
	}
	if err := a.limiter.Wait(ctx); err != nil {
		return Downloaded{}, nil, fmt.Errorf("%s download waited for its rate limit: %w", a.provider, cmp.Or(ctx.Err(), context.DeadlineExceeded))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return Downloaded{}, nil, errors.New("subtitles: the download request could not be built")
	}
	request.Header.Set("User-Agent", userAgent)
	client := *a.client
	client.Jar = nil
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= maxProviderRedirects {
			return errors.New("too many redirects")
		}
		next.Header.Del("Referer")
		if !a.trusted(next.URL, false) {
			return ErrUnsafe
		}
		return nil
	}
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, ErrUnsafe) {
			return Downloaded{}, nil, fmt.Errorf("%w: refusing a download redirect outside the provider's site", ErrUnsafe)
		}
		return Downloaded{}, nil, cmp.Or(ctx.Err(), fmt.Errorf("%s file request failed", a.provider))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusPaymentRequired || response.StatusCode == http.StatusNotAcceptable {
			return Downloaded{}, nil, statusOnlyError(a.provider, response)
		}
		return Downloaded{}, response.Request.URL, fmt.Errorf("%s download failed with HTTP %d", a.provider, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, downloadBodyLimit+1))
	if err != nil {
		return Downloaded{}, nil, sanitizeProviderError(ctx, a.provider+" download failed", err, a.apiKey)
	}
	if len(data) > downloadBodyLimit {
		return Downloaded{}, nil, fmt.Errorf("%w: provider subtitle exceeds %d bytes", ErrInvalid, downloadBodyLimit)
	}
	name := cmp.Or(attachmentName(response.Header), truncate(path.Base(response.Request.URL.Path), maxTextRunes))
	return Downloaded{Data: data, FileName: name}, response.Request.URL, nil
}

// Signed file responses and provider errors can echo credentials in arbitrary body fields.
func statusOnlyError(provider string, response *http.Response) error {
	return providerStatusError(provider, &http.Response{StatusCode: response.StatusCode, Header: response.Header, Body: http.NoBody})
}

// Custom endpoints are confined to their own origin. Official APIs also use dedicated file hosts.
func (a *keyedAPI) trusted(link *url.URL, upgrade bool) bool {
	base, err := url.Parse(a.endpoint)
	if err != nil || link.User != nil || (link.Scheme != "http" && link.Scheme != "https") {
		return false
	}
	if base.Scheme == "https" && link.Scheme == "http" && upgrade {
		link.Scheme = "https"
	}
	if sameOrigin(base, link) {
		return true
	}
	if base.Scheme != "https" || link.Scheme != "https" || link.Port() != "" {
		return false
	}
	if bucket, ok := officialFileBuckets[strings.ToLower(base.Host)]; ok {
		return strings.EqualFold(link.Host, bucket.Host) && path.Clean(link.Path) == link.Path && strings.HasPrefix(link.Path, bucket.Path)
	}
	parent, fileHost := officialFileDomains[strings.ToLower(base.Host)], strings.ToLower(link.Hostname())
	return parent != "" && (fileHost == parent || strings.HasSuffix(fileHost, "."+parent))
}

// officialFileBuckets names the one storage host and folder that serves files for an official API host on a shared storage service.
var officialFileBuckets = map[string]*url.URL{"api.subt.is": {Host: "yelhsmnvfyyjuamxbobs.supabase.co", Path: "/storage/v1/object/public/subtitles/"}}

// officialFileDomains names the site whose hosts serve files for each official API host.
var officialFileDomains = map[string]string{"api.assrt.net": "assrt.net", "api.betaseries.com": "betaseries.com", "kodi.titlovi.com": "titlovi.com"}

// attachmentName keeps the base name of a response's attachment for history.
func attachmentName(header http.Header) string {
	_, disposition, _ := mime.ParseMediaType(header.Get("Content-Disposition"))
	name := path.Base(strings.ReplaceAll(disposition["filename"], "\\", "/"))
	if name == "." || name == "/" {
		return ""
	}
	return truncate(name, maxTextRunes)
}

// guardedRedirects blocks cross-origin redirects for credentialled requests; Go only strips Authorization automatically.
func guardedRedirects(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(request *http.Request, via []*http.Request) error {
		if next != nil {
			if err := next(request, via); err != nil {
				return err
			}
		}
		if len(via) >= maxProviderRedirects {
			return errors.New("subtitles: too many provider redirects")
		}
		if len(via) > 0 && !sameOrigin(via[0].URL, request.URL) && carriesCredentials(via[0].Header) {
			return fmt.Errorf("%w: refusing a cross-origin provider redirect", ErrUnsafe)
		}
		return nil
	}
}

func carriesCredentials(header http.Header) bool {
	return header.Get("Api-Key") != "" || header.Get("Authorization") != "" || header.Get("X-Api-Key") != "" || header.Get("X-Subs-Api-Key") != "" || header.Get("X-BetaSeries-Key") != ""
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func (p *openSubtitles) ID() string   { return p.id }
func (p *openSubtitles) Name() string { return p.name }

func (p *openSubtitles) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	params := url.Values{}
	params.Set("languages", strings.Join(query.Languages, ","))
	params.Set("per_page", strconv.Itoa(boundedResults(query.Limit)))
	switch strings.ToLower(query.Type) {
	case KindEpisode:
		params.Set("type", "episode")
		if query.ParentIMDbID != "" {
			params.Set("parent_imdb_id", numericIMDb(query.ParentIMDbID))
		}
		if query.Season > 0 {
			params.Set("season_number", strconv.Itoa(query.Season))
		}
		if query.Episode > 0 {
			params.Set("episode_number", strconv.Itoa(query.Episode))
		}
	default:
		params.Set("type", "movie")
		if query.IMDbID != "" {
			params.Set("imdb_id", numericIMDb(query.IMDbID))
		}
		if query.Year > 0 {
			params.Set("year", strconv.Itoa(query.Year))
		}
	}
	if query.MovieHash != "" {
		params.Set("moviehash", query.MovieHash)
	}
	matchedBy := matchID
	if !params.Has("imdb_id") && !params.Has("parent_imdb_id") {
		matchedBy = matchTitle
		if query.Query == "" {
			return nil, fmt.Errorf("%w: a video title or IMDb ID is needed to search", ErrInvalid)
		}
		params.Set("query", query.Query)
	}
	var body osSearchResponse
	if err := p.do(ctx, http.MethodGet, "/subtitles?"+params.Encode(), nil, &body, true); err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(body.Data))
	for _, item := range body.Data {
		attributes := item.Attributes
		fileID, fileName := "", ""
		if len(attributes.Files) > 0 {
			fileID = attributes.Files[0].FileID.String()
			fileName = attributes.Files[0].FileName
		}
		if fileID == "" || fileID == "0" {
			continue
		}
		format := strings.ToLower(attributes.Format)
		if format == "" {
			format = string(sidecarFormats[strings.ToLower(path.Ext(fileName))])
		}
		matched := matchedBy
		if query.MovieHash != "" && attributes.MoviehashMatch {
			matched = matchHash
		}
		results = append(results, Result{
			ProviderID:   p.id,
			ProviderName: p.name,
			FileID:       fileID,
			SubtitleID:   attributes.SubtitleID.String(),
			Language:     attributes.Language,
			Format:       format,
			Forced:       attributes.ForeignPartsOnly,
			HI:           attributes.HearingImpaired,
			FPS:          attributes.FPS,
			Downloads:    attributes.DownloadCount,
			Rating:       attributes.Ratings,
			Release:      truncate(attributes.Release, maxTextRunes),
			FileName:     truncate(fileName, maxTextRunes),
			MatchedBy:    matched,
		})
	}
	return results, nil
}

func (p *openSubtitles) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if _, err := strconv.Atoi(fileID); err != nil {
		return Downloaded{}, fmt.Errorf("%w: an OpenSubtitles file ID is required", ErrInvalid)
	}
	var ticket osDownloadResponse
	if err := p.do(ctx, http.MethodPost, "/download", map[string]string{"file_id": fileID}, &ticket, true); err != nil {
		return Downloaded{}, err
	}
	if ticket.Link == "" {
		return Downloaded{}, errors.New("subtitles: the provider did not return a download link")
	}
	link, err := url.Parse(ticket.Link)
	if err != nil || (link.Scheme != "http" && link.Scheme != "https") || link.Host == "" {
		return Downloaded{}, errors.New("subtitles: the provider returned an unusable download link")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, ticket.Link, nil)
	if err != nil {
		return Downloaded{}, errors.New("subtitles: the download request could not be built")
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := p.client.Do(request)
	if err != nil {
		return Downloaded{}, sanitizeProviderError(ctx, "subtitles: download failed", err, p.secrets()...)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Downloaded{}, providerStatusError("OpenSubtitles", response, p.secrets()...)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, downloadBodyLimit+1))
	if err != nil {
		return Downloaded{}, sanitizeProviderError(ctx, "subtitles: download failed", err, p.secrets()...)
	}
	if len(data) > downloadBodyLimit {
		return Downloaded{}, fmt.Errorf("%w: provider subtitle exceeds %d bytes", ErrInvalid, downloadBodyLimit)
	}
	return Downloaded{
		Data:      data,
		FileName:  truncate(ticket.FileName, maxTextRunes),
		Remaining: ticket.Remaining,
		Requests:  ticket.Requests,
		ResetAt:   ticket.ResetTimeUTC,
	}, nil
}

func (p *openSubtitles) Test(ctx context.Context) (string, error) {
	if p.username != "" {
		if err := p.login(ctx, false); err != nil {
			return "", err
		}
		return "signed in as " + truncate(p.username, 64), nil
	}
	params := url.Values{}
	params.Set("query", "constellarr")
	params.Set("languages", "en")
	params.Set("per_page", "1")
	var body osSearchResponse
	if err := p.do(ctx, http.MethodGet, "/subtitles?"+params.Encode(), nil, &body, false); err != nil {
		return "", err
	}
	return "API key accepted without user credentials", nil
}

// login fetches a bearer token once and reuses it until it approaches expiry.
func (p *openSubtitles) login(ctx context.Context, force bool) error {
	p.mu.Lock()
	if !force && p.token != "" && time.Now().Before(p.until) {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()
	payload, err := json.Marshal(map[string]string{"username": p.username, "password": p.password})
	if err != nil {
		return errors.New("subtitles: sign-in request could not be built")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint+"/login", bytes.NewReader(payload))
	if err != nil {
		return errors.New("subtitles: sign-in request could not be built")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Api-Key", p.apiKey)
	response, err := p.client.Do(request)
	if err != nil {
		return sanitizeProviderError(ctx, "OpenSubtitles sign-in failed", err, p.secrets()...)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return providerStatusError("OpenSubtitles", response, p.secrets()...)
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&body); err != nil || body.Token == "" {
		return errors.New("OpenSubtitles sign-in returned no token")
	}
	p.mu.Lock()
	p.token, p.until = body.Token, time.Now().Add(tokenLifetime)
	p.mu.Unlock()
	return nil
}

func (p *openSubtitles) bearer(ctx context.Context) (string, error) {
	if p.username == "" {
		return "", nil
	}
	if err := p.login(ctx, false); err != nil {
		return "", err
	}
	p.mu.Lock()
	token := p.token
	p.mu.Unlock()
	if token == "" {
		return "", errors.New("OpenSubtitles sign-in returned no token")
	}
	return token, nil
}

// do performs one bounded provider request, refreshing an expired token once.
func (p *openSubtitles) do(ctx context.Context, method, path string, payload any, out any, auth bool) error {
	err := p.doAttempt(ctx, method, path, payload, out, auth, false)
	operations.ReportProvider("subtitles", p.name, err)
	return err
}

func (p *openSubtitles) doAttempt(ctx context.Context, method, path string, payload any, out any, auth, retried bool) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return errors.New("subtitles: provider request could not be built")
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, p.endpoint+path, body)
	if err != nil {
		return errors.New("subtitles: provider request could not be built")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Api-Key", p.apiKey)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if auth {
		token, err := p.bearer(ctx)
		if err != nil {
			return err
		}
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
	}
	response, err := p.client.Do(request)
	if err != nil {
		return sanitizeProviderError(ctx, "OpenSubtitles request failed", err, p.secrets()...)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized && auth && p.username != "" && !retried {
		// One forced re-login recovers a token revoked between requests.
		if err := p.login(ctx, true); err != nil {
			return err
		}
		return p.doAttempt(ctx, method, path, payload, out, auth, true)
	}
	if response.StatusCode != http.StatusOK {
		return providerStatusError("OpenSubtitles", response, p.secrets()...)
	}
	if out == nil {
		io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, searchBodyLimit)).Decode(out); err != nil {
		return errors.New("OpenSubtitles returned an unreadable response")
	}
	return nil
}

// limitError is a provider quota or rate-limit refusal; reset is when it lifts, or zero when the provider did not say.
type limitError struct {
	kind    error
	message string
	reset   time.Time
	wait    time.Duration
}

func (e *limitError) Error() string { return e.kind.Error() + ": " + e.message }
func (e *limitError) Unwrap() error { return e.kind }

// providerStatusError maps provider failures to typed, credential-free errors; a quota error code marks a daily limit.
func providerStatusError(provider string, response *http.Response, secrets ...string) error {
	status := response.StatusCode
	message, code, reset := readProviderMessage(response)
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	message = truncate(strings.Join(strings.Fields(message), " "), 200)
	switch {
	case code == "quota_exceeded" || status == http.StatusTooManyRequests || status == http.StatusPaymentRequired || status == http.StatusNotAcceptable:
		limit := &limitError{kind: ErrQuota, message: message, reset: reset}
		if status == http.StatusTooManyRequests && !strings.Contains(code, "quota") {
			limit.kind = ErrRateLimited
		}
		if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 {
			limit.wait = time.Duration(seconds) * time.Second
		} else if at, err := http.ParseTime(response.Header.Get("Retry-After")); err == nil && limit.reset.IsZero() {
			limit.reset = at
		}
		return limit
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("%w: %s rejected the API key or credentials: %s", ErrNotConfigured, provider, message)
	default:
		return fmt.Errorf("%s request failed with HTTP %d: %s", provider, status, message)
	}
}

// readProviderMessage reads a top-level message, an error string, or an error object with a code.
func readProviderMessage(response *http.Response) (string, string, time.Time) {
	var body struct {
		Message string          `json:"message"`
		Reset   string          `json:"reset_time_utc"`
		Error   json.RawMessage `json:"error"`
		Detail  json.RawMessage `json:"detail"`
	}
	var detail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 32<<10))
	if err == nil && json.Unmarshal(raw, &body) == nil && len(body.Error) > 0 && json.Unmarshal(body.Error, &detail.Message) != nil {
		_ = json.Unmarshal(body.Error, &detail)
	}
	var text string
	_ = json.Unmarshal(body.Detail, &text)
	message := cmp.Or(body.Message, detail.Message, text)
	if strings.TrimSpace(message) == "" {
		message = http.StatusText(response.StatusCode)
	}
	reset, _ := db.ParseTime(strings.TrimSpace(body.Reset))
	return message, strings.ToLower(detail.Code), reset.UTC()
}

// secrets returns configured secrets so upstream error text can never echo them.
func (p *openSubtitles) secrets() []string {
	out := []string{}
	if p.apiKey != "" {
		out = append(out, p.apiKey)
	}
	if p.password != "" {
		out = append(out, p.password)
	}
	return out
}

func sanitizeProviderError(ctx context.Context, prefix string, err error, secrets ...string) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", prefix, ctx.Err())
	}
	message := err.Error()
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 300 {
		message = message[:300]
	}
	return fmt.Errorf("%s: %s", prefix, message)
}

func boundedResults(limit int) int {
	if limit <= 0 {
		return 40
	}
	if limit > maxSearchResults {
		return maxSearchResults
	}
	return limit
}

// movieHash is the OpenSubtitles file hash: the size plus the little-endian 64-bit word sums of the first and last 64 KiB.
func movieHash(file io.ReaderAt, size int64) string {
	const chunk = 64 << 10
	if size < chunk {
		return ""
	}
	sum, buffer := uint64(size), make([]byte, chunk)
	for _, offset := range []int64{0, size - chunk} {
		if _, err := file.ReadAt(buffer, offset); err != nil {
			return ""
		}
		for i := 0; i < chunk; i += 8 {
			sum += binary.LittleEndian.Uint64(buffer[i:])
		}
	}
	return fmt.Sprintf("%016x", sum)
}

// numericIMDb converts tt0133093 to the numeric identifier OpenSubtitles expects.
func numericIMDb(id string) string {
	digits := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(id)), "tt")
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return "0"
	}
	return digits
}

const (
	matchHash    = "hash"
	matchRelease = "release"
	matchTitle   = "title"
	// matchID marks a provider result found or verified by IMDb ID, or by its exact release file name, before scoring names how it matched the release.
	matchID = "id"
)

// videoRelease is what results are matched against: the video file name's release details and its probed frame rate.
type videoRelease struct {
	quality.Details
	FPS float64
}

func (v videoRelease) fpsConflict(fps float64) bool {
	return v.FPS > 0 && fps > 0 && math.Abs(v.FPS-fps) > 0.05
}

// scoreResult rates a result from 0 to 100 against a wanted variant and the video on disk, and says why it matched.
// Language and variant gate the result, a hash match is certain, release agreement earns most points, and popularity breaks ties.
func scoreResult(want LanguagePreference, video videoRelease, result Result) (int, string) {
	language, ok := NormalizeLanguage(result.Language)
	if !ok {
		return -1, ""
	}
	haveBase, haveRegion, _ := strings.Cut(strings.ToLower(language), "-")
	wantBase, wantRegion, _ := strings.Cut(strings.ToLower(want.Code), "-")
	if haveBase != wantBase || (haveRegion != "" && wantRegion != "" && haveRegion != wantRegion) {
		return -1, ""
	}
	if result.Forced != want.Forced || !hearingAllows(want.HearingImpaired, result.HI) {
		return -1, ""
	}
	if result.MatchedBy == matchHash {
		return 100, matchHash
	}
	score := 29
	if haveRegion == wantRegion {
		score += 4
	}
	if want.HearingImpaired == HearingPrefer && result.HI {
		score += 10
	}
	return scoreRelease(video, result, score)
}

func scoreRelease(video videoRelease, result Result, score int) (int, string) {
	switch strings.ToLower(result.Format) {
	case "", "srt":
		score += 4
	case "vtt", "webvtt":
		score += 3
	case "ass", "ssa":
		score += 2
	}
	have := quality.Parse(cmp.Or(result.Release, strings.TrimSuffix(result.FileName, path.Ext(result.FileName))))
	agreed := 0
	for _, field := range []struct {
		same   bool
		points int
	}{
		{video.Group != "" && strings.EqualFold(video.Group, have.Group), 25},
		{video.Source != "" && video.Source == have.Source, 15},
		{video.Resolution > 0 && video.Resolution == have.Resolution, 10},
		{video.Edition != "" && video.Edition == have.Edition, 10},
	} {
		if field.same {
			score += field.points
			agreed++
		}
	}
	// A different cut or frame rate means different timing, whatever else agrees.
	if video.Edition != have.Edition {
		score -= 40
	}
	if video.fpsConflict(result.FPS) {
		score -= 40
	}
	matchedBy := matchTitle
	if agreed > 0 {
		matchedBy = matchRelease
	}
	return max(0, min(99, score)), matchedBy
}

type osSearchResponse struct {
	TotalPages int `json:"total_pages"`
	TotalCount int `json:"total_count"`
	Data       []struct {
		Attributes struct {
			SubtitleID       flexString `json:"subtitle_id"`
			Language         string     `json:"language"`
			DownloadCount    int        `json:"download_count"`
			HearingImpaired  bool       `json:"hearing_impaired"`
			ForeignPartsOnly bool       `json:"foreign_parts_only"`
			Format           string     `json:"format"`
			FPS              float64    `json:"fps"`
			Ratings          float64    `json:"ratings"`
			Release          string     `json:"release"`
			MoviehashMatch   bool       `json:"moviehash_match"`
			Files            []struct {
				FileID   flexInt `json:"file_id"`
				FileName string  `json:"file_name"`
			} `json:"files"`
		} `json:"attributes"`
	} `json:"data"`
}

type osDownloadResponse struct {
	Link         string `json:"link"`
	FileName     string `json:"file_name"`
	Requests     int    `json:"requests"`
	Remaining    int    `json:"remaining"`
	ResetTimeUTC string `json:"reset_time_utc"`
	Message      string `json:"message"`
}

// flexString accepts provider fields that may be a string or a number.
type flexString string

func (f *flexString) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(string(raw), `"`)
	if string(raw) == "null" {
		*f = ""
		return nil
	}
	*f = flexString(text)
	return nil
}

func (f flexString) String() string { return string(f) }

// flexInt accepts provider fields that may be a number or a numeric string.
type flexInt int

func (f *flexInt) UnmarshalJSON(raw []byte) error {
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		text := strings.Trim(string(raw), `"`)
		parsed, convErr := strconv.Atoi(text)
		if convErr != nil {
			*f = 0
			return nil
		}
		*f = flexInt(parsed)
		return nil
	}
	parsed, err := number.Int64()
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexInt(parsed)
	return nil
}

func (f flexInt) String() string { return strconv.Itoa(int(f)) }

// prepareDownload runs after every provider download: it picks the archive member that fits the video,
// then decodes the subtitle to UTF-8 and validates it.
func prepareDownload(downloaded Downloaded, video Video, request DownloadRequest) (Downloaded, error) {
	if downloaded.scriptLanguage != "" {
		if request.Language != "" && !languageMatches(downloaded.scriptLanguage, request.Language) {
			return Downloaded{}, fmt.Errorf("%w: subtitle script does not match the requested language", ErrInvalid)
		}
		request.Language = downloaded.scriptLanguage
	}
	members, err := archiveMembers(downloaded.Data)
	if err != nil {
		return Downloaded{}, err
	}
	if members != nil {
		if language := downloaded.memberLanguage; language != "" {
			if request.Language != "" && !languageMatches(language, request.Language) {
				return Downloaded{}, fmt.Errorf("%w: archive language does not match the request", ErrInvalid)
			}
			request.Language = language
			members = slices.DeleteFunc(members, func(member archiveMember) bool {
				_, track := subtitleParts(video.Path, member.name)
				return !languageMatches(track.Language, language)
			})
		}
		member, err := pickMember(members, video, request)
		if err != nil {
			return Downloaded{}, err
		}
		downloaded.Data, downloaded.FileName = member.data, truncate(member.name, maxTextRunes)
	}
	data, err := DecodeSubtitle(downloaded.Data, request.Language)
	if err != nil {
		return Downloaded{}, err
	}
	parsed, err := ParseDocument(data)
	if err != nil {
		return Downloaded{}, err
	}
	downloaded.Data, downloaded.Format = data, parsed.Format
	return downloaded, nil
}

// keepMember narrows an archive to the member a search matched by name, failing if the archive no longer has it.
func keepMember(downloaded Downloaded, name string) (Downloaded, error) {
	members, err := archiveMembers(downloaded.Data)
	if err != nil {
		return Downloaded{}, err
	}
	for _, member := range members {
		if member.name == name {
			downloaded.Data, downloaded.FileName = member.data, truncate(member.name, maxTextRunes)
			return downloaded, nil
		}
	}
	return Downloaded{}, fmt.Errorf("%w: the subtitle archive no longer has %s", ErrInvalid, truncate(name, 120))
}

var serbianScript = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(lat|latn|latinica|cyr|cir|cyrl|cirilica|ćirilica|ћир|ћирилица)(?:$|[^\p{L}\p{N}])`)

type archiveMember struct {
	name string
	data []byte
}

func archiveKind(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")), bytes.HasPrefix(data, []byte("PK\x05\x06")):
		return "zip"
	case bytes.HasPrefix(data, []byte("Rar!\x1a\x07")):
		return "rar"
	case bytes.HasPrefix(data, []byte("7z\xbc\xaf\x27\x1c")), bytes.HasPrefix(data, []byte("\x1f\x8b")):
		return "other"
	}
	return ""
}

// archiveMembers reads the subtitle members of a ZIP or RAR payload in memory, or returns nil for a bare file.
func archiveMembers(data []byte) ([]archiveMember, error) {
	unpacked := &unpackedArchive{}
	switch archiveKind(data) {
	case "zip":
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("%w: the subtitle ZIP archive is damaged", ErrInvalid)
		}
		for _, file := range archive.File {
			if file.Flags&1 != 0 {
				return nil, fmt.Errorf("%w: the subtitle archive is encrypted", ErrInvalid)
			}
			if err := unpacked.add(file.Name, int64(file.UncompressedSize64), file.Mode().IsRegular(), file.Open); err != nil {
				return nil, err
			}
		}
	case "rar":
		archive, err := rardecode.NewReader(bytes.NewReader(data), rardecode.MaxDictionarySize(maxArchiveBytes))
		if err != nil {
			return nil, rarError(err)
		}
		for {
			header, err := archive.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, rarError(err)
			}
			if header.Encrypted {
				return nil, rarError(rardecode.ErrArchivedFileEncrypted)
			}
			if header.UnKnownSize {
				return nil, fmt.Errorf("%w: the subtitle archive has a member of unknown size", ErrInvalid)
			}
			regular := !header.IsDir && header.Mode().IsRegular() && header.LinkType == rardecode.LinkTypeNone
			if err := unpacked.add(header.Name, header.UnPackedSize, regular, func() (io.ReadCloser, error) { return io.NopCloser(archive), nil }); err != nil {
				return nil, err
			}
		}
	case "other":
		return nil, fmt.Errorf("%w: only ZIP and RAR subtitle archives are supported", ErrInvalid)
	default:
		return nil, nil
	}
	if len(unpacked.members) == 0 {
		return nil, fmt.Errorf("%w: the subtitle archive has no .srt, .vtt, .ass or .ssa file", ErrInvalid)
	}
	return unpacked.members, nil
}

func rarError(err error) error {
	if errors.Is(err, rardecode.ErrArchiveEncrypted) || errors.Is(err, rardecode.ErrArchivedFileEncrypted) {
		return fmt.Errorf("%w: the subtitle archive is encrypted", ErrInvalid)
	}
	return fmt.Errorf("%w: the subtitle RAR archive is damaged or unsupported", ErrInvalid)
}

type unpackedArchive struct {
	members []archiveMember
	count   int
	total   int64
}

// Check every member, including attachments that will not be kept.
func (u *unpackedArchive) add(name string, size int64, regular bool, open func() (io.ReadCloser, error)) error {
	if u.count++; u.count > maxArchiveMembers {
		return fmt.Errorf("%w: the subtitle archive has more than %d files", ErrInvalid, maxArchiveMembers)
	}
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := strings.ToLower(path.Ext(base))
	if slices.Contains([]string{".zip", ".rar", ".7z", ".tar", ".gz", ".tgz", ".bz2", ".xz"}, ext) {
		return fmt.Errorf("%w: nested archives are not supported (%s)", ErrInvalid, truncate(base, 120))
	}
	if size < 0 || size > maxSubtitleBytes {
		return fmt.Errorf("%w: %s in the subtitle archive exceeds %d bytes", ErrInvalid, truncate(base, 120), maxSubtitleBytes)
	}
	u.total += size
	if u.total > maxArchiveBytes {
		return fmt.Errorf("%w: the subtitle archive unpacks to more than %d MiB", ErrInvalid, maxArchiveBytes>>20)
	}
	if !regular {
		return nil
	}
	body, err := open()
	if err != nil {
		return fmt.Errorf("%w: the subtitle archive could not be read", ErrInvalid)
	}
	defer body.Close()
	_, subtitle := sidecarFormats[ext]
	keep := subtitle && !strings.HasPrefix(base, ".") && !strings.Contains(name, "__MACOSX")
	limit := size + 1
	if !keep {
		limit = min(limit, 6) // Only the archive signature is needed.
	}
	data, err := io.ReadAll(io.LimitReader(body, limit))
	if err != nil {
		return fmt.Errorf("%w: the subtitle archive could not be read", ErrInvalid)
	}
	if int64(len(data)) > size {
		return fmt.Errorf("%w: %s exceeds its declared size", ErrInvalid, truncate(base, 120))
	}
	if archiveKind(data) != "" {
		return fmt.Errorf("%w: nested archives are not supported (%s)", ErrInvalid, truncate(base, 120))
	}
	if keep {
		u.members = append(u.members, archiveMember{name: base, data: data})
	}
	return nil
}

// pickMember keeps an episode's own SxxEyy subtitle, then prefers the member whose name best matches the video release.
func pickMember(members []archiveMember, video Video, request DownloadRequest) (archiveMember, error) {
	if video.Kind == KindEpisode && video.Episode > 0 {
		var matched []archiveMember
		otherEpisode := false
		for _, member := range members {
			identity, ok := library.ParseEpisode(strings.TrimSuffix(member.name, path.Ext(member.name)))
			if ok && identity.Season == video.Season && slices.Contains(identity.Numbers, video.Episode) {
				matched = append(matched, member)
			} else if ok {
				otherEpisode = true
			}
		}
		if len(matched) == 0 && (otherEpisode || len(members) > 1) {
			return archiveMember{}, fmt.Errorf("%w: the subtitle archive has no subtitle for S%02dE%02d", ErrInvalid, video.Season, video.Episode)
		}
		if len(matched) > 0 {
			members = matched
		}
	}
	name := path.Base(filepath.ToSlash(video.Path))
	stem := strings.TrimSuffix(name, path.Ext(name))
	release := videoRelease{Details: quality.Parse(stem)}
	serbianScriptRequested := request.Language == "sr-Latn" || request.Language == "sr-Cyrl"
	var best archiveMember
	bestScore := -1
	for _, member := range members {
		title, track := subtitleParts(name, member.name)
		if serbianScriptRequested {
			if script := firstGroup(serbianScript, member.name); script != "" {
				if strings.HasPrefix(strings.ToLower(script), "lat") != (request.Language == "sr-Latn") {
					continue
				}
				track.Language = request.Language
			}
		}
		if track.Forced && !request.Forced {
			continue
		}
		if track.Language == "sdh" && request.Language != "sdh" {
			track.Language, track.HI = "", true
		}
		tagged := track.Language != "" && request.Language != ""
		if tagged && !languageMatches(track.Language, request.Language) && !languageMatches(request.Language, track.Language) {
			// Release tokens like AAC, DTS, DV and even title words can also be ISO language codes.
			if len(track.Language) != 3 && track.Language != "dv" {
				continue
			}
			tagged = false
		}
		score, _ := scoreRelease(release, Result{Release: title, Format: string(track.Format)}, 25)
		if strings.EqualFold(title, stem) {
			score += 100
		}
		if tagged {
			score += 200
			// A generic .sr file can match the video stem exactly but use the wrong script.
			if serbianScriptRequested && track.Language == request.Language {
				score += 200
			} else if track.Language == request.Language {
				score += 4
			}
		}
		if track.Forced == request.Forced && track.HI == request.HI {
			score += 400
		}
		if score > bestScore {
			best, bestScore = member, score
		}
	}
	if bestScore < 0 {
		return archiveMember{}, fmt.Errorf("%w: the subtitle archive has no matching language or variant", ErrInvalid)
	}
	return best, nil
}
