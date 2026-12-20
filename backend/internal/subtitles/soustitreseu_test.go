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

const frenchSRT = "1\n00:00:01,000 --> 00:00:02,000\nBonjour.\n"

func sousTitresRow(href, number, name string, languages ...string) string {
	flags := ""
	for _, language := range languages {
		flags += `<img src="../img/` + language + `.jpg" alt="` + language + `" />`
	}
	return `<a href="` + href + `" class="subList"><span class="episodenum">` + number + `</span><span class="lang">` + flags +
		`</span><span class="filenameSerie">` + name + `</span></a>`
}

func sousTitresFixtures(t *testing.T, requests *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r.URL.RequestURI())
		if r.Header.Get("Referer") != "http://"+r.Host+"/" {
			t.Errorf("referer = %q", r.Header.Get("Referer"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		archive := func(members ...archiveMember) {
			w.Header().Set("Content-Type", "application/force-download")
			w.Write(zipArchive(t, members...))
		}
		switch r.URL.EscapedPath() {
		case "/search.html":
			w.Write([]byte(`<ul id="searchResults">
<li class="film exact"><h3><a href="films/film.html">Film (2020)<span> - Le Film</span></a></h3></li>
<li class="film exact"><h3><a href="films/film_1984.html">Film (1984)</a></h3></li>
<li class="film exact"><h3><a href="https://example.invalid/films/film.html">Film (2020)</a></h3></li>
<li class="film approchant"><h3><a href="films/film_2.html">Film 2 (2020)</a></h3></li>
<li class="serie exact"><h3><a href="series/show_name.html">Show Name</a></h3></li>
<li class="serie approchant"><h3><a href="series/show_name_minisodes.html">Show Name Minisodes</a></h3></li>
</ul>`))
		case "/films/film.html":
			w.Write([]byte(`<div id="film-content"><div class="subList subListHeader"><span class="episodenum">Release</span></div>` +
				sousTitresRow("download/aaaaaa0001/Film.%282020%29.720p.HDTV.x264-OTHER.zip", "HDTV", "", "fr") +
				sousTitresRow("download/aaaaaa0002/Film.%282020%29.ENFR.zip", "WEB", "", "en", "fr") +
				sousTitresRow("download/aaaaaa0003/Le.Film.zip", "RIP", "", "fr") +
				sousTitresRow("../series/download/aaaaaa0004/Film.%282020%29.zip", "RIP", "", "fr") +
				sousTitresRow("https://example.invalid/films/download/aaaaaa0005/Film.%282020%29.zip", "RIP", "", "fr") +
				sousTitresRow("download/aaaaaa0006/Film.(2020).Other.zip", "RIP", "", "de") +
				`</div>`))
		case "/series/show_name.html":
			w.Write([]byte(`<div id="saison-2" class="saison">` +
				sousTitresRow("download/bbbbbb0001/Show.Name.2x03.ENFR.zip", "2&times;03", "", "en", "fr") +
				sousTitresRow("download/bbbbbb0002/Show.Name.2x04.FR.zip", "2&times;04", "", "fr") +
				sousTitresRow("download/bbbbbb0003/Show.Name.S02.WEB.FR.zip", "S2", "", "fr") +
				sousTitresRow("download/bbbbbb0004/Show.Name.Minisodes.S2.FR.zip", "S2", "", "fr") +
				sousTitresRow("download/bbbbbb0005/Show.Name.3x03.FR.zip", "2&times;03", "", "fr") +
				sousTitresRow("download/bbbbbb0006/Show.Name.S01.FR.zip", "S1", "", "fr") +
				`</div>`))
		case "/films/download/aaaaaa0001/Film.%282020%29.720p.HDTV.x264-OTHER.zip":
			archive(archiveMember{name: "Film.2020.720p.HDTV.x264-OTHER.srt", data: []byte(frenchSRT)})
		case "/films/download/aaaaaa0002/Film.%282020%29.ENFR.zip":
			archive(archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.en.srt", data: []byte(testSRT)},
				archiveMember{name: "Film.2020.1080p.WEB-DL.H264-GRP.fr.srt", data: []byte(frenchSRT)})
		case "/series/download/bbbbbb0001/Show.Name.2x03.ENFR.zip":
			// Neither file says it is French, so a bilingual archive cannot be trusted for it.
			archive(archiveMember{name: "Show.Name.2x03.1080p.WEB.H264-GRP.srt", data: []byte(frenchSRT)},
				archiveMember{name: "Show.Name.2x03.1080p.WEB.H264-GRP.en.srt", data: []byte(testSRT)})
		case "/series/download/bbbbbb0003/Show.Name.S02.WEB.FR.zip":
			archive(archiveMember{name: "Show.Name.S02E02.1080p.WEB.H264-GRP.srt", data: []byte(testSRT)},
				archiveMember{name: "Show.Name.S02E03.1080p.WEB.H264-GRP.AAC.srt", data: []byte(frenchSRT)})
		case "/films/download/aaaaaa0003/Le.Film.zip":
			w.Write([]byte("<html><body>Fichier introuvable</body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func newTestSousTitres(t *testing.T, requests *[]string) *sousTitres {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(sousTitresFixtures(t, requests))
	t.Cleanup(server.Close)
	provider, err := newSousTitres(Provider{ID: "soustitreseu", Name: "Sous-Titres.eu", Type: providerTypeSousTitres, Settings: map[string]string{"endpoint": server.URL}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestSousTitresFindsMovieArchivesAndVerifiesBilingualOnes(t *testing.T) {
	var requests []string
	provider := newTestSousTitres(t, &requests)
	ctx := context.Background()
	video := "Film.2020.1080p.WEB-DL.H264-GRP"
	query := SearchQuery{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"fr"}, VideoName: video, Video: videoRelease{Details: quality.Parse(video)}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// The remake, the sequel and links off the site, outside the film folder or in other languages are left out.
	a, b, c := "films/aaaaaa0001/Film.%282020%29.720p.HDTV.x264-OTHER.zip", "films/aaaaaa0002/Film.%282020%29.ENFR.zip:fr", "films/aaaaaa0003/Le.Film.zip"
	if ids := resultIDs(results); !slices.Equal(ids, []string{a, b, c}) || !slices.Equal(requests, []string{"/search.html?q=Film", "/films/film.html"}) {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	if got := results[0]; got.Release != "Film.(2020).720p.HDTV.x264-OTHER" || got.MatchedBy != matchID || got.verifiedOnly || !results[1].verifiedOnly || !results[2].verifiedOnly {
		t.Fatalf("results = %+v", results)
	}
	// An unattended search reads two archives and pins the French file of the bilingual one.
	query.Verify = true
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if got := results[1]; got.member != "Film.2020.1080p.WEB-DL.H264-GRP.fr.srt" || got.MatchedBy != matchID || got.verifiedOnly || results[2].MatchedBy != matchTitle ||
		len(requests) != 6 || strings.Contains(strings.Join(requests, "\n"), "Le.Film") {
		t.Fatalf("verified = %+v, %v", results, requests)
	}
	// A queued download needs only the ID and reuses the archive just read.
	if downloaded, err := provider.Download(ctx, b); err != nil || archiveKind(downloaded.Data) != "zip" || len(requests) != 6 {
		t.Fatalf("queued download = %v, %v", err, requests)
	} else if prepared, err := prepareDownload(downloaded, Video{Kind: KindMovie, Path: video + ".mkv"}, DownloadRequest{}); err != nil || string(prepared.Data) != frenchSRT {
		t.Fatalf("language from bilingual ID = %q, %v", prepared.Data, err)
	}
	if _, err := provider.Download(ctx, c); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("removed file = %v", err)
	}
	for _, id := range []string{"", "films/aaaaaa0001/../x.zip", "films/aaaaaa0001/Film.(2020).zip", "films/aaaaaa0001/Film.%2F.zip", "films/aaaaaa0001/.zip", "other/aaaaaa0001/Film.zip", "films/AAAAAA0001/Film.zip", "films/aaaaaa0001/Film.srt"} {
		if _, err := provider.Download(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", id, err)
		}
	}
	before := len(requests)
	for _, query := range []SearchQuery{
		{Type: KindMovie, Query: "Film", Year: 2020, Languages: []string{"de"}},
		{Type: KindMovie, Query: "Film", Languages: []string{"fr"}},
		{Type: KindEpisode, Query: "Show Name", Season: 2, Languages: []string{"fr"}},
	} {
		if results, err := provider.Search(ctx, query); err != nil || len(results) != 0 || len(requests) != before {
			t.Fatalf("search %+v = %v, %v, %v", query, results, err, requests)
		}
	}
	if message, err := provider.Test(ctx); err != nil || message == "" {
		t.Fatalf("test = %q, %v", message, err)
	}
}

func TestSousTitresMatchesTheEpisodeAndItsSeasonPack(t *testing.T) {
	var requests []string
	provider := newTestSousTitres(t, &requests)
	ctx := context.Background()
	video := "Show.Name.S02E03.1080p.WEB.H264-GRP"
	query := SearchQuery{Type: KindEpisode, Query: "Show Name", Season: 2, Episode: 3, Languages: []string{"fr", "en"}, VideoName: video, Video: videoRelease{Details: quality.Parse(video)}}
	results, err := provider.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	// Other episodes and seasons, minisodes and a name for another episode are left out; each language of a
	// bilingual archive is its own result.
	pack := "series/bbbbbb0003/Show.Name.S02.WEB.FR.zip" + packSuffix
	if ids := resultIDs(results); !slices.Equal(ids, []string{"series/bbbbbb0001/Show.Name.2x03.ENFR.zip:en", "series/bbbbbb0001/Show.Name.2x03.ENFR.zip:fr", pack}) ||
		requests[1] != "/series/show_name.html" {
		t.Fatalf("results = %v, requests = %v", ids, requests)
	}
	// Unattended, the bilingual archive names no French file, so the season pack's file for the episode is pinned.
	query.Verify, query.Languages = true, []string{"fr"}
	before := len(requests)
	if results, err = provider.Search(ctx, query); err != nil {
		t.Fatal(err)
	}
	if got := results[1]; got.member != "Show.Name.S02E03.1080p.WEB.H264-GRP.AAC.srt" || got.MatchedBy != matchID || !results[0].verifiedOnly ||
		len(requests) != before+4 {
		t.Fatalf("verified = %+v, %v", results, requests[before:])
	}
	if downloaded, err := provider.Download(ctx, pack); err != nil || len(requests) != before+4 {
		t.Fatalf("queued pack = %+v, %v", downloaded, err)
	}
	downloaded, err := provider.Download(ctx, results[0].FileID)
	if err != nil {
		t.Fatal(err)
	}
	episode := Video{Kind: KindEpisode, Season: 2, Episode: 3, Path: video + ".mkv"}
	if _, err := prepareDownload(downloaded, episode, DownloadRequest{Language: "fr"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("manual download accepted an untagged subtitle from a bilingual archive: %v", err)
	}
}
