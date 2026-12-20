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

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

func newTestHDBits(t *testing.T, handler http.HandlerFunc) *hdbits {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newHDBits(Provider{ID: "hdbits", Name: "HDBits", Type: providerTypeHDBits,
		Settings: map[string]string{"endpoint": server.URL, "username": "member", "passkey": "pk-" + t.Name()}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestHDBitsSearchesTorrentSubtitlesByIMDbOrEpisodeAndDownloadsByID(t *testing.T) {
	var lookups []string
	provider := newTestHDBits(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("%s carried credentials in headers", r.URL.Path)
		}
		if r.URL.Path == "/getdox.php" {
			query := r.URL.Query()
			if r.Method != http.MethodGet || query.Get("passkey") != "pk-"+t.Name() {
				t.Errorf("getdox = %s %s", r.Method, r.URL.Path)
			}
			switch query.Get("id") {
			case "5001":
				w.Header().Set("Content-Disposition", `attachment; filename="Film.2020.1080p.WEB-DL-GRP.srt"`)
				w.Write([]byte(testSRT))
			case "6003":
				w.Write(zipArchive(t, archiveMember{name: "Show.S02E02.en.srt", data: []byte(testSRT)}, archiveMember{name: "Show.S02E03.en.srt", data: []byte(testSRT)}))
			default:
				w.Write([]byte("<html>Login</html>"))
			}
			return
		}
		var body map[string]any
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil || body["username"] != "member" || body["passkey"] != "pk-"+t.Name() || r.URL.RawQuery != "" {
			t.Errorf("%s request = %s %v", r.URL.Path, r.Method, body)
		}
		switch r.URL.Path {
		case "/api/torrents":
			encoded, _ := json.Marshal(map[string]any{"imdb": body["imdb"], "search": body["search"], "category": body["category"]})
			lookups = append(lookups, string(encoded))
			switch {
			case body["imdb"] != nil && body["category"].([]any)[0] == 2.0:
				w.Write([]byte(`{"status":9,"message":"IMDb lookups are not allowed for TV"}`))
			case body["imdb"] != nil:
				serveFixture(t, w, "hdbits/torrents_movie.json")
			case body["search"] == "Show S02E03":
				serveFixture(t, w, "hdbits/torrents_episode.json")
			default:
				w.Write([]byte(`{"status":0,"data":[]}`))
			}
		case "/api/subtitles":
			id := strconv.Itoa(int(body["torrent_id"].(float64)))
			if id == "1003" || id == "2003" || id == "2004" {
				t.Errorf("subtitles read for unverified torrent %s", id)
			}
			if id == "1002" {
				// A refusal for one torrent does not end the search.
				w.Write([]byte(`{"status":7,"message":"Invalid parameter"}`))
				return
			}
			serveFixture(t, w, "hdbits/subtitles_"+id+".json")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	ctx := context.Background()
	video := videoRelease{Details: quality.Parse("Film.2020.1080p.WEB-DL-GRP")}
	movie, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Query: "Film", Year: 2020, Languages: []string{"en", "pt", "sv"}, Video: video})
	if err != nil {
		t.Fatal(err)
	}
	// Commentary and image subtitles are skipped; the torrent with another IMDb ID is never read.
	if got := resultKeys(movie); got != "5001:en:auto 5002:pt-BR:auto 5004:en:auto 5006:sv:auto" {
		t.Fatalf("movie results = %s", got)
	}
	if first := movie[0]; first.Release != "Film 2020 1080p WEB-DL DD5.1 H.264-GRP" || first.Format != "srt" || first.MatchedBy != matchID || first.HI || first.Forced {
		t.Fatalf("first movie result = %+v", first)
	}
	if !movie[1].HI || !movie[2].Forced || !movie[3].HI || movie[3].Format != "" {
		t.Fatalf("movie flags = %+v", movie)
	}
	episode, err := provider.Search(ctx, SearchQuery{Type: KindEpisode, ParentIMDbID: "tt0903747", Query: "Show", Year: 2019, Season: 2, Episode: 3, Languages: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	// The episode torrent comes first. Unnamed and multi-episode archives stay manual.
	if got := resultKeys(episode); got != "6001:en:auto 6002:en:auto 6003:en 6005:en" || episode[1].Release != "Show.S02E03.1080p.BluRay.DTS.x264-PACK" {
		t.Fatalf("episode results = %s %+v", got, episode)
	}
	want := `{"category":[1,3],"imdb":{"id":133093},"search":null}` + "\n" + `{"category":[2],"imdb":{"id":903747},"search":null}` + "\n" + `{"category":[2],"imdb":null,"search":"Show S02E03"}`
	if got := strings.Join(lookups, "\n"); got != want {
		t.Fatalf("torrent lookups =\n%s", got)
	}

	downloaded, err := provider.Download(ctx, "5001")
	if err != nil || downloaded.FileName != "Film.2020.1080p.WEB-DL-GRP.srt" || string(downloaded.Data) != testSRT {
		t.Fatalf("download = %+v, %v", downloaded, err)
	}
	pack, err := provider.Download(ctx, "6003")
	if err != nil {
		t.Fatal(err)
	}
	if prepared, err := prepareDownload(pack, Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: "Show.S02E03.mkv"}, DownloadRequest{Language: "en"}); err != nil || prepared.FileName != "Show.S02E03.en.srt" {
		t.Fatalf("pack member = %+v, %v", prepared, err)
	}
	for fileID, want := range map[string]error{"5999": nil, "https://hdbits.org/getdox.php?id=1": ErrInvalid, "0": ErrInvalid} {
		_, err := provider.Download(ctx, fileID)
		if err == nil || (want != nil && !errors.Is(err, want)) || strings.Contains(err.Error(), "pk-") {
			t.Fatalf("%s download error = %v", fileID, err)
		}
	}
}

func TestHDBitsReportsStatusErrorsAndRefusesRedirectsWithoutLeakingThePasskey(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("credentials followed a redirect to %s", r.URL)
	}))
	defer elsewhere.Close()
	reply := ""
	provider := newTestHDBits(t, func(w http.ResponseWriter, r *http.Request) {
		switch reply {
		case "redirect":
			http.Redirect(w, r, elsewhere.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
		case "throttled":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.Write([]byte(strings.ReplaceAll(reply, "PASSKEY", "pk-"+t.Name())))
		}
	})
	ctx := context.Background()
	for _, check := range []struct {
		reply string
		want  error
	}{
		{`{"status":5,"message":"Auth failed"}`, ErrNotConfigured},
		{`{"status":1,"message":"Failure for PASSKEY"}`, nil},
		{`{"message":"no status"}`, nil},
		{"redirect", ErrUnsafe},
		{"throttled", ErrRateLimited},
	} {
		reply = check.reply
		_, err := provider.Test(ctx)
		if err == nil || (check.want != nil && !errors.Is(err, check.want)) || strings.Contains(err.Error(), "pk-") {
			t.Fatalf("%s test error = %v", check.reply, err)
		}
	}
	reply = "redirect"
	if _, err := provider.Download(ctx, "1"); !errors.Is(err, ErrUnsafe) || strings.Contains(err.Error(), "pk-") {
		t.Fatalf("redirected download error = %v", err)
	}
	reply = `{"status":0}`
	if message, err := provider.Test(ctx); err != nil || message != "signed in as member" {
		t.Fatalf("test = %q, %v", message, err)
	}
}
