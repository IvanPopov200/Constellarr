package subtitles

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// napiProjektFixtures answers file hashes with fixture bodies and NPc0 otherwise, checking every request carries only the protocol fields.
func napiProjektFixtures(t *testing.T, bodies map[string][]byte, calls *[]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		keys := make([]string, 0, len(query))
		for key := range query {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		hash := query.Get("f")
		if r.URL.Path != "/unit_napisy/dl.php" || strings.Join(keys, ",") != "f,kolejka,l,napios,nick,pass,t,v" || query.Get("l") != "PL" ||
			query.Get("nick") != "" || query.Get("pass") != "" || query.Get("t") != napiProjektSubhash(hash) {
			t.Errorf("unexpected NapiProjekt request %s", r.URL)
		}
		*calls = append(*calls, hash)
		if body, ok := bodies[hash]; ok {
			w.Write(body)
			return
		}
		w.Write([]byte("NPc0"))
	}
}

func newTestNapiProjekt(t *testing.T, handler http.Handler) *napiProjekt {
	t.Helper()
	fastLimiters(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	provider, err := newNapiProjekt(Provider{ID: "napi", Name: "NapiProjekt", Type: providerTypeNapiProjekt,
		Settings: map[string]string{"endpoint": server.URL + "/unit_napisy/dl.php"}}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return provider
}

func napiFixture(t *testing.T, name string) []byte {
	t.Helper()
	text := strings.ReplaceAll(fixtureText(t, "napiprojekt/"+name), "\n", "\r\n")
	data, err := charmap.Windows1250.NewEncoder().String(text)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(data)
}

func TestNapiProjektHashReadsOnlyTheFirstTenMiB(t *testing.T) {
	long := bytes.Repeat([]byte("0123456789abcdef"), napiProjektHashBytes/16+100)
	if got := napiProjektHash(bytes.NewReader(long), int64(len(long))); got != md5Hex(long[:napiProjektHashBytes]) {
		t.Fatalf("long hash = %s", got)
	}
	short := []byte("short video")
	if got := napiProjektHash(bytes.NewReader(short), int64(len(short))); got != md5Hex(short) {
		t.Fatalf("short hash = %s", got)
	}
	// A file that shrank since it was stat'ed is never hashed from a partial read.
	if got := napiProjektHash(bytes.NewReader(short), 100); got != "" {
		t.Fatalf("truncated hash = %s", got)
	}
	for hash, want := range map[string]string{strings.Repeat("0", 32): "00000", strings.Repeat("f", 32): "eebcd", "3edf30c99d6ffd8f4d4630ef56e4f898": "a0802", "baf1da0e2b9065ab5edd36ca00ed1826": "06682"} {
		if got := napiProjektSubhash(hash); got != want {
			t.Fatalf("subhash %s = %s, want %s", hash, got, want)
		}
	}
}

func TestNapiProjektListsOnlyReadableExactFileMatches(t *testing.T) {
	srt, frames, declared, html, unknown := md5Hex([]byte("srt")), md5Hex([]byte("frames")), md5Hex([]byte("declared")), md5Hex([]byte("html")), md5Hex([]byte("unknown"))
	var calls []string
	provider := newTestNapiProjekt(t, napiProjektFixtures(t, map[string][]byte{
		srt:      napiFixture(t, "film.srt"),
		frames:   napiFixture(t, "frames.sub"),
		declared: napiFixture(t, "frames_declared.sub"),
		html:     []byte("<!DOCTYPE html><html><body>Ups</body></html>"),
		unknown:  []byte("[10][20]MPL2 is not supported"),
	}, &calls))
	ctx := context.Background()
	search := func(hash string, fps float64, languages ...string) ([]Result, error) {
		hashed := 0
		query := SearchQuery{Type: KindMovie, Languages: languages, VideoName: "Film.2020.1080p", Video: videoRelease{FPS: fps},
			napiHash: func() string { hashed++; return hash }}
		results, err := provider.Search(ctx, query)
		if !slices.ContainsFunc(languages, func(language string) bool { return strings.HasPrefix(language, "pl") }) && hashed != 0 {
			t.Fatalf("a %v search hashed the video", languages)
		}
		return results, err
	}
	if results, err := search(srt, 0, "en", "de"); err != nil || len(results) != 0 || len(calls) != 0 {
		t.Fatalf("non-Polish search = %+v, %v, calls %v", results, err, calls)
	}
	for _, check := range []struct {
		label, hash string
		fps         float64
		fileID      string
	}{
		{"srt", srt, 0, srt},
		{"frames with video rate", frames, 25, frames},
		{"frames with own rate", declared, 25, declared},
		{"frames without rate", frames, 0, ""},
		{"miss", md5Hex([]byte("miss")), 0, ""},
	} {
		results, err := search(check.hash, check.fps, "pl-PL")
		if err != nil || (check.fileID == "") != (len(results) == 0) {
			t.Fatalf("%s search = %+v, %v", check.label, results, err)
		}
		if len(results) == 1 && (results[0].FileID != check.fileID || results[0].MatchedBy != matchHash || results[0].Language != "pl" || results[0].Format != "srt" || results[0].verifiedOnly) {
			t.Fatalf("%s result = %+v", check.label, results[0])
		}
	}
	for _, hash := range []string{html, unknown} {
		if results, err := search(hash, 25, "pl"); err == nil || len(results) != 0 {
			t.Fatalf("unreadable body %s = %+v, %v", hash, results, err)
		}
	}

	provider.videoFPS = 25
	for fileID, want := range map[string]string{
		srt:      "1\n00:00:01,000 --> 00:00:02,500\nZażółć gęślą jaźń.\n\n2\n00:00:03,000 --> 00:00:04,000\nŚwietnie!\n",
		frames:   "1\n00:00:01,000 --> 00:00:02,000\nZażółć\ngęślą jaźń.\n\n2\n00:00:03,000 --> 00:00:04,000\nŚwietnie!\n\n",
		declared: "1\n00:00:01,001 --> 00:00:02,002\nCześć.\n\n",
	} {
		downloaded, err := provider.Download(ctx, fileID)
		if err != nil || string(downloaded.Data) != want {
			t.Fatalf("download %s = %q, %v", fileID, downloaded.Data, err)
		}
	}
	for _, fileID := range []string{"", "../" + srt, strings.ToUpper(srt), srt + "@", srt + "@25.0001", frames + "@25"} {
		if _, err := provider.Download(ctx, fileID); err == nil {
			t.Fatalf("download %q succeeded", fileID)
		} else if !errors.Is(err, ErrInvalid) {
			t.Fatalf("download %q = %v", fileID, err)
		}
	}
	if _, err := provider.Download(ctx, md5Hex([]byte("gone"))); err == nil || !strings.Contains(err.Error(), "no longer has") {
		t.Fatalf("download of a removed subtitle = %v", err)
	}
}

func TestNapiProjektTestNeedsTheServiceMiss(t *testing.T) {
	var calls []string
	if message, err := newTestNapiProjekt(t, napiProjektFixtures(t, nil, &calls)).Test(context.Background()); err != nil || message == "" || len(calls) != 1 || calls[0] != strings.Repeat("0", 32) {
		t.Fatalf("Test = %q, %v, calls %v", message, err, calls)
	}
	for _, body := range []string{"", "<html>Welcome</html>", "1\n00:00:01,000 --> 00:00:02,000\nText\n"} {
		provider := newTestNapiProjekt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		if _, err := provider.Test(context.Background()); err == nil {
			t.Fatalf("Test accepted %q", body)
		}
	}
	redirect := newTestNapiProjekt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/dl.php", http.StatusFound)
	}))
	if _, err := redirect.Test(context.Background()); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("cross-origin redirect = %v", err)
	}
}
