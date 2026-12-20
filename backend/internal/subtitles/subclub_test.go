package subtitles

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

const estonianSRT = "1\n00:00:01,000 --> 00:00:02,000\nTere.\n"

// subClubListing is an invented search row in the shape of the site's table, with a nested table in the title cell.
func subClubListing(href, label, imdb, fps string) string {
	return `<tr class="alt1"><td>01.01.2020</td><td><table><tr><td><span><a class="sc_link" href="` + href + `">
` + label + `
</a></span></td></tr><tr><td><a class="sc_link" href="showthread.php?t=1">Loe</a></td></tr></table></td><td>draama</td>
<td><a href="https://www.imdb.com/title/` + imdb + `"><img src="../img/imdb.png" /></a></td><td>42</td><td><span class="formaat">SubRip</span></td>
<td><span class="fps">` + fps + `</span></td><td><span>4.5</span></td><td>uploader</td></tr>`
}

func subClubFileLink(id, name string) string {
	return `<li><a href="../down.php?id=` + id + `&filename=` + base64.StdEncoding.EncodeToString([]byte(name)) + `">` + name + ` </a></li>`
}

func subClubFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		if r.Header.Get("Referer") != "http://"+r.Host+"/jutud.php" {
			t.Errorf("referer = %q", r.Header.Get("Referer"))
		}
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		query := r.URL.Query()
		page := func(rows ...string) {
			w.Write([]byte(`<table id="tale_list"><tbody><tr><td class="thead">Kõik</td></tr></tbody><tbody>` + strings.Join(rows, "\n") + `</tbody></table>`))
		}
		switch r.URL.Path {
		case "/jutud.php":
			switch query.Get("otsing") + "#" + query.Get("page") {
			case "Film#", "The Matrix#":
				page(subClubListing("../down.php?id=11", "Film (2020)", "tt0133093", "23,976"),
					subClubListing("../down.php?id=12", "Film (2020)", "tt0133093", "23.976 &amp; 25"),
					subClubListing("../down.php?id=13", "Film (2020)", "tt0133093", ""),
					subClubListing("../down.php?id=14", "Film (1984)", "tt0000001", ""),
					subClubListing("https://example.invalid/down.php?id=15", "Film (2020)", "tt0133093", ""),
					subClubListing("../down.php?id=16", "Film (2020) [00x01]", "tt0133093", ""),
					subClubListing("../down.php?id=17", "Film 2 (2020)", "tt0000000", ""))
			case "Show Name 02x03#":
				page(subClubListing("../down.php?id=21", "Sari (Orig: Show Name) (2010) [02x03]", "tt7654321", ""),
					subClubListing("../down.php?id=22", "Sari (Orig: Show Name) (2010) [02x03]", "tt7654321", ""),
					subClubListing("../down.php?id=23", "Show Name (2010) [02x04]", "tt7654321", ""),
					subClubListing("../down.php?id=24", "Show Name Minisodes (2012) [02x03]", "tt7654321", ""),
					subClubListing("../down.php?id=25", "Show Name (1995) [02x03]", "tt1111111", ""))
			case "Other#":
				page(subClubListing("../down.php?id=31", "Other Film (2001)", "tt0000002", ""))
				w.Write([]byte(`<a rel="next" href="../jutud.php?&tp=nimi&otsing=Other&&amp;page=2">&gt;</a>`))
			case "Other#2":
				page(subClubListing("../down.php?id=32", "Muu (Orig: Other) (2001)", "tt0000000", ""),
					subClubListing("../down.php?id=33", "Other (2001)", "tt0000003", ""))
			default:
				page()
			}
		case "/subtitles_archivecontent.php":
			files := map[string][]string{
				"11": {"Film.2020.1080p.WEB-DL.H264-GRP.et.srt", "Film.2020.1080p.WEB-DL.H264-GRP.en.srt", "Film.srt", "Film.2020.sub"},
				"21": {"Show.Name.S02E03.1080p.WEB.H264-GRP.DV.srt", "Show.Name.S02E04.1080p.WEB.H264-GRP.srt", "Show.Name.S02E03.720p.HDTV.x264-OTHER.forced.srt"},
				"32": {"Other.2001.DVDRip.srt"},
				"33": {"Other.2001.sub", "readme.txt"},
			}[query.Get("id")]
			list := ""
			for _, name := range files {
				list += subClubFileLink(query.Get("id"), name)
			}
			if query.Get("id") == "11" {
				list += subClubFileLink("99", "Film.2020.WEB.srt") + `<li><a href="https://example.invalid/down.php?id=11&filename=RmlsbS5zcnQ=">x</a></li>`
			}
			w.Write([]byte("<ul>" + list + "</ul>"))
		case "/down.php":
			name, _ := base64.StdEncoding.DecodeString(query.Get("filename"))
			w.Header().Set("Content-Type", "application/octet-stream")
			switch query.Get("id") + "/" + string(name) {
			case "11/Film.2020.1080p.WEB-DL.H264-GRP.et.srt", "21/Show.Name.S02E03.1080p.WEB.H264-GRP.srt":
				w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
				w.Header().Set("Content-Disposition", `attachment; filename="`+string(name)+`"`)
				w.Write([]byte(estonianSRT))
			case "11/Gone.srt", "34/":
				w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
				w.Write([]byte("Faili ei leitud."))
			case "13/":
				w.Write(zipArchive(t, archiveMember{name: "Film.2020.720p.BluRay.x264-OTHER.srt", data: []byte(estonianSRT)}))
			case "22/":
				w.Write(rarArchive(archiveMember{name: "Show.Name.S02E03.720p.HDTV.x264-OTHER.srt", data: []byte(estonianSRT)},
					archiveMember{name: "Show.Name.S02E03.720p.HDTV.x264-OTHER.en.srt", data: []byte(testSRT)}))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestSubClub(t *testing.T, requests *[]string) *subClub {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(subClubFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newSubClub(Provider{ID: "subclub", Name: "SubClub.eu", Type: providerTypeSubClub, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSubClubFindsListedMovieFilesAndFallsBackToArchives(t *testing.T) {
	var requests []string
	provider := newTestSubClub(t, &requests)
	ctx := context.Background()
	video := "Film.2020.1080p.WEB-DL.H264-GRP"
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, IMDbID: "tt0133093", Languages: []string{"et"}, VideoName: video, Video: videoRelease{Details: quality.Parse(video)}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// The remake, an episode, a sequel, off-site links, English, MicroDVD and other archives' files are left out.
	exact := "11/Film.2020.1080p.WEB-DL.H264-GRP.et.srt"
	if ids := resultIDs(results); !slices.Equal(ids, []string{exact, "11/Film.srt", "12", "13"}) ||
		!slices.Equal(requests, []string{"/jutud.php?otsing=Film", "/subtitles_archivecontent.php?id=11", "/subtitles_archivecontent.php?id=12", "/subtitles_archivecontent.php?id=13"}) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.MatchedBy != matchID || got.verifiedOnly || got.FPS != 23.976 || got.Language != "et" || got.Downloads != 42 || got.Release != video ||
		!results[1].verifiedOnly || !results[2].verifiedOnly || !results[3].verifiedOnly {
		t.Fatalf("results = %+v", results)
	}
	// An unattended search needs no archive when a listed file names the video's release.
	query.Verify = true
	before := len(requests)
	if _, err := provider.Search(ctx, query); err != nil || len(requests) != before+4 {
		t.Fatalf("exact verify = %v, %v", err, requests[before:])
	}
	// Otherwise it reads only the archive with a single frame rate and pins its file.
	other := "Film.2020.720p.BluRay.x264-OTHER"
	query.VideoName, query.Video = other, videoRelease{Details: quality.Parse(other)}
	before = len(requests)
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if got := results[3]; got.member != other+".srt" || got.MatchedBy != matchID || !slices.Contains(requests[before:], "/down.php?id=13") ||
		strings.Contains(strings.Join(requests[before:], "\n"), "/down.php?id=12") {
		t.Fatalf("verified = %+v, %v", results, requests[before:])
	}
	// A queued download needs only the ID; the archive just read is reused.
	before = len(requests)
	if downloaded, err := provider.Download(ctx, "13"); err != nil || archiveKind(downloaded.Data) != "zip" || len(requests) != before {
		t.Fatalf("queued archive = %v, %v", err, requests[before:])
	}
	if downloaded, err := provider.Download(ctx, exact); err != nil || string(downloaded.Data) != estonianSRT || downloaded.FileName != "Film.2020.1080p.WEB-DL.H264-GRP.et.srt" {
		t.Fatalf("listed file = %+v, %v", downloaded, err)
	}
	before = len(requests)
	for _, id := range []string{"11/Gone.srt", "34", "11/Gone.srt", "34"} {
		if _, err := provider.Download(ctx, id); err == nil || !strings.Contains(err.Error(), "removed") {
			t.Fatalf("removed file = %v", err)
		}
	}
	if len(requests) != before+4 {
		t.Fatal("retry reused a missing-file notice")
	}
	if _, err := provider.Download(ctx, "404"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("removed archive = %v", err)
	}
	for _, id := range []string{"", "0", "x1", "11/", "11/../x.srt", "11/a/b.srt", "11/a\\b.srt", "11/Film.txt", "11/.srt", "11/" + strings.Repeat("a", 125) + ".srt"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	before = len(requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"en"}},
		{Type: KindEpisode, Query: "Show Name", Season: 2, Languages: []string{"et"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 || len(requests) != before {
			t.Fatalf("search %+v = %v, %v, %v", query, results, err, requests)
		}
	}
	// A movie missing from the first page is looked up once on the second.
	if results, err := provider.Search(ctx, SearchQuery{Type: KindMovie, Query: "Other", Year: 2001, Languages: []string{"et"}}); err != nil ||
		!slices.Equal(resultIDs(results), []string{"32/Other.2001.DVDRip.srt"}) || !slices.Contains(requests, "/jutud.php?otsing=Other&page=2&tp=nimi") {
		t.Fatalf("second page = %v, %v, %v", resultIDs(results), err, requests[before:])
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSubClubMatchesTheExactEpisode(t *testing.T) {
	var requests []string
	provider := newTestSubClub(t, &requests)
	ctx := context.Background()
	video := "Show.Name.S02E03.720p.HDTV.x264-OTHER"
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", ParentIMDbID: "tt7654321", Season: 2, Episode: 3, Languages: []string{"et"}, VideoName: video, Video: videoRelease{Details: quality.Parse(video)}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Other episodes, the spin-off, another series of the same name and a file for another episode are left out.
	listed := "21/Show.Name.S02E03.1080p.WEB.H264-GRP.DV.srt"
	if ids := resultIDs(results); !slices.Equal(ids, []string{listed, "21/" + video + ".forced.srt", "22"}) || requests[0] != "/jutud.php?otsing=Show+Name+02x03" || len(requests) != 3 {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if results[0].MatchedBy != matchID || results[0].verifiedOnly || !results[1].Forced || !results[2].verifiedOnly {
		t.Fatalf("results = %+v", results)
	}
	// Only the forced track matches the release, so the full Estonian subtitle must come from the RAR.
	query.Verify = true
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if got := results[2]; got.member != video+".srt" || got.MatchedBy != matchID || !slices.Contains(requests, "/down.php?id=22") {
		t.Fatalf("verified = %+v, %v", results, requests)
	}
	// Without the series IMDb ID, two series of the same name keep every result manual and no archive is read.
	query.ParentIMDbID = ""
	before := len(requests)
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(results, func(r Result) bool { return !r.verifiedOnly }) || len(results) != 4 || len(requests) != before+4 {
		t.Fatalf("ambiguous = %+v, %v", results, requests[before:])
	}
}
