package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// newTestSubtis serves fixtures by request path; unlisted lookups answer the API's JSON miss.
func newTestSubtis(t *testing.T, routes map[string]string, calls *[]string) *subtis {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls = append(*calls, r.URL.Path)
		switch name, ok := routes[r.URL.Path]; {
		case ok && strings.HasSuffix(name, ".json"):
			serveFixture(t, w, name)
		case r.URL.Path == "/subtitle/link/4031":
			http.Redirect(w, r, "/storage/film.srt", http.StatusFound)
		case r.URL.Path == "/subtitle/link/4032":
			http.Redirect(w, r, "https://elsewhere.example/film.srt", http.StatusFound)
		case r.URL.Path == "/storage/film.srt":
			w.Write([]byte(testSRT))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"Subtitle not found for file name"}`))
		}
	}))
	t.Cleanup(server.Close)
	provider, err := newSubtis(Provider{ID: "subtis", Name: "Subtis", Type: providerTypeSubtis, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubtisCascadeTrustsOnlyHashesAndExactVerifiedFiles(t *testing.T) {
	const name = "Film (2020) [WEBDL-1080p].mkv"
	movie := SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"es-MX"}, VideoName: "Film (2020) [WEBDL-1080p]",
		fileName: name, fileSize: 1234, MovieHash: "0123456789abcdef"}
	hash, size, byName, alternative := "/subtitle/find/file/hash/0123456789abcdef", "/subtitle/find/file/bytes/1234", "/subtitle/find/file/name/"+name, "/subtitle/file/alternative/"+name
	for _, check := range []struct {
		label     string
		routes    map[string]string
		query     func(SearchQuery) SearchQuery
		calls     int
		matchedBy string
	}{
		{"hash", map[string]string{hash: "subtis/film.json"}, nil, 1, matchHash},
		{"exact size", map[string]string{size: "subtis/film.json"}, nil, 2, matchID},
		{"year in title", map[string]string{size: "subtis/numbered_title.json"}, func(q SearchQuery) SearchQuery {
			q.Query, q.Year, q.VideoName = "Blade Runner 2049", 2017, "BladeRunner.2049.2017.1080p.BluRay"
			q.fileName = q.VideoName + ".mkv"
			q.IMDbID = "tt9999201"
			return q
		}, 2, matchID},
		{"size without IMDb", map[string]string{size: "subtis/film.json"}, func(q SearchQuery) SearchQuery { q.IMDbID = ""; return q }, 2, matchTitle},
		{"other release", map[string]string{byName: "subtis/other_release.json"}, nil, 3, matchTitle},
		// The fuzzy lookup never proves the file, even when it names it exactly.
		{"alternative", map[string]string{alternative: "subtis/film.json"}, nil, 4, matchTitle},
		{"invalid sequel", map[string]string{hash: "subtis/sequel.json", alternative: "subtis/sequel.json"}, nil, 4, ""},
		{"another IMDb ID", map[string]string{hash: "subtis/film.json"}, func(q SearchQuery) SearchQuery { q.IMDbID = "tt0000001"; return q }, 4, ""},
		{"another title", map[string]string{hash: "subtis/film.json"}, func(q SearchQuery) SearchQuery { q.IMDbID, q.Query = "", "Other"; return q }, 4, ""},
		{"no hash or size", map[string]string{byName: "subtis/film.json"}, func(q SearchQuery) SearchQuery { q.MovieHash, q.fileSize = "", 0; return q }, 1, matchID},
	} {
		var calls []string
		query := movie
		if check.query != nil {
			query = check.query(query)
		}
		results, err := newTestSubtis(t, check.routes, &calls).Search(context.Background(), query)
		if err != nil || len(calls) != check.calls {
			t.Fatalf("%s: %+v, %v, calls %v", check.label, results, err, calls)
		}
		if check.matchedBy == "" {
			if len(results) != 0 {
				t.Fatalf("%s must be rejected: %+v", check.label, results)
			}
			continue
		}
		if len(results) != 1 || results[0].MatchedBy != check.matchedBy || results[0].verifiedOnly != (check.matchedBy == matchTitle) || results[0].Language != "es" || results[0].Format != "srt" {
			t.Fatalf("%s result = %+v", check.label, results)
		}
	}
	for _, query := range []SearchQuery{{Type: KindEpisode, fileName: name, Languages: []string{"es"}}, {Type: KindMovie, fileName: name, Languages: []string{"en"}}, {Type: KindMovie, Languages: []string{"es"}}} {
		var calls []string
		if results, err := newTestSubtis(t, nil, &calls).Search(context.Background(), query); err != nil || len(results) != 0 || len(calls) != 0 {
			t.Fatalf("%+v must not reach Subtis: %+v, %v, %v", query, results, err, calls)
		}
	}
}

func TestSubtisDownloadsByIDAndConfinesRedirects(t *testing.T) {
	var calls []string
	provider := newTestSubtis(t, nil, &calls)
	ctx := context.Background()
	if downloaded, err := provider.Download(ctx, "4031"); err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "film.srt" {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	if _, err := provider.Download(ctx, "4032"); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("a custom endpoint must not redirect elsewhere: %v", err)
	}
	for _, id := range []string{"0", "../x", "https://elsewhere.example/x"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message != "API reachable" || calls[len(calls)-1] != "/subtitle/find/file/hash/0000000000000000" {
		t.Fatalf("test = %q, %v", message, err)
	}

	official, err := newSubtis(Provider{Type: providerTypeSubtis, Settings: map[string]string{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	bucket := "https://yelhsmnvfyyjuamxbobs.supabase.co/storage/v1/object/public/subtitles/"
	for link, want := range map[string]bool{
		bucket + "film.srt?download=Film.srt": true,
		bucket + "../images/x.webp":           false,
		"https://yelhsmnvfyyjuamxbobs.supabase.co/storage/v1/object/public/images/x.webp":        false,
		"https://other.supabase.co/storage/v1/object/public/subtitles/film.srt":                  false,
		"http://yelhsmnvfyyjuamxbobs.supabase.co/storage/v1/object/public/subtitles/x.srt":       false,
		"https://yelhsmnvfyyjuamxbobs.supabase.co:8443/storage/v1/object/public/subtitles/x.srt": false,
	} {
		parsed, _ := url.Parse(link)
		if official.api.trusted(parsed, false) != want {
			t.Fatalf("trusted(%s) != %v", link, want)
		}
	}
}

func TestSubtisTestRejectsOtherServices(t *testing.T) {
	status, body := http.StatusNotFound, `<html>missing</html>`
	fastLimiters(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer server.Close()
	provider, err := newSubtis(Provider{Type: providerTypeSubtis, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Test(context.Background()); err == nil {
		t.Fatal("an HTML 404 must not pass")
	}
	body = `{"message":"Not Found"}`
	if _, err := provider.Test(context.Background()); err == nil {
		t.Fatal("a missing API route must not pass")
	}
	status, body = http.StatusOK, `{"ok":true}`
	if _, err := provider.Test(context.Background()); err == nil {
		t.Fatal("unrelated JSON must not pass")
	}
	status, body = http.StatusTooManyRequests, `{"message":"slow down"}`
	if _, err := provider.Search(context.Background(), SearchQuery{Type: KindMovie, Query: "Film", fileName: "Film.mkv", Languages: []string{"es"}}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limit = %v", err)
	}
}
