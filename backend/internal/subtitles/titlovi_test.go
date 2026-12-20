package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func newTestTitlovi(t *testing.T, handler http.HandlerFunc) *titlovi {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newTitlovi(Provider{ID: "titlovi", Name: "Titlovi", Type: providerTypeTitlovi,
		Settings: map[string]string{"endpoint": server.URL + "/api/subtitles", "username": "member", "password": "pw-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestTitloviSignsInSearchesByTitleAndDownloadsWithoutCredentials(t *testing.T) {
	logins, issued, searches := 0, "", []string{}
	provider := newTestTitlovi(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("%s carried credentials in headers", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/subtitles/gettoken":
			if r.Method != http.MethodPost || query.Get("username") != "member" || query.Get("password") != "pw-"+t.Name() {
				t.Errorf("sign-in = %s %s", r.Method, r.URL.RawQuery)
			}
			logins++
			issued = "token-" + strconv.Itoa(logins)
			w.Write([]byte(strings.Replace(fixtureText(t, "titlovi/token.json"), "TOKEN", issued, 1)))
		case "/api/subtitles/search":
			if query.Get("userid") != "77" || query.Has("password") || query.Get("json") != "true" {
				t.Errorf("search query = %s", r.URL.RawQuery)
			}
			if query.Get("token") != issued {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			searches = append(searches, query.Get("query")+" "+query.Get("lang")+" type="+strings.Join(query["type"], ",")+" s="+query.Get("season")+" e="+strings.Join(query["episode"], ",")+" pg="+query.Get("pg"))
			switch {
			case query.Get("query") == "Film" && query.Get("pg") == "2":
				serveFixture(t, w, "titlovi/search_movie_page2.json")
			case query.Get("query") == "Film":
				serveFixture(t, w, "titlovi/search_movie.json")
			case query.Get("query") == "Show":
				serveFixture(t, w, "titlovi/search_episode.json")
			}
		case "/download/":
			if query.Has("token") || query.Has("password") || query.Has("userid") {
				t.Errorf("download carried credentials: %s", r.URL.RawQuery)
			}
			switch query.Get("mediaid") {
			case "301":
				w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.cyr.srt", data: []byte("1\n00:00:01,000 --> 00:00:02,000\nЋао\n")}, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.lat.srt", data: []byte(testSRT)}))
			case "302":
				w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.sr.srt", data: []byte(testSRT)}, archiveMember{name: "Film.2020.1080p.WEB-DL-GRP.sr.cir.srt", data: []byte("1\n00:00:01,000 --> 00:00:02,000\nЋао\n")}))
			default:
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write([]byte("0"))
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"sr", "hr"}})
	if err != nil {
		t.Fatal(err)
	}
	// 303 is another year, 305 another title; a longer title stays manual.
	if got := resultKeys(movie); got != "1-301-latn:sr-Latn:auto 1-302-cyrl:sr-Cyrl:auto 1-304:hr" || movie[0].Release != "Film.2020.1080p.WEB-DL-GRP" || movie[0].Rating != 4.5 || movie[0].Downloads != 40 {
		t.Fatalf("movie results = %s %+v", got, movie)
	}
	// A cached token that expired is replaced once.
	issued = "expired"
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, Query: "Show", Year: 2019, Season: 2, Episode: 3, Languages: []string{"sr-Latn", "hr"}})
	if err != nil || logins != 2 {
		t.Fatalf("episode search = %+v, %v after %d sign-ins", episode, err, logins)
	}
	// The season pack stays manual; another episode and a movie are dropped.
	if got := resultKeys(episode); got != "2-401:hr:auto 2-402-latn:sr-Latn" {
		t.Fatalf("episode results = %s", got)
	}
	if want := []string{"Film Cirilica|Hrvatski|Srpski type=1,3 s= e= pg=", "Film Cirilica|Hrvatski|Srpski type=1,3 s= e= pg=2", "Show Hrvatski|Srpski type=2 s=2 e=0,3 pg="}; strings.Join(searches, "\n") != strings.Join(want, "\n") {
		t.Fatalf("searches = %q", searches)
	}
	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"de"}}); err != nil || len(none) != 0 || len(searches) != 3 {
		t.Fatalf("unsupported language = %+v, %v", none, err)
	}

	for fileID, want := range map[string]string{"1-301-latn": testSRT, "1-302-cyrl": "Ћао"} {
		downloaded, err := provider.Download(ctx, fileID)
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := prepareDownload(downloaded, Video{Kind: KindMovie, Path: "Film.2020.1080p.WEB-DL-GRP.mkv"}, DownloadRequest{Language: "sr"})
		if err != nil || !strings.Contains(string(prepared.Data), strings.TrimSpace(want)) {
			t.Fatalf("%s prepared = %q, %v", fileID, prepared.Data, err)
		}
	}
	for fileID, want := range map[string]error{"1-999": ErrNotFound, "4-301": ErrInvalid, "1-301-xyz": ErrInvalid, "https://titlovi.com/download/?mediaid=1": ErrInvalid} {
		if _, err := provider.Download(ctx, fileID); !errors.Is(err, want) {
			t.Fatalf("%s download error = %v, want %v", fileID, err, want)
		}
	}
}

func TestTitloviRefusesBadCredentialsAndRedirectsWithoutLeakingThem(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("credentials followed a redirect to %s", r.URL)
	}))
	defer elsewhere.Close()
	status := http.StatusUnauthorized
	provider := newTestTitlovi(t, func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusFound {
			http.Redirect(w, r, elsewhere.URL+r.URL.RequestURI(), status)
			return
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"Message":"bad ` + r.URL.RawQuery + `"}`))
	})
	ctx := context.Background()
	for _, check := range []struct {
		status int
		want   error
	}{{http.StatusUnauthorized, ErrNotConfigured}, {http.StatusForbidden, ErrNotConfigured}, {http.StatusFound, ErrUnsafe}, {http.StatusTooManyRequests, ErrRateLimited}} {
		status = check.status
		_, err := provider.Test(ctx)
		if !errors.Is(err, check.want) || strings.Contains(err.Error(), "pw-") || strings.Contains(err.Error(), url.QueryEscape("pw-")) {
			t.Fatalf("HTTP %d test error = %v", check.status, err)
		}
	}
	status = http.StatusOK
	if official, err := newTitlovi(Provider{Type: providerTypeTitlovi, Settings: map[string]string{"username": "u", "password": "p"}}, nil); err != nil || official.site != "https://titlovi.com" ||
		!official.api.trusted(&url.URL{Scheme: "https", Host: "static.titlovi.com", Path: "/x.zip"}, false) || official.api.trusted(&url.URL{Scheme: "https", Host: "titlovi.com.example", Path: "/x"}, false) {
		t.Fatalf("official Titlovi download site = %+v, %v", official, err)
	}
}
