package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newTestLegendasNet(t *testing.T, handler http.HandlerFunc) *legendasNet {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newLegendasNet(Provider{ID: "legendasnet", Name: "Legendas.net", Type: providerTypeLegendasNet,
		Settings: map[string]string{"endpoint": server.URL + "/api/v1", "email": "member@example.com", "password": "pw-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestLegendasNetSearchesByIMDbThenTitleAndDownloadsListedPaths(t *testing.T) {
	logins, issued, searches := 0, "", []string{}
	provider := newTestLegendasNet(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path == "/api/v1/login" {
			var body map[string]string
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&body) != nil || body["email"] != "member@example.com" || body["password"] != "pw-"+t.Name() {
				t.Errorf("sign-in = %s %v", r.Method, body)
			}
			logins++
			issued = "token-" + strconv.Itoa(logins)
			w.Write([]byte(strings.Replace(fixtureText(t, "legendasnet/login.json"), "TOKEN", issued, 1)))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+issued {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"msg":"Token has expired"}`))
			return
		}
		switch r.URL.Path {
		case "/api/v1/search/movie":
			searches = append(searches, "movie "+query.Encode())
			if query.Get("page") == "2" {
				w.Write([]byte(`{"movies":[],"has_more":false}`))
			} else if query.Has("tmdb_id") {
				serveFixture(t, w, "legendasnet/movie_resolve.json")
			} else {
				serveFixture(t, w, "legendasnet/movie.json")
			}
		case "/api/v1/search/tv":
			searches = append(searches, "tv "+query.Encode())
			if query.Has("imdb_id") {
				w.Write([]byte(`{"tv_shows":[],"page":1,"per_page":25,"has_more":false}`))
			} else {
				serveFixture(t, w, "legendasnet/tv.json")
			}
		case "/api/v1/download/movie/2020/sub dir/Film.2020.1080p.WEB-DL-GRP.srt":
			if query.Encode() != "legenda_id=1&movie_id=11" {
				t.Errorf("download query = %s", query.Encode())
			}
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", "attachment;filename=Film.2020.1080p.WEB-DL-GRP.srt")
			w.Write([]byte(testSRT))
		case "/api/v1/download/movie/m2.srt":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"message":"Daily download limit reached for member@example.com"}`))
		case "/api/v1/download/tv/t10.srt":
			w.Write([]byte(testSRT))
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"pt"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := resultKeys(movie); got != "m-11-1:pt-BR:auto m-11-2:pt-BR:auto" || movie[0].Release != "Film.2020.1080p.WEB-DL-GRP" || movie[0].FileName != "Film.2020.1080p.WEB-DL-GRP.srt" || movie[0].Forced || !movie[1].Forced {
		t.Fatalf("movie results = %s %+v", got, movie)
	}
	// An expired cached token is replaced once; the IMDb lookup finds nothing, so the title search follows.
	issued = "expired"
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Query: "Show", Year: 2019, Season: 2, Episode: 3, Languages: []string{"pt-BR"}, VideoName: "Show.S02E03.720p.HDTV-GRP"})
	if err != nil || logins != 2 {
		t.Fatalf("episode search = %+v, %v after %d sign-ins", episode, err, logins)
	}
	// Two TMDB titles share the name, so only the video's exact release is automatic; another episode and title are dropped.
	if got := resultKeys(episode); got != "t-21-2-3-10:pt-BR:auto t-21-2-3-11:pt-BR t-22-2-3-12:pt-BR" {
		t.Fatalf("episode results = %s", got)
	}
	if none, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"pt-PT", "en"}}); err != nil || len(none) != 0 {
		t.Fatalf("unsupported language = %+v, %v", none, err)
	}
	want := []string{
		"movie imdb_id=tt0133093&page=1&per_page=25",
		"tv imdb_id=tt0903747&page=1&per_page=25&tv_episode=3&tv_season=2",
		"tv name=Show&page=1&per_page=25&tv_episode=3&tv_season=2",
	}
	if strings.Join(searches, "\n") != strings.Join(want, "\n") {
		t.Fatalf("searches = %q", searches)
	}

	downloaded, err := provider.Download(ctx, "m-11-1")
	if err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL-GRP.srt" {
		t.Fatalf("movie download = %+v, %v", downloaded, err)
	}
	if len(searches) != len(want)+1 {
		t.Fatalf("continued searching after finding the file: %v", searches)
	}
	if downloaded, err := provider.Download(ctx, "t-21-2-3-10"); err != nil || string(downloaded.Data) != testSRT || downloaded.FileName != "t10.srt" {
		t.Fatalf("episode download = %+v, %v", downloaded, err)
	}
	// A stale episode ID must not spend a download on a different episode.
	if _, err := provider.Download(ctx, "t-21-2-4-10"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mismatched episode download = %v", err)
	}
	_, err = provider.Download(ctx, "m-11-2")
	var limit *limitError
	if !errors.As(err, &limit) || !errors.Is(err, ErrQuota) || !limit.reset.After(time.Now()) || strings.Contains(err.Error(), "member@") {
		t.Fatalf("quota download error = %v", err)
	}
	for fileID, want := range map[string]error{"m-11-3": ErrUnsafe, "m-11-4": ErrUnsafe, "m-11-5": ErrUnsafe, "m-11-9": ErrNotFound, "m-11": ErrInvalid, "/api/v1/download/movie/m2.srt?legenda_id=2": ErrInvalid} {
		if _, err := provider.Download(ctx, fileID); !errors.Is(err, want) {
			t.Fatalf("%s download error = %v, want %v", fileID, err, want)
		}
	}
}

func TestLegendasNetRefusesBadCredentialsAndRedirectsWithoutLeakingThem(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("credentials followed a redirect to %s", r.URL)
	}))
	defer elsewhere.Close()
	status := http.StatusUnauthorized
	provider := newTestLegendasNet(t, func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusPermanentRedirect {
			http.Redirect(w, r, elsewhere.URL+r.URL.RequestURI(), status)
			return
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"message":"Invalid username/password for member@example.com pw-` + t.Name() + `"}`))
	})
	ctx := context.Background()
	for _, check := range []struct {
		status int
		want   error
	}{{http.StatusUnauthorized, ErrNotConfigured}, {http.StatusPermanentRedirect, ErrUnsafe}, {http.StatusTooManyRequests, ErrRateLimited}, {http.StatusInternalServerError, nil}} {
		status = check.status
		_, err := provider.Test(ctx)
		if err == nil || (check.want != nil && !errors.Is(err, check.want)) || strings.Contains(err.Error(), "pw-") || strings.Contains(err.Error(), "member@") {
			t.Fatalf("HTTP %d test error = %v", check.status, err)
		}
	}
	status = http.StatusOK
	if _, err := provider.Test(ctx); err == nil {
		t.Fatal("a sign-in without a token passed")
	}
}
