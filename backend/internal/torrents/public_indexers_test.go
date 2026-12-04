package torrents

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type indexerFixtureTransport func(*http.Request) (*http.Response, error)

func (f indexerFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDirectPublicIndexerSearchAndGrab(t *testing.T) {
	const archive = `{"response":{"docs":[{"identifier":"fixture-film","title":"Fixture Film","item_size":1572864,"mediatype":"movies","publicdate":"2020-05-10T12:00:00Z"},{"identifier":"../elsewhere","title":"Invalid download path"}]}}`
	const nyaa = `<rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa"><channel><item><title>Fixture Film</title><link>https://unrelated.invalid/wrong</link><guid>https://nyaa.si/view/123</guid><pubDate>Sun, 10 May 2020 12:00:00 +0000</pubDate><nyaa:size>1.5 MiB</nyaa:size><nyaa:category>Anime</nyaa:category><nyaa:seeders>7</nyaa:seeders><nyaa:leechers>1</nyaa:leechers></item></channel></rss>`
	const baySearch = `[{"id":"30","name":"Fixture Film","info_hash":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","seeders":"7","leechers":"1","size":"1572864","category":"201","added":"1589112000"}]`
	const bayFeed = `[{"id":30,"name":"Fixture Film","info_hash":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","seeders":7,"leechers":1,"size":1572864,"category":201,"added":1589112000}]`
	for _, tc := range []struct {
		id, host, search, recent, download, body, feed string
		seeders                                        int
	}{
		{"internetarchive", "archive.org", "/advancedsearch.php", "/advancedsearch.php", "/download/fixture-film/fixture-film_archive.torrent", archive, archive, -1},
		{"nyaasi", "nyaa.si", "/", "/", "/download/123.torrent", nyaa, nyaa, 7},
		{"thepiratebay", "apibay.org", "/q.php", "/precompiled/data_top100_recent.json", "", baySearch, bayFeed, 7},
	} {
		t.Run(tc.id, func(t *testing.T) {
			ctx := context.Background()
			s, err := New(ctx, testPool(t), Options{Directory: t.TempDir(), Testing: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			torrentFile := torrentFileWithPrivacy(t, false)
			s.httpClient.Transport = indexerFixtureTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != tc.host || r.URL.Scheme != "https" || r.URL.Query().Has("apikey") {
					t.Errorf("unexpected destination %v", r.URL.Redacted())
				}
				var body []byte
				switch {
				case tc.download != "" && r.URL.Path == tc.download:
					body = torrentFile
				case r.URL.Path == tc.search || r.URL.Path == tc.recent:
					term := r.URL.Query().Get("q")
					if tc.id == "internetarchive" && !strings.Contains(term, "Archive BitTorrent") {
						t.Error("missing torrent-format filter")
					}
					if tc.id == "nyaasi" && r.URL.Query().Get("page") != "rss" {
						t.Error("missing RSS format")
					}
					if strings.Contains(term, "Fixture") {
						body = []byte(tc.body)
					} else {
						body = []byte(tc.feed)
					}
				default:
					return nil, fmt.Errorf("unexpected endpoint %s", r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
			})
			in := SourceInput{DefinitionID: tc.id, Name: "Fixture", Enabled: true}
			src, err := s.CreateSource(ctx, in)
			if err != nil || src.DefinitionID != tc.id || src.URL != "https://"+tc.host {
				t.Fatalf("save: %+v %v", src, err)
			}
			again, err := s.CreateSource(ctx, in)
			if err != nil || again.ID != src.ID {
				t.Fatalf("duplicate created: %+v %v", again, err)
			}
			if _, err := s.UpdateSource(ctx, src.ID, SourceInput{Name: "Renamed", Enabled: true}); err != nil {
				t.Fatal(err)
			}
			test, err := s.TestSource(ctx, src.ID)
			if err != nil || !test.OK {
				t.Fatalf("test: %+v %v", test, err)
			}
			for _, bad := range []SourceInput{{DefinitionID: tc.id, Name: "Bad", APIKey: "private-key"}, {DefinitionID: tc.id, Name: "Bad", URL: "https://other.invalid"}} {
				if _, err := s.CreateSource(ctx, bad); err == nil {
					t.Fatal("accepted a custom address or key")
				}
			}
			results, err := s.MediaSearch(ctx, "Fixture Film")
			if err != nil || len(results.Results) != 1 || len(results.Errors) != 0 {
				t.Fatalf("search: %+v %v", results, err)
			}
			item := results.Results[0]
			if item.Title != "Fixture Film" || item.Size != 1572864 || item.Seeders != tc.seeders || item.Published.Year() != 2020 {
				t.Fatalf("incorrect native result: %+v", item)
			}
			job, err := s.AddFromResult(ctx, src.ID, item.ID, item.Title)
			if err != nil || job.SourceID != src.ID || job.InfoHash == "" || job.ReleaseID != item.ID || job.Status != statusQueued {
				t.Fatalf("grab: %+v %v", job, err)
			}
			feed, err := s.Feed(ctx)
			if err != nil || len(feed) != 1 || feed[0].ID != item.ID {
				t.Fatalf("recent feed: %+v %v", feed, err)
			}
		})
	}
}

func TestArchiveDownloadRedirects(t *testing.T) {
	for _, tc := range []struct {
		target  string
		allowed bool
	}{
		{"https://dl.us.archive.org/items/example/file.torrent", true},
		{"https://archive.org.example.invalid/file.torrent", false},
		{"http://dl.us.archive.org/file.torrent", false},
	} {
		calls := 0
		client := boundedHTTPClient()
		client.Transport = indexerFixtureTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("file")), Request: r}
			if calls == 1 {
				response.StatusCode = http.StatusFound
				response.Header.Set("Location", tc.target)
			}
			return response, nil
		})
		s := Service{httpClient: client}
		src := storedSource{source: Source{DefinitionID: "internetarchive", URL: publicIndexerURL("internetarchive")}}
		_, err := s.fetch(t.Context(), src, "/download/example/example_archive.torrent")
		if tc.allowed && (err != nil || calls != 2) || !tc.allowed && (err == nil || calls != 1) {
			t.Fatalf("redirect %s: %d requests, %v", tc.target, calls, err)
		}
	}
}
