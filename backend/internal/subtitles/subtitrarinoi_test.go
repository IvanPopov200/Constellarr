package subtitles

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

func subtitrariNoiFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/paginare_filme.php":
			if r.Method != http.MethodPost || r.Header.Get("X-Requested-With") != "XMLHttpRequest" || r.Header.Get("Referer") != "http://"+r.Host+"/" {
				w.Write([]byte("Acces direct interzis."))
				return
			}
			switch imdb := r.PostFormValue("cautare"); {
			case imdb != r.PostFormValue("query_q") || r.PostFormValue("tip") != "2" || r.PostFormValue("an") != "Toti anii":
				t.Errorf("search form = %v", r.PostForm)
			case imdb == "0133093":
				serveFixture(t, w, "subtitrarinoi/movie.html")
			case imdb == "7654321":
				serveFixture(t, w, "subtitrarinoi/tv.html")
			}
		case "/41-":
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(romanianSRT)}))
		case "/51-":
			w.Write(zipArchive(t, archiveMember{name: "Show.Name.S02E03.1080p.WEB.H264-GRP.srt", data: []byte(englishSRT)},
				archiveMember{name: "Show.Name.S02E05.1080p.WEB.H264-GRP.srt", data: []byte(romanianSRT)}))
		case "/53-":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			w.Write([]byte("<html><body>Subtitrarea nu exista</body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestSubtitrariNoi(t *testing.T, requests *[]string) *subtitrariNoi {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(subtitrariNoiFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newSubtitrariNoi(Provider{ID: "subtitrarinoi", Name: "Subtitrari-noi.ro", Type: providerTypeSubtitrariNoi, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubtitrariNoiFindsRomanianSubtitlesByIMDb(t *testing.T) {
	var requests []string
	provider := newTestSubtitrariNoi(t, &requests)
	ctx := context.Background()
	results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"ro", "en"}})
	if err != nil {
		t.Fatal(err)
	}
	// A row whose details and download disagree, another title and another language are left out.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"41"}) {
		t.Fatalf("results = %v", ids)
	}
	if got := results[0]; got.Language != "ro" || got.MatchedBy != matchID || got.Downloads != 1466 || got.Release != "Film.2020.1080p.WEB-DL.H264-GRP" {
		t.Fatalf("result = %+v", got)
	}
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, IMDbID: "tt0133093", Languages: []string{"en"}}); err != nil || len(results) != 0 || len(requests) != 1 {
		t.Fatalf("an English search must not reach the site: %v %v %v", results, err, requests)
	}
	// The listed link embeds another address; only its numeric ID is used.
	if downloaded, err := provider.Download(ctx, results[0].FileID); err != nil || archiveKind(downloaded.Data) != "zip" || requests[len(requests)-1] != "GET /41-" {
		t.Fatalf("download = %v %v", err, requests)
	}
	if _, err := provider.Download(ctx, "53"); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("missing file = %v", err)
	}
	for _, id := range []string{"41-https://elsewhere.example/a.zip", "../41", "41/", "12345678901", ""} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSubtitrariNoiVerifiesSeasonArchivesBeforeTrustingThem(t *testing.T) {
	var requests []string
	provider := newTestSubtitrariNoi(t, &requests)
	ctx := context.Background()
	query := SearchQuery{Type: KindEpisode, ParentIMDbID: "tt7654321", Season: 2, Episode: 3, Languages: []string{"ro"},
		VideoName: "Show.Name.S02E03.1080p.WEB.H264-GRP", Video: videoRelease{Details: quality.Parse("Show.Name.S02E03.1080p.WEB.H264-GRP")}, Verify: true}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// The listing names the episode, so no archive is read; season 1 is left out.
	if ids := resultIDs(results); !slices.Equal(ids, []string{"51:pack", "52"}) || results[1].MatchedBy != matchID || results[0].MatchedBy != matchTitle || len(requests) != 1 {
		t.Fatalf("results = %+v, requests = %v", results, requests)
	}
	query.Episode, query.VideoName = 5, "Show.Name.S02E05.1080p.WEB.H264-GRP"
	results, err = provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if ids := resultIDs(results); !slices.Equal(ids, []string{"51:pack"}) || results[0].member != "Show.Name.S02E05.1080p.WEB.H264-GRP.srt" || results[0].MatchedBy != matchID {
		t.Fatalf("results = %+v", results)
	}
	// The queued download reuses the archive the search just read.
	if _, err := provider.Download(ctx, "51:pack"); err != nil || len(requests) != 3 || requests[2] != "GET /51-" {
		t.Fatalf("download = %v, requests = %v", err, requests)
	}
	query.Episode, query.VideoName = 3, "Show.Name.S02E03.1080p.WEB.H264-GRP"
	query.blocked = map[string]bool{"subtitrarinoi/52": true}
	if results, err = provider.Search(ctx, query); err != nil || len(results) != 2 || results[0].member != query.VideoName+".srt" {
		t.Fatalf("season archive with blocked episode listing = %+v, %v", results, err)
	}
}
