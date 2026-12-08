package torrents

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCardigannPublicIndexerSearchAndGrab(t *testing.T) {
	ctx := context.Background()
	torrentFile := torrentFileWithPrivacy(t, false)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rss":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa"><channel><item><title>Fixture Film</title><guid>https://nyaa.invalid/view/123</guid><link>/download/123.torrent</link><pubDate>Sun, 10 May 2020 12:00:00 +0000</pubDate><nyaa:size>1.5 MiB</nyaa:size><nyaa:category>Anime</nyaa:category><nyaa:seeders>7</nyaa:seeders><nyaa:leechers>1</nyaa:leechers></item></channel></rss>`))
		case "/download/123.torrent":
			_, _ = w.Write(torrentFile)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	defYAML := `
id: fixture-public
name: Fixture Public
type: public
links:
  - ` + srv.URL + `/
caps:
  categorymappings:
    - {id: 1, cat: Movies/HD}
search:
  paths:
    - path: rss
      response:
        type: xml
  inputs:
    q: "{{ .Keywords }}"
  rows:
    selector: item
  fields:
    title:
      selector: title
    download:
      selector: link
    date:
      selector: pubDate
    size:
      selector: nyaa\:size
    category:
      selector: nyaa\:category
    seeders:
      selector: nyaa\:seeders
    leechers:
      selector: nyaa\:leechers
`
	s, err := New(ctx, testPool(t), Options{Directory: t.TempDir(), Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.definitions.SetDefinitionsForTest(map[string]string{"fixture-public": defYAML}); err != nil {
		t.Fatal(err)
	}

	in := SourceInput{DefinitionID: "fixture-public", Name: "Fixture Public", Enabled: true}
	src, err := s.CreateSource(ctx, in)
	if err != nil || src.DefinitionID != "fixture-public" || src.URL != strings.TrimRight(srv.URL, "/") {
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
	for _, bad := range []SourceInput{
		{DefinitionID: "fixture-public", Name: "Bad", APIKey: "private-key"},
		{DefinitionID: "fixture-public", Name: "Bad", URL: "https://other.invalid"},
	} {
		if _, err := s.CreateSource(ctx, bad); err == nil {
			t.Fatal("accepted a custom address or key")
		}
	}
	results, err := s.MediaSearch(ctx, "Fixture Film")
	if err != nil || len(results.Results) != 1 || len(results.Errors) != 0 {
		t.Fatalf("search: %+v %v", results, err)
	}
	item := results.Results[0]
	if item.Title != "Fixture Film" || item.Size != 1572864 || item.Seeders != 7 || item.Published.Year() != 2020 {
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
}
