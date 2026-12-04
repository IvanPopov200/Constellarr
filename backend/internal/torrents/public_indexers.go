package torrents

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
)

func publicIndexerURL(id string) string {
	switch id {
	case "internetarchive":
		return "https://archive.org"
	case "nyaasi":
		return "https://nyaa.si"
	case "thepiratebay":
		return "https://apibay.org"
	}
	return ""
}

func supportsPublicIndexer(id string) bool { return publicIndexerURL(id) != "" }

func publicDestination(id string, target *url.URL) bool {
	if target.Scheme != "https" || target.User != nil || explicitPort(target) != "" {
		return false
	}
	host := strings.ToLower(target.Hostname())
	switch id {
	case "internetarchive":
		// Archive serves its torrent files from regional hosts such as dn720709.ca.archive.org.
		return host == "archive.org" || strings.HasSuffix(host, ".archive.org")
	case "nyaasi":
		return host == "nyaa.si"
	case "thepiratebay":
		return host == "apibay.org"
	}
	return false
}

func (s *Service) publicItems(ctx context.Context, source storedSource, query string) ([]torznabItem, error) {
	switch source.source.DefinitionID {
	case "internetarchive":
		body, err := s.fetch(ctx, source, "/advancedsearch.php?"+archiveSearch(query))
		if err != nil {
			return nil, err
		}
		return archiveItems(body)
	case "nyaasi":
		values := url.Values{"page": {"rss"}}
		if query != "" {
			values.Set("q", query)
		}
		body, err := s.fetch(ctx, source, "/?"+values.Encode())
		if err != nil {
			return nil, err
		}
		return nyaaItems(body)
	case "thepiratebay":
		path := "/precompiled/data_top100_recent.json"
		if query != "" {
			path = "/q.php?" + url.Values{"q": {query}}.Encode()
		}
		body, err := s.fetch(ctx, source, path)
		if err != nil {
			return nil, err
		}
		return apiBayItems(body)
	}
	return nil, errors.New("unsupported public indexer")
}

func archiveSearch(query string) string {
	terms := []string{`format:"Archive BitTorrent"`}
	for _, word := range strings.Fields(query) {
		term := "title:" + strconv.Quote(word)
		if year, err := strconv.Atoi(word); err == nil && len(word) == 4 && year >= 1888 && year < 2100 {
			term = "(" + term + " OR year:" + word + ")"
		}
		terms = append(terms, term)
	}
	order := "downloads desc"
	if query == "" {
		order = "publicdate desc"
	}
	return url.Values{
		"q": {strings.Join(terms, " AND ")}, "rows": {"100"}, "output": {"json"},
		"fl[]": {"identifier,title,mediatype,item_size,publicdate"}, "sort[]": {order},
	}.Encode()
}

var archiveIdentifier = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,255}$`)

func archiveItems(body []byte) ([]torznabItem, error) {
	var page struct {
		Response struct{ Docs []json.RawMessage } `json:"response"`
	}
	if err := json.Unmarshal(body, &page); err != nil || page.Response.Docs == nil {
		return nil, errors.New("Internet Archive did not return search results")
	}
	items := make([]torznabItem, 0, len(page.Response.Docs))
	for _, raw := range page.Response.Docs {
		var record struct {
			Identifier string
			Title      string
			Mediatype  string
			Publicdate string
			Size       int64 `json:"item_size"`
		}
		if err := json.Unmarshal(raw, &record); err != nil || !archiveIdentifier.MatchString(record.Identifier) {
			continue
		}
		id := record.Identifier
		items = append(items, torznabItem{
			GUID: id, Title: firstNonEmpty(strings.TrimSpace(record.Title), id), SizeBytes: record.Size,
			Category: []string{record.Mediatype}, PubDate: record.Publicdate,
			Link: "/download/" + id + "/" + id + "_archive.torrent",
		})
	}
	return items, nil
}

func nyaaItems(body []byte) ([]torznabItem, error) {
	var feed struct {
		XMLName xml.Name `xml:"rss"`
		Channel *struct {
			Items []struct {
				GUID     string `xml:"guid"`
				Title    string `xml:"title"`
				Link     string `xml:"link"`
				PubDate  string `xml:"pubDate"`
				Hash     string `xml:"infoHash"`
				Size     string `xml:"size"`
				Category string `xml:"category"`
				Seeders  string `xml:"seeders"`
				Leechers string `xml:"leechers"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(body, &feed); err != nil || feed.Channel == nil {
		return nil, errors.New("Nyaa did not return an RSS feed")
	}
	items := make([]torznabItem, 0, len(feed.Channel.Items))
	for _, row := range feed.Channel.Items {
		guid, err := url.Parse(row.GUID)
		if err != nil || !publicDestination("nyaasi", guid) || !strings.HasPrefix(guid.Path, "/view/") {
			continue
		}
		id, err := strconv.ParseUint(strings.TrimPrefix(guid.Path, "/view/"), 10, 64)
		if err != nil || id == 0 {
			continue
		}
		number := strconv.FormatUint(id, 10)
		item := torznabItem{
			GUID: number, Title: row.Title, PubDate: row.PubDate, Category: []string{row.Category},
			Attrs: []torznabAttr{{"infohash", strings.TrimSpace(row.Hash)}, {"seeders", row.Seeders}, {"leechers", row.Leechers}},
		}
		size := strings.TrimSpace(row.Size)
		size = strings.TrimSuffix(strings.TrimSuffix(size, "Bytes"), "Byte")
		if parsed, err := humanize.ParseBytes(size); err == nil && parsed <= math.MaxInt64 {
			item.SizeBytes = int64(parsed)
		}
		if !strings.HasPrefix(row.Link, "magnet:") {
			item.Link = "/download/" + number + ".torrent"
		}
		items = append(items, item)
	}
	return items, nil
}

func apiBayItems(body []byte) ([]torznabItem, error) {
	var rows []struct {
		Name                            string
		ID, Seeders, Leechers, Category json.Number
		Hash                            string `json:"info_hash"`
		Size                            json.Number
		Added                           json.Number
	}
	if err := json.Unmarshal(body, &rows); err != nil || rows == nil {
		return nil, errors.New("The Pirate Bay did not return search results")
	}
	items := make([]torznabItem, 0, len(rows))
	for _, row := range rows {
		if row.ID == "" || row.ID == "0" || !validInfoHash(strings.ToLower(row.Hash)) {
			continue
		}
		size, _ := row.Size.Int64()
		item := torznabItem{
			GUID: row.Hash, Title: row.Name, SizeBytes: size, Category: []string{row.Category.String()},
			Attrs: []torznabAttr{{"infohash", row.Hash}, {"seeders", row.Seeders.String()}, {"leechers", row.Leechers.String()}},
		}
		if seconds, err := row.Added.Int64(); err == nil && seconds > 0 && seconds < 253402300800 {
			item.PubDate = time.Unix(seconds, 0).UTC().Format(time.RFC3339)
		}
		items = append(items, item)
	}
	return items, nil
}
