package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const address = "127.0.0.1:41900"
const apiKey = "proof-api-key-2026"
const root = "/fixtures"

type movie struct {
	IMDbID, Title, Folder, FileName, SHA256 string
	Year                                    int
	Size                                    int64
}

var movies = []movie{
	{IMDbID: "tt9000001", Title: "Constellarr Usenet Proof"},
	{IMDbID: "tt9000002", Title: "Constellarr Torrent Proof"},
	{IMDbID: "tt9000003", Title: "Constellarr Migrated NZB"},
	{IMDbID: "tt9000004", Title: "Constellarr Migrated Torrent"},
}

type fixture struct {
	torrents map[string][]byte
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func main() {
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = root
	cfg.ListenHost = torrent.LoopbackListenHost
	cfg.ListenPort = 0
	cfg.NoDHT = true
	cfg.DisablePEX = true
	cfg.DisableTrackers = true
	cfg.NoDefaultPortForwarding = true
	cfg.DisableIPv6 = true
	cfg.Seed = true
	client, err := torrent.NewClient(cfg)
	check(err)
	defer client.Close()
	f := fixture{torrents: map[string][]byte{}}
	news := nntpServer{articles: map[string][]byte{}}
	for i := range movies {
		m := &movies[i]
		m.Year = 2024
		m.Folder = strings.ReplaceAll(m.Title, " ", ".") + ".2024.1080p.BluRay.x264-PROOF"
		m.FileName = m.Folder + ".mkv"
		path := filepath.Join(root, m.FileName)
		cmd := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-y", "-f", "lavfi", "-i", "testsrc2=size=128x96:rate=5", "-t", "1", "-c:v", "mpeg4", "-metadata", "title="+m.Title, path)
		cmd.Stderr = os.Stderr
		check(cmd.Run())
		payload, err := os.ReadFile(path)
		check(err)
		m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
		m.Size = int64(len(payload))
		news.articles[m.IMDbID+"@fixture"] = encodeArticle(m.FileName, payload)
		private := true
		info := metainfo.Info{PieceLength: 16 << 10, Private: &private}
		check(info.BuildFromFilePath(path))
		raw, err := bencode.Marshal(info)
		check(err)
		meta := metainfo.MetaInfo{InfoBytes: raw, Announce: "http://" + address + "/announce"}
		var buf bytes.Buffer
		check(meta.Write(&buf))
		f.torrents[m.IMDbID] = buf.Bytes()
		seed, err := client.AddTorrent(&meta)
		check(err)
		check(seed.VerifyData())
		select {
		case <-seed.Complete().On():
		case <-time.After(30 * time.Second):
			log.Fatal("seed did not verify: ", m.Title)
		}
	}
	manifest, err := json.Marshal(movies)
	check(err)
	check(os.WriteFile(filepath.Join(root, "movies.json"), manifest, 0644))
	listener, err := net.Listen("tcp", "127.0.0.1:41902")
	check(err)
	go func() {
		for {
			conn, err := listener.Accept()
			check(err)
			go news.serve(conn)
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	var cloudMu sync.Mutex
	var credential string
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		cloudMu.Lock()
		defer cloudMu.Unlock()
		auth := r.Header.Get("Authorization")
		if r.Method == "PUT" && r.URL.Path == "/v1/installation" && strings.HasPrefix(auth, "Bearer ") && len(auth) == 71 {
			credential = auth
			writeJSON(w, 200, map[string]bool{"aiAvailable": true})
			return
		}
		if credential == "" || credential != auth {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/metadata/":
			r.URL.Path = "/omdb/"
			mux.ServeHTTP(w, r)
		case "/v1/report":
			writeJSON(w, 200, map[string]bool{"ok": true})
		default:
			writeJSON(w, 200, map[string]any{"results": []any{}})
		}
	})
	mux.HandleFunc("GET /omdb/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var hits []map[string]string
		for _, m := range movies {
			item := map[string]string{"Title": m.Title, "imdbID": m.IMDbID, "Year": "2024", "Type": "movie", "Poster": "N/A", "Response": "True"}
			if q.Get("i") == m.IMDbID {
				writeJSON(w, 200, item)
				return
			}
			if strings.Contains(strings.ToLower(m.Title), strings.ToLower(q.Get("s"))) {
				hits = append(hits, item)
			}
		}
		writeJSON(w, 200, map[string]any{"Response": "True", "Search": hits, "totalResults": fmt.Sprint(len(hits))})
	})
	mux.HandleFunc("GET /announce", func(w http.ResponseWriter, r *http.Request) {
		port := client.LocalPort()
		peers := []byte{127, 0, 0, 1, byte(port >> 8), byte(port)}
		fmt.Fprintf(w, "d8:intervali5e5:peers6:%se", peers)
	})
	for _, protocol := range []string{"newznab", "torznab"} {
		mux.HandleFunc("GET /"+protocol+"/api", f.feed(protocol))
	}
	f.registerMigrationRoutes(mux)
	log.Println("Serving controlled movie sources on", address)
	check(http.ListenAndServe(address, mux))
}

func (f *fixture) feed(protocol string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("apikey") != apiKey {
			http.Error(w, "invalid fixture key", 401)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		if q.Get("t") == "caps" {
			fmt.Fprint(w, `<caps><server title="Proof"/><searching><search available="yes"/><movie-search available="yes"/></searching><categories><category id="2000" name="Movies"/></categories></caps>`)
			return
		}
		if q.Get("t") == "get" {
			for _, m := range movies {
				if q.Get("id") != m.IMDbID {
					continue
				}
				if protocol == "torznab" {
					w.Header().Set("Content-Type", "application/x-bittorrent")
					w.Write(f.torrents[m.IMDbID])
					return
				}
				fmt.Fprintf(w, `<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
<file poster="proof" date="1704067200" subject="&quot;%s&quot; yEnc (1/1)">
<groups><group>alt.binaries.proof</group></groups>
<segments><segment bytes="%d" number="1">%s@fixture</segment></segments>
</file></nzb>`, m.FileName, m.Size, m.IMDbID)
				return
			}
			http.NotFound(w, r)
			return
		}
		mime := "application/x-nzb"
		if protocol == "torznab" {
			mime = "application/x-bittorrent"
		}
		fmt.Fprintf(w, `<rss version="2.0" xmlns:%s="http://%s.com/schemas/2015/feed"><channel><title>Proof %s</title>`, protocol, protocol, protocol)
		for _, m := range movies {
			term := strings.ToLower(strings.ReplaceAll(q.Get("q"), ".", " "))
			if !strings.Contains(strings.ToLower(strings.ReplaceAll(m.Folder, ".", " ")), term) {
				continue
			}
			url := fmt.Sprintf("http://%s/%s/api?t=get&amp;id=%s&amp;apikey=%s", address, protocol, m.IMDbID, apiKey)
			fmt.Fprintf(w, `<item><title>%s</title><guid>%s</guid><link>%s</link>
<enclosure url="%s" length="%d" type="%s"/>
<category>2040</category><size>%d</size>
<%s:attr name="imdb" value="%s"/><%s:attr name="year" value="2024"/><%s:attr name="category" value="2040"/>`, m.Folder, m.IMDbID, url, url, m.Size, mime, m.Size, protocol, m.IMDbID, protocol, protocol)
			if protocol == "torznab" {
				fmt.Fprint(w, `<torznab:attr name="seeders" value="1"/><torznab:attr name="private" value="true"/>`)
			}
			fmt.Fprint(w, "</item>")
		}
		fmt.Fprint(w, "</channel></rss>")
	}
}
