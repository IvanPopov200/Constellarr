package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func newTestPrijevodi(t *testing.T, handler http.HandlerFunc) *prijevodi {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newPrijevodi(Provider{ID: "prijevodi", Name: "Prijevodi-Online", Type: providerTypePrijevodi,
		Settings: map[string]string{"endpoint": server.URL + "/api/v1", "apiKey": "po_" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

// prijevodiCatalog serves the sanitized catalog fixtures; listing overrides the movie translation list.
func prijevodiCatalog(t *testing.T, w http.ResponseWriter, r *http.Request, listing string) bool {
	t.Helper()
	if r.Header.Get("Authorization") != "Bearer po_"+t.Name() {
		t.Errorf("%s must carry the bearer key", r.URL.Path)
	}
	query := r.URL.Query()
	switch {
	case r.URL.Path == "/api/v1/movies" && query.Get("search") == "Film":
		serveFixture(t, w, "prijevodionline/movies.json")
	case r.URL.Path == "/api/v1/series" && query.Get("search") == "Show":
		serveFixture(t, w, "prijevodionline/series.json")
	case r.URL.Path == "/api/v1/series/7/episodes":
		serveFixture(t, w, "prijevodionline/episodes.json")
	case r.URL.Path == "/api/v1/translations/movies" && query.Get("movieId") == "42" && query.Get("perPage") == "100":
		w.Write([]byte(listing))
	case r.URL.Path == "/api/v1/translations/series" && query.Get("episodeId") == "7023" && query.Get("perPage") == "100":
		serveFixture(t, w, "prijevodionline/episode_translations.json")
	default:
		return false
	}
	return true
}

func fixtureText(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPrijevodiListsOnlyFreeOrBoughtTranslationsForTheVerifiedTitle(t *testing.T) {
	listing := fixtureText(t, "prijevodionline/movie_translations.json")
	provider := newTestPrijevodi(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !prijevodiCatalog(t, w, r, listing) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0000042", Languages: []string{"hr", "sr", "bs"}})
	if err != nil {
		t.Fatal(err)
	}
	// Paid (502), revoked (504), unapproved (505), unpriced (506) and mixed-language (508) rows are left out; machine translations stay manual.
	if got := resultKeys(movie); got != "movie-501:hr:auto movie-503:sr-Cyrl:auto movie-507:bs" {
		t.Fatalf("movie results = %s", got)
	}
	if first := movie[0]; !first.HI || first.FPS != 23.976 || first.Release != "Film.2020.1080p.WEB-DL-GRP" || first.MatchedBy != matchID || first.Downloads != 7 {
		t.Fatalf("first movie result = %+v", first)
	}
	if latin, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0000042", Languages: []string{"sr-Latn"}}); err != nil || len(latin) != 0 {
		t.Fatalf("Latin search included Cyrillic results: %+v, %v", latin, err)
	}
	// Without an IMDb ID the exact title and year still identify the movie; another year finds nothing.
	if byTitle, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"hr"}}); err != nil || resultKeys(byTitle) != "movie-501:hr:auto" {
		t.Fatalf("title and year search = %+v, %v", byTitle, err)
	}
	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2021, Languages: []string{"hr"}}); err != nil || len(none) != 0 {
		t.Fatalf("another year = %+v, %v", none, err)
	}
	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"de"}}); err != nil || len(none) != 0 {
		t.Fatalf("unsupported language = %+v, %v", none, err)
	}

	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show", Year: 2019, ParentIMDbID: "tt0000007", Season: 2, Episode: 3, Languages: []string{"sr", "hr"}})
	if err != nil {
		t.Fatal(err)
	}
	// 603 names another episode and 604 belongs to another one.
	if got := resultKeys(episode); got != "series-601:sr-Latn:auto series-602:hr:auto" || episode[0].Release != "Show.S02E03.720p.HDTV-GRP" {
		t.Fatalf("episode results = %s %+v", got, episode)
	}
}

func TestPrijevodiDownloadsOnlyAfterConfirmingTheTranslationIsFree(t *testing.T) {
	listing := fixtureText(t, "prijevodionline/movie_translations.json")
	tickets, downloads, refusal, deliverFails := 0, 0, "", false
	var charge, redirect bool
	provider := newTestPrijevodi(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case prijevodiCatalog(t, w, r, listing):
		case r.URL.Path == "/api/v1/translations/movies/501", r.URL.Path == "/api/v1/translations/movies/502", r.URL.Path == "/api/v1/translations/movies/506":
			w.Write([]byte(strings.Replace(fixtureText(t, "prijevodionline/movie_detail_501.json"), `"id":501`, `"id":`+strings.TrimPrefix(r.URL.Path, "/api/v1/translations/movies/"), 1)))
		case r.URL.Path == "/api/v1/translations/movies/999":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"Translation/NotFound","message":"Translation with ID 999 not found"}}`))
		case r.URL.Path == "/api/v1/downloads/ticket" && r.Method == http.MethodPost:
			tickets++
			var body map[string]any
			raw, _ := io.ReadAll(r.Body)
			if json.Unmarshal(raw, &body) != nil || len(body) != 2 || body["section"] != "movie" || string(raw) != `{"section":"movie","translationIds":[501]}` {
				t.Errorf("ticket body = %s", raw)
			}
			if redirect {
				http.Redirect(w, r, "/api/v1/downloads/ticket", http.StatusTemporaryRedirect)
				return
			}
			if charge {
				w.Write([]byte(`{"download":{"outcome":"ticket","ticket":"unexpected","tokensSpent":1}}`))
				return
			}
			if refusal != "" {
				w.Write([]byte(`{"download":{"outcome":"refused","refusal":` + refusal + `}}`))
				return
			}
			w.Write([]byte(`{"download":{"outcome":"ticket","ticket":"one-use-ticket-` + t.Name() + `"}}`))
		case r.URL.Path == "/api/v1/translations/movies/501/download":
			downloads++
			if r.URL.Query().Get("ticket") != "one-use-ticket-"+t.Name() {
				t.Errorf("download ticket = %q", r.URL.RawQuery)
			}
			if deliverFails {
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte(`{"error":{"code":"Tracking/TicketInvalid","message":"ticket ` + r.URL.RawQuery + ` used"}}`))
				return
			}
			w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL-GRP.srt.zip"`)
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.srt", data: []byte(testSRT)}))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	downloaded, err := provider.Download(ctx, "movie-501")
	if err != nil || tickets != 1 || downloads != 1 || downloaded.FileName != "Film.2020.1080p.WEB-DL-GRP.srt.zip" {
		t.Fatalf("download = %q, %v after %d tickets and %d downloads", downloaded.FileName, err, tickets, downloads)
	}
	if prepared, err := prepareDownload(downloaded, Video{Kind: KindMovie, Path: "Film.2020.1080p.WEB-DL-GRP.mkv"}, DownloadRequest{Language: "hr"}); err != nil || string(prepared.Data) != testSRT {
		t.Fatalf("prepared = %q, %v", prepared.Data, err)
	}

	// A forged or stale ID for a paid, unpriced, revoked or unlisted translation never reaches the ticket route.
	for fileID, want := range map[string]error{"movie-502": ErrConflict, "movie-506": ErrConflict, "movie-999": ErrNotFound, "movie-0": ErrInvalid, "film-501": ErrInvalid} {
		if _, err := provider.Download(ctx, fileID); !errors.Is(err, want) {
			t.Fatalf("%s download error = %v, want %v", fileID, err, want)
		}
	}
	listing = strings.Replace(listing, `"isRevoked":false},
{"id":502`, `"isRevoked":true},
{"id":502`, 1)
	if _, err := provider.Download(ctx, "movie-501"); !errors.Is(err, ErrConflict) {
		t.Fatalf("revoked download error = %v", err)
	}
	listing = strings.Replace(listing, `"isRevoked":true},
{"id":502`, `"isRevoked":false},
{"id":502`, 1)
	listing = strings.Replace(listing, `"behindTokens":false,"price":null,"isPurchased":false,"isRevoked":false},
{"id":502`, `"behindTokens":true,"price":2,"isPurchased":false,"isRevoked":false},
{"id":502`, 1)
	if _, err := provider.Download(ctx, "movie-501"); !errors.Is(err, ErrConflict) || tickets != 1 {
		t.Fatalf("translation that turned paid: %v after %d tickets", err, tickets)
	}
	listing = fixtureText(t, "prijevodionline/movie_translations.json")

	refusal = `{"reason":"cooldown","retryAfterSeconds":30}`
	var limit *limitError
	if _, err := provider.Download(ctx, "movie-501"); !errors.Is(err, ErrRateLimited) || !errors.As(err, &limit) || limit.wait.Seconds() != 30 || downloads != 1 {
		t.Fatalf("cooldown = %v", err)
	}
	refusal = `{"reason":"captcha_required","provider":"x","siteKey":"y"}`
	if _, err := provider.Download(ctx, "movie-501"); err == nil || !strings.Contains(err.Error(), "browser check") {
		t.Fatalf("captcha refusal = %v", err)
	}

	refusal, charge, tickets = "", true, 0
	if _, err := provider.Download(ctx, "movie-501"); !errors.Is(err, ErrQuota) || tickets != 1 || downloads != 1 {
		t.Fatalf("unexpected charge = %v after %d tickets and %d downloads", err, tickets, downloads)
	}
	charge, redirect, tickets = false, true, 0
	if _, err := provider.Download(ctx, "movie-501"); !errors.Is(err, ErrUnsafe) || tickets != 1 {
		t.Fatalf("ticket redirect = %v after %d tickets", err, tickets)
	}
	redirect = false

	// A rejected ticket is not requested again or replayed, and the error never quotes it.
	refusal, deliverFails, tickets, downloads = "", true, 0, 0
	if _, err := provider.Download(ctx, "movie-501"); err == nil || strings.Contains(err.Error(), "one-use-ticket") || tickets != 1 || downloads != 1 {
		t.Fatalf("failed delivery = %v after %d tickets and %d downloads", err, tickets, downloads)
	}
}

func TestPrijevodiTestNeedsAMemberKeyWithDownloadPermission(t *testing.T) {
	body := "prijevodionline/auth_me.json"
	provider := newTestPrijevodi(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/api/v1/auth/me":
			t.Errorf("unexpected request %s", r.URL)
		case body == "":
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"Auth/InvalidApiKey","message":"bad key ` + r.Header.Get("Authorization") + `"}}`))
		default:
			serveFixture(t, w, body)
		}
	})
	ctx := context.Background()
	if message, err := provider.Test(ctx); err != nil || !strings.Contains(message, "free and already bought") {
		t.Fatalf("member test = %q, %v", message, err)
	}
	for _, body = range []string{"prijevodionline/auth_anonymous.json", ""} {
		if _, err := provider.Test(ctx); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "po_") {
			t.Fatalf("%q test error = %v", body, err)
		}
	}
	if _, err := newPrijevodi(Provider{Type: providerTypePrijevodi, Settings: map[string]string{"apiKey": "not-a-key"}}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed key error = %v", err)
	}
}
