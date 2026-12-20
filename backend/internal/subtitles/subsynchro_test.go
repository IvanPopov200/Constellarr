package subtitles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

func subSynchroFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		site := "http://" + r.Host
		if r.Header.Get("Referer") != site+"/" {
			t.Errorf("referer = %q", r.Header.Get("Referer"))
		}
		entry := func(id int, title, original, year, release, file, link string) string {
			if link == "" {
				link = fmt.Sprintf("%s/telecharger-le-fichier-%d-%s.html", site, id, strings.ToLower(strings.NewReplacer(".", "-").Replace(file)))
			}
			return fmt.Sprintf(`{"id_fichier":%d,"titre":%q,"titre_original":%q,"date":%q,"release":%q,"filename":%q,"nb":%d,"telechargement":"%s"}`, id, title, original, year, release, file, id, strings.ReplaceAll(link, "/", `\/`))
		}
		switch r.URL.Path {
		case "/include/ajax/subMarin.php":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "active", Path: "/"})
			if r.URL.Query().Get("title") != "Inception" && r.URL.Query().Get("year") != "2020" {
				t.Errorf("year = %q", r.URL.Query().Get("year"))
			}
			switch r.URL.Query().Get("title") {
			case "Film":
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte("\t" + `{"status":200,"data":[` + strings.Join([]string{
					entry(11, "Film - Le Film", "Film", "2020", "Film.2020.1080p.WEB-DL.H264-GRP", "Film.2020.1080p.WEB-DL.H264-GRP.srt", ""),
					entry(12, "Le Film", "Film", "2020", "Film.RERiP.DVDRip.XviD-ARROW", "Film.RERiP.DVDRip.XviD-ARROW.zip", ""),
					entry(13, "Film 2", "Film 2", "2020", "Film.2.2020.WEB", "Film.2.2020.WEB.srt", ""),
					entry(14, "Film", "Film", "1984", "Film.1984.DVDRip", "Film.1984.DVDRip.srt", ""),
					entry(15, "Film", "Film", "2020", "Film.2020.WEB", "Film.2020.WEB.srt", "https://example.invalid/telecharger-le-fichier-15-film.html"),
					entry(16, "Film", "Film", "2020", "Film.2020.WEB", "Film.2020.WEB.srt", site+"/telecharger-le-fichier-99-film.html"),
					entry(17, "Film", "Film", "2020", "Film.2019.WEB", "Film.2019.WEB.srt", ""),
					entry(18, "Film", "Film", "2020", "Film.2020.720p.HDTV", "Film.2020.720p.HDTV.srt", ""),
				}, ",") + `]}`))
			case "Inception":
				w.Write([]byte(`{"status":200,"data":[` + entry(1, "Inception", "Inception", "2010", "Inception.2010", "Inception.2010.srt", "") + `]}`))
			case "Nothing":
				w.Write([]byte(`{"status":200,"data":[]}`))
			default:
				w.Write([]byte("\n"))
			}
		case "/telecharger-le-fichier-11-film-2020-1080p-web-dl-h264-grp-srt.html":
			if _, err := r.Cookie("session"); err != nil {
				w.Write([]byte("\t"))
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(frenchSRT)}))
		case "/telecharger-le-fichier-12-film-rerip-dvdrip-xvid-arrow-zip.html":
			w.Header().Set("Content-Type", "application/zip")
			w.Write(zipArchive(t, archiveMember{name: "Film.2020.DVDRip.XviD-ARROW.srt", data: []byte(frenchSRT)},
				archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.fr.sdh.srt", data: []byte(frenchSRT)},
				archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.srt", data: []byte(frenchSRT)}))
		case "/telecharger-le-fichier-18-film-2020-720p-hdtv-srt.html":
			// Some files answer HTTP 200 with a blank page or a notice instead of their archive.
			w.Write([]byte("\nLe fichier a bien été ajouté"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestSubSynchro(t *testing.T, requests *[]string) *subSynchro {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(subSynchroFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newSubSynchro(Provider{ID: "subsynchro", Name: "SubSynchro", Type: providerTypeSubSynchro, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubSynchroListsTheMovieAndRefusesPagesForArchives(t *testing.T) {
	var requests []string
	provider := newTestSubSynchro(t, &requests)
	ctx := context.Background()
	video := "Film.2020.1080p.WEB-DL.H264-GRP"
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"fr"}, VideoName: video, Video: videoRelease{Details: quality.Parse(video)}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// The sequel, the remake, and links off the site or for another file are left out. The archive and the
	// release named for another year stay manual.
	exact, archive := "11-film-2020-1080p-web-dl-h264-grp-srt", "12-film-rerip-dvdrip-xvid-arrow-zip"
	if ids := resultIDs(results); !slices.Equal(ids, []string{exact, archive, "17-film-2019-web-srt", "18-film-2020-720p-hdtv-srt"}) || len(requests) != 1 {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.Language != "fr" || got.Downloads != 11 || got.Release != video || got.MatchedBy != matchID || got.verifiedOnly ||
		!results[1].verifiedOnly || !results[2].verifiedOnly || results[3].verifiedOnly {
		t.Fatalf("results = %+v", results)
	}
	// Unattended, the exact listing of the video's release needs no archive read.
	query.Verify = true
	if results, err = provider.Search(ctx, query); err != nil || len(requests) != 2 || results[1].member != "" {
		t.Fatalf("exact = %+v, %v, %v", results, err, requests)
	}
	// With it blocked, the archive's file named for the movie and the video's release is pinned.
	query.blocked = map[string]bool{"subsynchro/" + exact: true}
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if got := results[1]; got.member != "Film.2020.1080p.WEB-DL.H264-GRP.srt" || got.MatchedBy != matchID || len(requests) != 4 {
		t.Fatalf("verified = %+v, %v", results, requests)
	}
	if downloaded, err := provider.Download(ctx, archive); err != nil || archiveKind(downloaded.Data) != "zip" || len(requests) != 4 {
		t.Fatalf("queued download = %v, %v", err, requests)
	}
	for range 2 {
		if _, err := provider.Download(ctx, "18-film-2020-720p-hdtv-srt"); err == nil || !strings.Contains(err.Error(), "instead of the subtitle archive") {
			t.Fatalf("blank page = %v", err)
		}
	}
	if len(requests) != 6 {
		t.Fatalf("a refused page was reused: %v", requests)
	}
	query.blocked, query.hearing = nil, HearingRequire
	if results, err = provider.Search(ctx, query); err != nil || len(results) < 2 || !results[1].HI || results[1].member != video+".fr.sdh.srt" {
		t.Fatalf("required SDH track skipped: %+v, %v", results, err)
	}
	for _, id := range []string{"", "11", "0-film", "11-Film", "11-film/../x", "https://example.invalid/11-film", "11-film.html"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	before := len(requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}},
		{Type: KindMovie, Query: "Film", Languages: []string{"fr"}},
		{Type: KindEpisode, Query: "Film", Season: 1, Episode: 1, Languages: []string{"fr"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 || len(requests) != before {
			t.Fatalf("search %+v = %v, %v, %v", query, results, err, requests)
		}
	}
	for _, title := range []string{"Nothing", "Unknown"} {
		if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: title, Year: 2020, Languages: []string{"fr"}}); err != nil || len(results) != 0 {
			t.Fatalf("empty search %q = %v, %v", title, results, err)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}
