package cardigann

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseAndExecuteHTMLWithFormLoginAndDownloadScrape(t *testing.T) {
	const defYAML = `
id: fixture-html
name: Fixture HTML Tracker
description: Private HTML tracker fixture
language: en-US
type: private
encoding: UTF-8
links:
  - https://tracker.example/
caps:
  categorymappings:
    - {id: 1, cat: Movies/HD, desc: "Movies HD"}
settings:
  - name: username
    type: text
    label: Username
  - name: password
    type: password
    label: Password
login:
  path: login.php
  method: form
  form: form#login
  inputs:
    user: "{{ .Config.username }}"
    pass: "{{ .Config.password }}"
  selectorinputs:
    csrf:
      selector: input[name="csrf"]
      attribute: value
  error:
    - selector: div.login-error
  test:
    path: index.php
    selector: a[href="/logout"]
search:
  paths:
    - path: browse.php
  inputs:
    q: "{{ .Keywords }}"
    $raw: "{{ range .Categories }}&cat[]={{.}}{{end}}"
  rows:
    selector: table.torrents tbody tr.item
    after: 1
    filters:
      - name: andmatch
  fields:
    category:
      selector: td.cat
      attribute: data-cat
    title_raw:
      selector: a.title
      remove: span.badge
    title:
      text: "{{ .Result.title_raw }}"
      filters:
        - name: re_replace
          args: ["(?i)\\b(MULTI(?!.*ENGLISH))\\b", "$1-FIXED"]
    details:
      selector: a.title
      attribute: href
    size:
      selector: td.size
    seeders:
      selector: td.seeds
    leechers:
      selector: td.leeches
    date:
      selector: td.date
      filters:
        - name: dateparse
          args: "yyyy-MM-dd HH:mm:ss zzz"
    downloadvolumefactor:
      case:
        span.freeleech: 0
        "*": 1
download:
  before:
    path: thanks.php
    method: post
    inputs:
      id: "{{ .DownloadUri.Query.id }}"
  selectors:
    - selector: a.dl-link
      attribute: href
`
	var thanked bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login.php":
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`<form id="login" action="/login.php"><input type="hidden" name="csrf" value="tok123"><input name="user"><input name="pass"></form>`))
				return
			}
			_ = r.ParseForm()
			if r.FormValue("csrf") != "tok123" || r.FormValue("user") != "alice" || r.FormValue("pass") != "s3cret" {
				_, _ = w.Write([]byte(`<div class="login-error">Invalid login</div>`))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "valid-session", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/index.php":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "valid-session" {
				_, _ = w.Write([]byte(`<div class="login-error">Not logged in</div>`))
				return
			}
			_, _ = w.Write([]byte(`<a href="/logout">Logout</a>`))
		case "/browse.php":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "valid-session" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("q") != "Matrix" || r.URL.Query().Get("cat[]") != "1" {
				t.Errorf("unexpected search query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`<table class="torrents"><tbody>
				<tr class="item">
					<td class="cat" data-cat="1"></td>
					<td><a class="title" href="/details.php?id=42">The Matrix 1999 MULTI 1080p<span class="badge">NEW</span></a><span class="freeleech">FL</span></td>
					<td class="size">4.5 GB</td>
					<td class="seeds">25</td>
					<td class="leeches">3</td>
				</tr>
				<tr class="extra"><td class="date">2026-05-01 12:30:00 +00:00</td></tr>
				<tr class="item">
					<td class="cat" data-cat="1"></td>
					<td><a class="title" href="/details.php?id=99">Unrelated Movie 2020</a></td>
					<td class="size">1 GB</td>
					<td class="seeds">5</td>
					<td class="leeches">1</td>
				</tr>
				<tr class="extra"><td class="date">2026-05-01 12:00:00 +00:00</td></tr>
			</tbody></table>`))
		case "/thanks.php":
			_ = r.ParseForm()
			if r.FormValue("id") == "42" {
				thanked = true
			}
			w.WriteHeader(http.StatusOK)
		case "/details.php":
			_, _ = w.Write([]byte(`<a class="dl-link" href="/download/42.torrent">Download</a>`))
		case "/download/42.torrent":
			_, _ = w.Write([]byte("d8:announce15:https://t/a.phpe"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	def, err := ParseDefinition([]byte(strings.ReplaceAll(defYAML, "https://tracker.example/", srv.URL+"/")))
	if err != nil {
		t.Fatalf("ParseDefinition: %v", err)
	}
	if !def.Supported() || !def.IsPrivate() {
		t.Fatalf("expected supported private definition")
	}
	cfg, err := def.Configure(map[string]any{"username": "alice", "password": "s3cret"})
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}

	exec := &Executor{Client: srv.Client(), AllowLoopback: true}
	sess, err := exec.Login(context.Background(), def, cfg, Session{})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if len(sess.Cookies) == 0 || sess.Cookies[0].Name != "sid" {
		t.Fatalf("expected persisted sid cookie, got %+v", sess.Cookies)
	}

	results, sess, err := exec.Search(context.Background(), def, cfg, sess, "Matrix")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result after andmatch, got %d: %+v", len(results), results)
	}
	r := results[0]
	if r.Title != "The Matrix 1999 MULTI-FIXED 1080p" {
		t.Fatalf("unexpected title: %q", r.Title)
	}
	if r.Seeders != 25 || r.Leechers != 3 || r.Category != "Movies/HD" || !r.Private || !r.NeedsDownloadResolve {
		t.Fatalf("unexpected result metadata: %+v", r)
	}
	if r.Size != int64(4.5*1024*1024*1024) {
		t.Fatalf("unexpected size: %d", r.Size)
	}
	if !r.Published.Equal(time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)) {
		t.Fatalf("unexpected pubdate: %v", r.Published)
	}

	payload, magnet, _, err := exec.ResolveDownload(context.Background(), def, cfg, sess, r.Link)
	if err != nil {
		t.Fatalf("ResolveDownload: %v", err)
	}
	if !thanked || magnet != "" || string(payload) != "d8:announce15:https://t/a.phpe" {
		t.Fatalf("unexpected download resolution: thanked=%v magnet=%q payload=%q", thanked, magnet, string(payload))
	}
}

func TestJSONMultipleRowsAndXMLFeeds(t *testing.T) {
	const jsonDefYAML = `
id: fixture-json
name: Fixture JSON
type: public
links:
  - https://json.example/
caps:
  categorymappings:
    - {id: 1, cat: Movies/HD}
settings:
  - name: api-url
    type: text
    default: json.example
search:
  paths:
    - path: "api/movies.json"
      response:
        type: json
  inputs:
    q: "{{ .Keywords }}"
  rows:
    selector: data.movies
    attribute: torrents
    multiple: true
  fields:
    title:
      text: "{{ .Result.movie_name }} {{ .Result.quality }}"
    movie_name:
      selector: title
    quality:
      selector: quality
    infohash:
      selector: hash
    size:
      selector: size_bytes
    seeders:
      selector: seeds
    leechers:
      selector: peers
`
	// Note: put movie_name/quality BEFORE title so sequential evaluation populates .Result first.
	orderedYAML := strings.Replace(jsonDefYAML,
		"    title:\n      text: \"{{ .Result.movie_name }} {{ .Result.quality }}\"\n    movie_name:\n      selector: title\n    quality:\n      selector: quality",
		"    movie_name:\n      selector: title\n    quality:\n      selector: quality\n    title:\n      text: \"{{ .Result.movie_name }} {{ .Result.quality }}\"",
		1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/movies.json":
			_, _ = w.Write([]byte(`{"data":{"movies":[{"title":"Arrival","torrents":[{"quality":"1080p","hash":"0123456789abcdef0123456789abcdef01234567","size_bytes":2000000,"seeds":12,"peers":2},{"quality":"2160p","hash":"fedcba9876543210fedcba9876543210fedcba98","size_bytes":8000000,"seeds":40,"peers":5}]}]}}`))
		case "/rss.xml":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa"><channel><item><title>Sample Anime</title><guid>https://xml.example/view/7</guid><link>https://xml.example/dl/7.torrent</link><nyaa:seeders>99</nyaa:seeders><nyaa:leechers>4</nyaa:leechers><nyaa:size>1.2 GiB</nyaa:size><nyaa:infoHash>aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa</nyaa:infoHash></item></channel></rss>`))
		}
	}))
	defer srv.Close()

	def, err := ParseDefinition([]byte(strings.ReplaceAll(orderedYAML, "https://json.example/", srv.URL+"/")))
	if err != nil {
		t.Fatalf("ParseDefinition JSON: %v", err)
	}
	cfg, err := def.Configure(nil)
	if err != nil {
		t.Fatalf("Configure JSON: %v", err)
	}
	exec := &Executor{Client: srv.Client(), AllowLoopback: true}
	results, _, err := exec.Search(context.Background(), def, cfg, Session{}, "Arrival")
	if err != nil {
		t.Fatalf("Search JSON: %v", err)
	}
	if len(results) != 2 || results[0].Title != "Arrival 1080p" || results[1].Title != "Arrival 2160p" || results[1].Seeders != 40 {
		t.Fatalf("unexpected JSON results: %+v", results)
	}

	const xmlDefYAML = `
id: fixture-xml
name: Fixture XML
type: public
links:
  - https://xml.example/
search:
  paths:
    - path: rss.xml
      response:
        type: xml
  rows:
    selector: item
  fields:
    title:
      selector: title
    download:
      selector: link
    seeders:
      selector: nyaa\:seeders
    leechers:
      selector: nyaa\:leechers
    size:
      selector: nyaa\:size
    infohash:
      selector: nyaa\:infoHash
`
	xmlDef, err := ParseDefinition([]byte(strings.ReplaceAll(xmlDefYAML, "https://xml.example/", srv.URL+"/")))
	if err != nil {
		t.Fatalf("ParseDefinition XML: %v", err)
	}
	xmlCfg, _ := xmlDef.Configure(nil)
	xmlRes, _, err := exec.Search(context.Background(), xmlDef, xmlCfg, Session{}, "")
	if err != nil {
		t.Fatalf("Search XML: %v", err)
	}
	if len(xmlRes) != 1 || xmlRes[0].Title != "Sample Anime" || xmlRes[0].Seeders != 99 || xmlRes[0].InfoHash != strings.Repeat("a", 40) {
		t.Fatalf("unexpected XML results: %+v", xmlRes)
	}
}

func TestCatalogFallbackDiskCacheAndCustomOverlay(t *testing.T) {
	const sampleYAML = `
id: sample-pub
name: Sample Public
type: public
links:
  - https://sample.example/
search:
  paths:
    - path: search
  rows:
    selector: tr
  fields:
    title:
      selector: td
`
	var tarBuf bytes.Buffer
	gz := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "Indexers-master/definitions/v11/sample-pub.yml", Mode: 0o644, Size: int64(len(sampleYAML))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(sampleYAML)); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bundle.json.gz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(tarBuf.Bytes())
	}))
	defer srv.Close()

	dir := t.TempDir()
	cat := NewCatalog(CatalogOptions{
		DataDir:     dir,
		BundleURL:   srv.URL + "/bundle.json.gz",
		FallbackURL: srv.URL + "/fallback.tar.gz",
		HTTPClient:  srv.Client(),
	})
	defs, stale, err := cat.All(context.Background())
	if err != nil || stale || defs["sample-pub"] == nil {
		t.Fatalf("expected fallback load: err=%v stale=%v defs=%v", err, stale, defs)
	}
	if _, err := os.Stat(filepath.Join(dir, "definitions", "catalog.json.gz")); err != nil {
		t.Fatalf("expected cached bundle on disk: %v", err)
	}

	// Add a custom YAML override and verify it overlays the cached catalog offline.
	customDir := filepath.Join(dir, "definitions", "custom")
	if err := os.MkdirAll(customDir, 0o700); err != nil {
		t.Fatal(err)
	}
	customYAML := strings.Replace(sampleYAML, "Sample Public", "Custom Sample Override", 1)
	if err := os.WriteFile(filepath.Join(customDir, "sample-pub.yml"), []byte(customYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	offline := NewCatalog(CatalogOptions{
		DataDir:   dir,
		BundleURL: "http://127.0.0.1:1/unreachable",
	})
	defs2, _, err := offline.All(context.Background())
	if err != nil {
		t.Fatalf("expected disk cache restore: %v", err)
	}
	if defs2["sample-pub"] == nil || defs2["sample-pub"].Name != "Custom Sample Override" {
		t.Fatalf("expected custom overlay to win, got %+v", defs2["sample-pub"])
	}
}

func TestDownloadDirectHeadersPostAndBeforeInfoHash(t *testing.T) {
	var gotMethod, gotReferer string
	var thanked, detailsFetched bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download.php":
			gotMethod = r.Method
			gotReferer = r.Header.Get("Referer")
			_, _ = w.Write([]byte("d8:announce15:https://t/a.phpe"))
		case "/takethanks.php":
			_ = r.ParseForm()
			if r.FormValue("torrentid") == "77" {
				thanked = true
			}
			w.WriteHeader(http.StatusOK)
		case "/get_srv_details.php":
			if r.URL.Query().Get("id") != "55" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<ul><li>Hash: 0123456789ABCDEF0123456789ABCDEF01234567</li></ul><div class="b">Before Title</div>`))
		case "/details.php":
			detailsFetched = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	exec := &Executor{Client: srv.Client(), AllowLoopback: true}

	// S1: download with only method + headers + before must download directly without scraping.
	directYAML := `
id: direct-post
name: Direct Post
type: public
links:
  - ` + srv.URL + `/
download:
  method: post
  headers:
    Referer: ["{{ .Config.sitelink }}torrents.php"]
  before:
    path: takethanks.php
    method: post
    inputs:
      torrentid: "{{ .DownloadUri.Query.id }}"
search:
  paths:
    - path: browse
  rows:
    selector: tr
  fields:
    title:
      selector: td
`
	directDef, err := ParseDefinition([]byte(directYAML))
	if err != nil {
		t.Fatal(err)
	}
	directCfg, _ := directDef.Configure(nil)
	payload, magnet, _, err := exec.ResolveDownload(context.Background(), directDef, directCfg, Session{}, srv.URL+"/download.php?id=77")
	if err != nil {
		t.Fatalf("direct POST download: %v", err)
	}
	if !thanked || gotMethod != http.MethodPost || gotReferer != srv.URL+"/torrents.php" || magnet != "" || string(payload) != "d8:announce15:https://t/a.phpe" {
		t.Fatalf("unexpected direct download: thanked=%v method=%q referer=%q magnet=%q payload=%q", thanked, gotMethod, gotReferer, magnet, string(payload))
	}

	// S2: infohash.usebeforeresponse extracts hash and title from the before response without fetching details.
	beforeHashYAML := `
id: before-hash
name: Before Hash
type: public
links:
  - ` + srv.URL + `/
download:
  before:
    path: get_srv_details.php
    inputs:
      action: 2
      id: "{{ .DownloadUri.Query.id }}"
  infohash:
    usebeforeresponse: true
    hash:
      selector: li:first-child
      filters:
        - name: regexp
          args: "([A-Fa-f0-9]{40})"
    title:
      selector: div.b
      filters:
        - name: trim
        - name: validfilename
search:
  paths:
    - path: browse
  rows:
    selector: tr
  fields:
    title:
      selector: td
`
	beforeDef, err := ParseDefinition([]byte(beforeHashYAML))
	if err != nil {
		t.Fatal(err)
	}
	beforeCfg, _ := beforeDef.Configure(nil)
	_, magnet, _, err = exec.ResolveDownload(context.Background(), beforeDef, beforeCfg, Session{}, srv.URL+"/details.php?id=55")
	if err != nil {
		t.Fatalf("usebeforeresponse download: %v", err)
	}
	if detailsFetched || magnet != "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Before+Title" {
		t.Fatalf("unexpected before-response magnet: detailsFetched=%v magnet=%q", detailsFetched, magnet)
	}
}

func TestJSONSearchReauthenticatesOnHTTPLoginRedirect(t *testing.T) {
	logins := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`<form name="login-form" action="/login"><input name="username"><input name="password"></form>`))
				return
			}
			logins++
			http.SetCookie(w, &http.Cookie{Name: "tl_sess", Value: "fresh", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/api/list":
			if c, err := r.Cookie("tl_sess"); err != nil || c.Value != "fresh" {
				// Mimic TorrentLeech returning HTTP 200 HTML login page when session expires.
				_, _ = w.Write([]byte(`<html><body><form name="login-form"></form></body></html>`))
				return
			}
			_, _ = w.Write([]byte(`{"torrentList":[{"name":"Recovered Release","filename":"r.torrent","fid":"9","size":2048,"seeders":5,"leechers":1}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	defYAML := `
id: tl-fixture
name: TL Fixture
type: private
links:
  - ` + srv.URL + `/
settings:
  - name: username
    type: text
  - name: password
    type: password
login:
  path: login
  method: form
  form: form[name="login-form"]
  inputs:
    username: "{{ .Config.username }}"
    password: "{{ .Config.password }}"
  error:
    - selector: form[name="login-form"]
      message:
        text: "Login page detected"
search:
  paths:
    - path: api/list
      response:
        type: json
  rows:
    selector: torrentList
  fields:
    title:
      selector: name
    download:
      text: "/download/{{ .Result.fid }}"
    fid:
      selector: fid
    size:
      selector: size
    seeders:
      selector: seeders
    leechers:
      selector: leechers
`
	// Put fid before download so sequential evaluation populates .Result.fid first.
	defYAML = strings.Replace(defYAML, "    download:\n      text: \"/download/{{ .Result.fid }}\"\n    fid:\n      selector: fid", "    fid:\n      selector: fid\n    download:\n      text: \"/download/{{ .Result.fid }}\"", 1)
	def, err := ParseDefinition([]byte(defYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := def.Configure(map[string]any{"username": "u", "password": "p"})
	exec := &Executor{Client: srv.Client(), AllowLoopback: true}
	expired := Session{Cookies: []StoredCookie{{Name: "tl_sess", Value: "stale", Path: "/"}}}
	results, updated, err := exec.Search(context.Background(), def, cfg, expired, "Recovered")
	if err != nil {
		t.Fatalf("expected reauth + search recovery, got err: %v", err)
	}
	if logins != 1 || len(results) != 1 || results[0].Title != "Recovered Release" {
		t.Fatalf("unexpected recovery result: logins=%d results=%+v", logins, results)
	}
	if len(updated.Cookies) == 0 || updated.Cookies[0].Value != "fresh" {
		t.Fatalf("expected refreshed session cookie, got %+v", updated.Cookies)
	}
}

func TestNetUnicodeBlockRegexAndPathSpaces(t *testing.T) {
	var rawURLs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawURLs = append(rawURLs, r.RequestURI)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"The Matrix 1999","info_hash":"0123456789abcdef0123456789abcdef01234567","size":"1048576","seeders":"42","leechers":"3"}]`))
	}))
	defer srv.Close()

	// Matches The Pirate Bay's .NET Unicode block regex and Cyrillic definitions while encoding path spaces.
	defYAML := `id: tpb-like
name: TPB Like
type: public
links:
  - "` + srv.URL + `/"
search:
  keywordsfilters:
    - name: re_replace
      args: ["\\p{IsCJKUnifiedIdeographs}", ""]
    - name: re_replace
      args: ["\\p{IsCyrillic}", ""]
  paths:
    - path: "q.php?q={{ .Keywords }}&cat=201"
      response:
        type: json
  rows:
    selector: "$"
  fields:
    title:
      selector: name
    infohash:
      selector: info_hash
    size:
      selector: size
    seeders:
      selector: seeders
    leechers:
      selector: leechers
`
	def, err := ParseDefinition([]byte(defYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := def.Configure(nil)
	exec := &Executor{Client: srv.Client(), AllowLoopback: true}
	results, _, err := exec.Search(context.Background(), def, cfg, Session{}, "The Matrix 1999 тест 漢字")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(results) != 1 || results[0].Title != "The Matrix 1999" {
		t.Fatalf("unexpected results = %+v", results)
	}
	if len(rawURLs) != 1 || strings.Contains(rawURLs[0], " ") || !strings.Contains(rawURLs[0], "The%20Matrix%201999") {
		t.Fatalf("unexpected encoded request URI = %v", rawURLs)
	}
}
