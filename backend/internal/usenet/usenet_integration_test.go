package usenet

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mnightingale/rapidyenc"
	"golang.org/x/time/rate"
)

func TestTestConnectsAndAuthenticates(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{"body@test": yencPart(t, "x.bin", pattern(64), 1, 1, 0, 64)})

	server := testServer(primary, 2)
	if err := Test(context.Background(), server); err != nil {
		t.Fatalf("valid credentials: %v", err)
	}
	if primary.fetchCount("body@test") != 0 {
		t.Fatal("Test fetched an article body")
	}

	bad := server
	bad.Password = "wrong-password"
	err := Test(context.Background(), bad)
	if err == nil {
		t.Fatal("wrong password was accepted")
	}
	if strings.Contains(err.Error(), "wrong-password") {
		t.Fatalf("error leaks the password: %v", err)
	}
	if !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("error does not name the failing host: %v", err)
	}

	// TLS switched off for a TLS port: both sides wait for the other, so the test's own deadline must end it.
	plain := server
	plain.TLS = false
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- Test(ctx, plain) }()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "check the TLS setting") {
			t.Fatalf("plain text to a TLS port = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("plain text to a TLS port was still waiting 4 s after the test's deadline")
	}

	unreachable := Server{Host: "127.0.0.1", Port: 1, TLS: true, Username: "user", Password: "secret", Connections: 1, Enabled: true}
	err = Test(context.Background(), unreachable)
	if err == nil {
		t.Fatal("unreachable host was reported as healthy")
	}
	if !strings.Contains(err.Error(), "could not reach") {
		t.Fatalf("unreachable host error lacks the fixed message: %v", err)
	}
}

func TestDownloadAssemblesMultipleFiles(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	movie := pattern(300)
	info := pattern(40)
	articles := map[string][]byte{
		"m1@test": yencPart(t, "movie.mkv", movie[:150], 1, 2, 0, 300),
		"m2@test": yencPart(t, "movie.mkv", movie[150:], 2, 2, 150, 300),
		"n1@test": yencPart(t, "movie.nfo", info, 1, 1, 0, 40),
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)

	nzb := buildNZB(
		nzbSpec{subject: `[1/2] "movie.mkv" yEnc (1/2)`, ids: []string{"m1@test", "m2@test"}},
		nzbSpec{subject: `[1/1] "movie.nfo" yEnc (1/1)`, ids: []string{"n1@test"}},
		nzbSpec{subject: `[1/1] "unavailable.par2" yEnc (1/1)`, ids: []string{"gone@test"}},
	)
	// An interrupted run can leave volumes that PAR2 renamed; only its PAR2 files stay for the next one.
	dir := t.TempDir()
	for _, name := range []string{"renamed.part01.rar", "earlier.par2"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("left behind"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var progress []Progress
	result, err := Download(context.Background(), nzb, dir, testConfig(server, 3), func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if result.MissingSegments != 1 || len(result.Files) != 2 {
		t.Fatalf("got result %+v, want the two available files and one missing segment", result)
	}
	if _, err := os.Stat(filepath.Join(dir, "renamed.part01.rar")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the earlier run's renamed volume is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "earlier.par2")); err != nil {
		t.Fatalf("the earlier run's PAR2 file was removed: %v", err)
	}
	if filepath.Base(result.Files[0]) != "movie.mkv" || filepath.Base(result.Files[1]) != "movie.nfo" {
		t.Fatalf("unexpected file order: %v", result.Files)
	}
	first, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read movie: %v", err)
	}
	if !bytes.Equal(first, movie) {
		t.Fatal("movie.mkv differs from the posted file")
	}
	second, err := os.ReadFile(result.Files[1])
	if err != nil {
		t.Fatalf("read nfo: %v", err)
	}
	if !bytes.Equal(second, info) {
		t.Fatal("movie.nfo differs from the posted file")
	}
	last := progress[len(progress)-1]
	want := Progress{DownloadedBytes: 340, TotalBytes: 4000, CompletedSegments: 3, TotalSegments: 4, MissingSegments: 1}
	if last != want {
		t.Fatalf("final progress %+v, want %+v", last, want)
	}
}

func TestDownloadAssemblesPartsArrivingOutOfOrder(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(1000)
	bounds := []int{0, 300, 700, 1000}
	ids := []string{"part1@test", "part2@test", "part3@test"}
	articles := map[string][]byte{}
	for i, id := range ids {
		articles[id] = yencPart(t, "movie.mkv", content[bounds[i]:bounds[i+1]], i+1, 3, int64(bounds[i]), int64(len(content)))
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	server.last = ids[0]

	dir := t.TempDir()
	var progress []Progress
	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/3] "movie.mkv" yEnc (1/3)`, ids: ids}), dir, testConfig(server, 3), func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want one complete file", result)
	}
	if base := filepath.Base(result.Files[0]); base != "movie.mkv" {
		t.Fatalf("assembled %q, want movie.mkv", base)
	}
	if filepath.Dir(result.Files[0]) != dir {
		t.Fatalf("assembled outside the download dir: %s", result.Files[0])
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("assembled bytes differ from the posted file")
	}
	if served := server.servedOrder(3); len(served) != 3 || served[2] != ids[0] {
		t.Fatalf("part 1 was not served last: served %v", served)
	}

	last := progress[len(progress)-1]
	want := Progress{DownloadedBytes: 1000, TotalBytes: 3000, CompletedSegments: 3, TotalSegments: 3, MissingSegments: 0}
	if last != want {
		t.Fatalf("final progress %+v, want %+v", last, want)
	}
}

func TestDownloadAssemblesObfuscatedPartNamesFromSubject(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(900)
	bounds := []int{0, 300, 600, 900}
	ids := []string{"ob1@test", "ob2@test", "ob3@test"}
	articles := map[string][]byte{}
	for i, id := range ids {
		name := fmt.Sprintf("%032x", uint64(i+1)*0x9e3779b97f4a7c15)
		articles[id] = yencPart(t, name, content[bounds[i]:bounds[i+1]], i+1, 3, int64(bounds[i]), int64(len(content)))
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)

	dir := t.TempDir()
	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/3] "movie.mkv" yEnc (1/3)`, ids: ids}), dir, testConfig(server, 3), nil)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want one complete file", result)
	}
	if got := filepath.Base(result.Files[0]); got != "movie.mkv" {
		t.Fatalf("assembled %q, want the NZB subject name movie.mkv", got)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, content) || crc32.ChecksumIEEE(got) != crc32.ChecksumIEEE(content) {
		t.Fatal("assembled file differs from the posted content or CRC")
	}
	for i, id := range ids {
		if count := server.fetchCount(id); count != 1 {
			t.Fatalf("part %d fetched %d times, want 1", i+1, count)
		}
	}
}

func TestDownloadUnstuffsDotStuffedBody(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	payload := dotLeadingPayload(384)
	article := plainYencPart(payload, "plain.bin")
	if !bytes.Contains(article, []byte("\r\n=ypart begin=1 end=384\r\n.")) {
		t.Fatal("test article does not start a body line with '.'")
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{"dots@test": article})

	dir := t.TempDir()
	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/1] "plain.bin" yEnc`, ids: []string{"dots@test"}}), dir, testConfig(server, 1), nil)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want one complete file", result)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("dot-stuffed body did not round-trip")
	}
}

func TestDownloadRetriesAndReportsCRCFailure(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(600)
	bounds := []int{0, 200, 400, 600}
	ids := []string{"crc1@test", "crc2@test", "crc3@test"}
	articles := map[string][]byte{}
	for i, id := range ids {
		part := yencPart(t, "broken.mkv", content[bounds[i]:bounds[i+1]], i+1, 3, int64(bounds[i]), int64(len(content)))
		if i == 1 {
			part = breakCRC(t, part)
		}
		articles[id] = part
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)

	dir := t.TempDir()
	var progress []Progress
	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/3] "broken.mkv" yEnc (1/3)`, ids: ids}), dir, testConfig(server, 2), func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatalf("a corrupt part should not fail the job: %v", err)
	}
	if result.MissingSegments != 1 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want one file with one missing segment", result)
	}
	if count := server.fetchCount(ids[1]); count != maxAttempts {
		t.Fatalf("corrupt part fetched %d times, want %d", count, maxAttempts)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got[:200], content[:200]) || !bytes.Equal(got[400:], content[400:]) {
		t.Fatal("valid parts were not assembled")
	}
	if !bytes.Equal(got[200:400], make([]byte, 200)) {
		t.Fatal("missing part is not a sparse zero gap")
	}
	last := progress[len(progress)-1]
	if last.MissingSegments != 1 || last.CompletedSegments != 2 {
		t.Fatalf("final progress %+v, want 2 completed and 1 missing", last)
	}
}

func TestDownloadRejectsWrongArticlePartAndRetriesFallback(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	content := pattern(128)
	const id = "wrong-part@test"
	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{
		id: yencPart(t, "unrelated.bin", content[64:], 2, 2, 64, 128),
	})
	fallback := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{
		id: yencPart(t, "video.mkv", content, 1, 1, 0, 128),
	})
	dir := t.TempDir()
	parts := filepath.Join(dir, cacheDirName)
	if err := os.MkdirAll(parts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeSegment(parts, segment{MessageID: id, FileName: "unrelated.bin", FileSize: 128, Part: 2, Total: 2, PartBegin: 64, PartSize: 64, Data: content[64:]}); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(primary, 1)
	cfg.Servers = append(cfg.Servers, backupServer(fallback))
	nzb := buildNZB(nzbSpec{subject: `"video.mkv" yEnc (1/1)`, ids: []string{id}})
	result, err := Download(context.Background(), nzb, dir, cfg, nil)
	if err != nil || len(result.Files) != 1 || result.MissingSegments != 0 {
		t.Fatalf("download = %+v, %v", result, err)
	}
	data, err := os.ReadFile(result.Files[0])
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("assembled wrong article: %v", err)
	}
	if primary.fetchCount(id) == 0 || fallback.fetchCount(id) != 1 {
		t.Fatal("invalid cached or primary article prevented fallback")
	}
	cfg.Servers = cfg.Servers[:1]
	if _, err := Download(context.Background(), nzb, t.TempDir(), cfg, nil); err == nil {
		t.Fatal("wrong multipart article was accepted without a valid fallback")
	}
}

func TestDownloadUsesFallbackHostForMissingArticle(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(600)
	bounds := []int{0, 200, 400, 600}
	ids := []string{"fb1@test", "fb2@test", "fb3@test"}
	primaryArticles := map[string][]byte{}
	fallbackArticles := map[string][]byte{}
	for i, id := range ids {
		part := yencPart(t, "fallback.mkv", content[bounds[i]:bounds[i+1]], i+1, 3, int64(bounds[i]), int64(len(content)))
		fallbackArticles[id] = part
		if i != 1 {
			primaryArticles[id] = part
		}
	}
	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", primaryArticles)
	fallback := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", fallbackArticles)

	nzb := buildNZB(nzbSpec{subject: `[1/3] "fallback.mkv" yEnc (1/3)`, ids: ids})
	dir := t.TempDir()
	cfg := testConfig(primary, 3)
	cfg.Servers = append(cfg.Servers, backupServer(fallback))
	result, err := Download(context.Background(), nzb, dir, cfg, nil)
	if err != nil {
		t.Fatalf("download with fallback: %v", err)
	}
	if result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want the fallback to complete the file", result)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("fallback assembly differs from the posted file")
	}
	if fallback.fetchCount(ids[1]) != 1 {
		t.Fatal("the fallback host did not serve the missing article")
	}

	cfg.Servers = cfg.Servers[:1]
	dirNoFallback := t.TempDir()
	result, err = Download(context.Background(), nzb, dirNoFallback, cfg, nil)
	if err != nil {
		t.Fatalf("download without fallback should report damage, not fail: %v", err)
	}
	if result.MissingSegments != 1 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want one file with one missing segment", result)
	}
	got, err = os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got[:200], content[:200]) || !bytes.Equal(got[400:], content[400:]) {
		t.Fatal("partial file lost its valid parts")
	}
}

func TestDownloadTriesEveryHostInOrderOnBODYMiss(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(400)
	served := "ordered@test"
	gone := "gone@test"
	article := yencPart(t, "ordered.mkv", content, 1, 2, 0, 800)

	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	first := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	final := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{served: article})
	for _, host := range []*fakeNNTP{primary, first} {
		host.statAvailable = map[string]bool{served: true, gone: true}
	}

	cfg := testConfig(primary, 2)
	cfg.Servers = append(cfg.Servers, backupServer(first), backupServer(final))
	nzb := buildNZB(nzbSpec{subject: `[1/2] "ordered.mkv" yEnc (1/2)`, ids: []string{served, gone}})
	var progress []Progress
	result, err := Download(context.Background(), nzb, t.TempDir(), cfg, func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if result.MissingSegments != 1 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want one file with only the second segment missing", result)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got[:400], content) {
		t.Fatal("the final host's article was not assembled")
	}
	for name, host := range map[string]*fakeNNTP{"primary": primary, "first fallback": first, "final fallback": final} {
		if host.fetchCount(served) != 1 || host.fetchCount(gone) != 1 {
			t.Fatalf("%s was not asked with BODY for both segments (served=%d gone=%d)", name, host.fetchCount(served), host.fetchCount(gone))
		}
	}
	last := progress[len(progress)-1]
	if last.TotalSegments != 2 || last.CompletedSegments != 1 || last.MissingSegments != 1 {
		t.Fatalf("final progress %+v, want 1 of 2 complete", last)
	}
}

// Primaries share the work with their own accounts; a block account only serves what every primary lacks.
func TestDownloadSharesPrimariesAndKeepsBackupForMissingArticles(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(800)
	ids := []string{"s1@test", "s2@test", "s3@test", "s4@test", "s5@test", "s6@test", "s7@test", "s8@test"}
	all := map[string][]byte{}
	for i, id := range ids {
		all[id] = yencPart(t, "shared.mkv", content[i*100:(i+1)*100], i+1, len(ids), int64(i*100), int64(len(content)))
	}
	firstOf := func(n int) map[string][]byte {
		articles := map[string][]byte{}
		for _, id := range ids[:n] {
			articles[id] = all[id]
		}
		return articles
	}
	// Only the secure primary has s7 and only the backup has s8.
	plain := newFakeNNTP(t, nil, "127.0.0.1:0", "plain-user", "plain-pass", firstOf(len(ids)-2))
	secure := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "tls-user", "tls-pass", firstOf(len(ids)-1))
	block := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "block-user", "block-pass", all)
	plain.delay, secure.delay = 20*time.Millisecond, 20*time.Millisecond
	plainServer := testServer(plain, 1)
	plainServer.TLS = false
	disabled := testServer(block, 1)
	disabled.Enabled, disabled.Port = false, 1
	cfg := Config{Servers: []Server{disabled, backupServer(block), plainServer, testServer(secure, 1)}}

	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/8] "shared.mkv" yEnc (1/8)`, ids: ids}), t.TempDir(), cfg, nil)
	if err != nil || result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("download = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(result.Files[0]); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("assembled file differs: %v", err)
	}
	served := func(host *fakeNNTP) (total int) {
		for _, id := range ids[:len(ids)-2] {
			total += host.fetchCount(id)
		}
		return total
	}
	if served(plain) == 0 || served(secure) == 0 || served(plain)+served(secure) != len(ids)-2 {
		t.Fatalf("primaries served %d and %d of %d articles, want both to share the work", served(plain), served(secure), len(ids)-2)
	}
	if secure.fetchCount(ids[len(ids)-2]) != 1 || block.fetchCount(ids[len(ids)-2]) != 0 {
		t.Fatal("an article missing on one primary was not taken from the other primary before the backup")
	}
	if served(block) != 0 || block.fetchCount(ids[len(ids)-1]) != 1 {
		t.Fatalf("backup fetched %d available and %d missing articles, want only the missing one", served(block), block.fetchCount(ids[len(ids)-1]))
	}

	onlyBackups := Config{Servers: []Server{backupServer(block)}}
	if _, err := Download(context.Background(), buildNZB(nzbSpec{subject: `"x" yEnc`, ids: ids[:1]}), t.TempDir(), onlyBackups, nil); err == nil || !strings.Contains(err.Error(), "backup") {
		t.Fatalf("backup-only configuration error = %v, want an explanation", err)
	}
}

func TestDownloadResumesAfterCancellation(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(600)
	ids := []string{"r1@test", "r2@test", "r3@test", "r4@test", "r5@test", "r6@test"}
	articles := map[string][]byte{}
	for i, id := range ids {
		articles[id] = yencPart(t, "slow.bin", content[i*100:(i+1)*100], i+1, 6, int64(i*100), int64(len(content)))
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	server.delay = 200 * time.Millisecond

	nzb := buildNZB(nzbSpec{subject: `[1/6] "slow.bin" yEnc (1/6)`, ids: ids})
	dir := t.TempDir()
	cfg := testConfig(server, 2)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := Download(ctx, nzb, dir, cfg, func(p Progress) {
		if p.CompletedSegments >= 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled download returned %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "slow.bin")); !os.IsNotExist(err) {
		t.Fatal("a cancelled download assembled an output file")
	}

	cached := cachedSegments(t, dir)
	if len(cached) < 2 || len(cached) >= len(ids) {
		t.Fatalf("cancelled job cached %d of %d segments", len(cached), len(ids))
	}
	before := map[string]int{}
	for id := range cached {
		before[id] = server.fetchCount(id)
	}

	server.delay = 0
	var progress []Progress
	result, err := Download(context.Background(), nzb, dir, cfg, func(p Progress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatalf("resumed download: %v", err)
	}
	if result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want a complete resumed file", result)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("resumed assembly differs from the posted file")
	}
	for id := range cached {
		if server.fetchCount(id) != before[id] {
			t.Fatalf("cached segment %s was fetched again on resume", id)
		}
	}
	// The first report already counts the cached parts, so a restarted job never drops back to 0%.
	if progress[0].CompletedSegments != len(cached) || progress[0].DownloadedBytes != int64(len(cached)*100) {
		t.Fatalf("first resumed progress %+v, want the %d cached segments", progress[0], len(cached))
	}
	last := progress[len(progress)-1]
	if last.CompletedSegments != len(ids) {
		t.Fatalf("resumed progress %+v, want all segments complete", last)
	}
	if last.DownloadedBytes < int64(len(cached)*100) {
		t.Fatalf("resumed bytes %d do not include the cached parts", last.DownloadedBytes)
	}
}

func TestDownloadRefetchesCorruptCache(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	content := pattern(200)
	ids := []string{"k1@test", "k2@test"}
	articles := map[string][]byte{}
	for i, id := range ids {
		articles[id] = yencPart(t, "cached.bin", content[i*100:(i+1)*100], i+1, 2, int64(i*100), int64(len(content)))
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)

	nzb := buildNZB(nzbSpec{subject: `[1/2] "cached.bin" yEnc (1/2)`, ids: ids})
	dir := t.TempDir()
	cfg := testConfig(server, 2)
	if _, err := Download(context.Background(), nzb, dir, cfg, nil); err != nil {
		t.Fatalf("first download: %v", err)
	}
	before := server.fetchCount(ids[1])

	path := cachePath(filepath.Join(dir, cacheDirName), ids[0])
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cache: %v", err)
	}
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("corrupt cache: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "cached.bin")); err != nil {
		t.Fatalf("remove output: %v", err)
	}

	result, err := Download(context.Background(), nzb, dir, cfg, nil)
	if err != nil {
		t.Fatalf("second download: %v", err)
	}
	if result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("got result %+v, want a complete file", result)
	}
	if got := server.fetchCount(ids[0]); got != 2 {
		t.Fatalf("corrupt cached part fetched %d times, want 2", got)
	}
	if got := server.fetchCount(ids[1]); got != before {
		t.Fatal("intact cached part was fetched again")
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("re-assembled bytes differ from the posted file")
	}
}

func TestDownloadRejectsUnsafeMetadata(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	dir := t.TempDir()
	cfg := testConfig(server, 1)

	crlf := []byte(`<?xml version="1.0"?><nzb><file subject="x"><segments><segment number="1">ok@test&#13;&#10;injected@test</segment></segments></file></nzb>`)
	if _, err := Download(context.Background(), crlf, dir, cfg, nil); err == nil {
		t.Fatal("message id with CRLF was accepted")
	}

	duplicate := buildNZB(
		nzbSpec{subject: `[1/1] "same.bin" yEnc`, ids: []string{"one@test"}},
		nzbSpec{subject: `[1/1] "same.bin" yEnc`, ids: []string{"two@test"}},
	)
	if _, err := Download(context.Background(), duplicate, dir, cfg, nil); err == nil {
		t.Fatal("duplicate output names were accepted")
	}

	// The NZB subject owns the output name, so the hostile yEnc name is only a fallback.
	payload := pattern(100)
	article := yencPart(t, "../../evil.bin", payload, 1, 1, 0, 100)
	traversal := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{"evil@test": article})
	dir = t.TempDir()
	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/1] "safe.bin" yEnc`, ids: []string{"evil@test"}}), dir, testConfig(traversal, 1), nil)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if len(result.Files) != 1 || filepath.Base(result.Files[0]) != "safe.bin" || filepath.Dir(result.Files[0]) != dir {
		t.Fatalf("subject name should be authoritative for assembly: %+v", result.Files)
	}
	got, err := os.ReadFile(result.Files[0])
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("subject-named output does not match the posted payload")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.bin")); err == nil {
		t.Fatal("output escaped the download directory")
	}
}

func TestDownloadReportsAuthenticationFailure(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	article := yencPart(t, "auth.bin", pattern(100), 1, 1, 0, 100)
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{"auth@test": article})

	cfg := testConfig(server, 1)
	cfg.Servers[0].Password = "wrong-password"
	dir := t.TempDir()
	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/1] "auth.bin" yEnc`, ids: []string{"auth@test"}}), dir, cfg, nil)
	if err == nil {
		t.Fatal("authentication failure was reported as success")
	}
	if strings.Contains(err.Error(), "wrong-password") {
		t.Fatalf("error leaks the password: %v", err)
	}
	if !strings.Contains(err.Error(), server.host()) || !strings.Contains(strings.ToLower(err.Error()), "auth") {
		t.Fatalf("error is not actionable: %v", err)
	}
	if len(result.Files) != 0 {
		t.Fatalf("failed job returned files: %+v", result.Files)
	}
	if entries, readErr := os.ReadDir(filepath.Join(dir, cacheDirName)); readErr == nil && len(entries) > 0 {
		t.Fatalf("failed job cached data: %d entries", len(entries))
	}
}

func TestProviderErrorsHideHostileServerText(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	article := yencPart(t, "leak.bin", pattern(100), 1, 1, 0, 100)
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "usenetuser", "s3cr3t-pw", map[string][]byte{"leak@test": article})
	server.authMessage = `login failed for user usenetuser with password s3cr3t-pw`

	cfg := testConfig(server, 1)
	cfg.Servers[0].Username = "usenetuser"
	cfg.Servers[0].Password = "s3cr3t-pw-wrong"
	hostile := []string{"s3cr3t-pw", "usenetuser", "login failed"}

	if err := Test(context.Background(), cfg.Servers[0]); err == nil {
		t.Fatal("Test accepted the hostile rejection")
	} else if leaked(err, hostile) {
		t.Fatalf("Test error leaks server or credential text: %v", err)
	} else if !causeMentions(err, "login failed") {
		t.Fatalf("Test error dropped its cause chain: %v", err)
	} else if !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("Test error lacks the fixed message: %v", err)
	}

	_, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/1] "leak.bin" yEnc`, ids: []string{"leak@test"}}), t.TempDir(), cfg, nil)
	if err == nil {
		t.Fatal("Download reported success for the hostile rejection")
	}
	if leaked(err, hostile) {
		t.Fatalf("Download error leaks server or credential text: %v", err)
	}
	if !causeMentions(err, "login failed") {
		t.Fatalf("Download error dropped its cause chain: %v", err)
	}
	if !strings.Contains(err.Error(), "authentication failed (check the username and password)") {
		t.Fatalf("Download error lacks the fixed message: %v", err)
	}
	if !strings.Contains(err.Error(), server.host()) || !strings.Contains(strings.ToLower(err.Error()), "auth") {
		t.Fatalf("Download error is not actionable: %v", err)
	}
	if !errors.Is(sanitizeProviderError("", context.DeadlineExceeded), context.DeadlineExceeded) {
		t.Fatal("sanitized provider errors must keep errors.Is working")
	}
}

func leaked(err error, needles []string) bool {
	text := err.Error()
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

// causeMentions proves errors.Is-style traversal still reaches the upstream cause.
func causeMentions(err error, substr string) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if strings.Contains(e.Error(), substr) {
			return true
		}
	}
	return false
}

func TestDownloadRejectsHostnameMismatch(t *testing.T) {
	tlsCfg, roots := testTLSMaterialFor(t, []string{"example.invalid"}, nil)
	withTestRoots(t, roots)
	article := yencPart(t, "tls.bin", pattern(100), 1, 1, 0, 100)
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{"tls@test": article})

	_, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/1] "tls.bin" yEnc`, ids: []string{"tls@test"}}), t.TempDir(), testConfig(server, 1), nil)
	if err == nil {
		t.Fatal("certificate for the wrong hostname was accepted")
	}
	if !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("unexpected TLS error: %v", err)
	}
}

func TestServerValidateAllowsDisabledWithoutPassword(t *testing.T) {
	s := Server{Host: "news.example", Port: 563, TLS: true, Username: "user", Connections: 4, Enabled: false}
	if err := s.Validate(); err != nil {
		t.Fatalf("disabled server without password rejected: %v", err)
	}
	s.Enabled = true
	if err := s.Validate(); err == nil {
		t.Fatal("enabled server with username and empty password was accepted")
	}
}

func TestDownloadAbortsImmediatelyOnAuthFailureAcrossAllServers(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	backup := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	ids := make([]string, 50)
	for i := range ids {
		ids[i] = fmt.Sprintf("auth-abort-%d@test", i+1)
	}
	cfg := testConfig(primary, 2)
	cfg.Servers[0].Password = "wrong"
	b := backupServer(backup)
	b.Password = "wrong"
	cfg.Servers = append(cfg.Servers, b)

	result, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/50] "movie.mkv" yEnc`, ids: ids}), t.TempDir(), cfg, nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "auth") {
		t.Fatalf("Download error = %v, want auth failure", err)
	}
	if result.MissingSegments != 0 {
		t.Fatalf("auth abort counted %d missing segments, want 0", result.MissingSegments)
	}
	if got := primary.connections(); got > 4 {
		t.Fatalf("primary opened %d connections for 50 segments, want immediate abort", got)
	}
	if got := backup.connections(); got > 4 {
		t.Fatalf("backup opened %d connections for 50 segments, want immediate abort", got)
	}
}

func TestDownloadNeedsAPrimaryAndIgnoresABrokenBackup(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	const count = 10
	content := pattern(count * 100)
	ids := make([]string, count)
	articles := make(map[string][]byte, count)
	for i := range count {
		ids[i] = fmt.Sprintf("breaker-%d@test", i+1)
		articles[ids[i]] = yencPart(t, "breaker.mkv", content[i*100:(i+1)*100], i+1, count, int64(i*100), int64(len(content)))
	}
	nzb := buildNZB(nzbSpec{subject: `[1/10] "breaker.mkv" yEnc`, ids: ids})
	bodies := func(server *fakeNNTP) (total int) {
		for _, id := range ids {
			total += server.fetchCount(id)
		}
		return total
	}

	// A backup only fills gaps, so a primary that refuses every login stops the job without judging the release.
	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	backup := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{})
	cfg := testConfig(primary, 1)
	cfg.Servers[0].Password = "wrong"
	cfg.Servers = append(cfg.Servers, backupServer(backup))
	result, err := Download(context.Background(), nzb, t.TempDir(), cfg, nil)
	if !Unavailable(err) || !strings.Contains(err.Error(), primary.host()+": authentication failed") || result.MissingSegments != 0 {
		t.Fatalf("refusing primary = %+v, %v; want the primary's login failure and no missing segments", result, err)
	}
	if conns := primary.connections(); conns != tripAfter {
		t.Fatalf("refusing primary received %d logins, want %d", conns, tripAfter)
	}
	if got := bodies(backup); got != 0 {
		t.Fatalf("backup served %d requests in place of the refusing primary, want 0", got)
	}

	// A primary out of quota stops the job the same way, and names the quota.
	quota := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	quota.bodyError = "502 " + strings.Repeat("x", 70) + " Download quota exceeded"
	quotaCfg := testConfig(quota, 4)
	quotaCfg.Servers = append(quotaCfg.Servers, backupServer(newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)))
	_, err = Download(context.Background(), nzb, t.TempDir(), quotaCfg, nil)
	if !Unavailable(err) || !strings.Contains(err.Error(), "quota") {
		t.Fatalf("primary out of quota = %v, want a quota failure", err)
	}
	if got := bodies(quota); got > 4 {
		t.Fatalf("server out of quota answered %d requests, want it dropped at once", got)
	}

	// A backup that refuses logins is left out, and what the primary lacks still counts as missing.
	delete(articles, ids[0])
	healthy := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	refusing := backupServer(newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles))
	refusing.Password = "wrong"
	cfg = testConfig(healthy, 2)
	cfg.Servers = append(cfg.Servers, refusing)
	result, err = Download(context.Background(), nzb, t.TempDir(), cfg, nil)
	if err != nil || result.MissingSegments != 1 || len(result.Files) != 1 {
		t.Fatalf("refusing backup = %+v, %v; want the download assembled with 1 missing segment", result, err)
	}
}

func TestDownloadRidesOutTransientServerTrouble(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	const count = 30
	content := pattern(count * 100)
	ids := make([]string, count)
	articles := make(map[string][]byte, count)
	for i := range count {
		ids[i] = fmt.Sprintf("transient-%d@test", i+1)
		articles[ids[i]] = yencPart(t, "transient.mkv", content[i*100:(i+1)*100], i+1, count, int64(i*100), int64(len(content)))
	}
	nzb := buildNZB(nzbSpec{subject: `[1/30] "transient.mkv" yEnc`, ids: ids})

	// A login refused once or twice among working ones is not an outage.
	flaky := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	flaky.refuseLogins = tripAfter - 1
	flaky.authCode, flaky.authMessage = 502, "Access denied to your node"
	result, err := Download(context.Background(), nzb, t.TempDir(), testConfig(flaky, 1), nil)
	if err != nil || result.MissingSegments != 0 || len(result.Files) != 1 {
		t.Fatalf("download after refused logins = %+v, %v; want clean completion", result, err)
	}

	// A segment the server failed to answer for is asked for again before it counts as missing.
	slow := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	slow.failFirst = map[string]int{ids[3]: maxAttempts}
	slow.bodyErrorFor = map[string]string{ids[7]: "503 backend unavailable"}
	result, err = Download(context.Background(), nzb, t.TempDir(), testConfig(slow, 2), nil)
	if err != nil || result.MissingSegments != 1 || len(result.Files) != 1 {
		t.Fatalf("download with unanswered segments = %+v, %v; want only the segment that never arrives missing", result, err)
	}
	if got := slow.fetchCount(ids[3]); got != maxAttempts+1 {
		t.Fatalf("recovered segment was requested %d times, want %d", got, maxAttempts+1)
	}

	// Servers that stop answering are an outage, so nothing is counted missing and the release is not judged.
	down := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	down.failFirst = map[string]int{}
	for _, id := range ids[5:] {
		down.failFirst[id] = 1 << 30
	}
	dir := t.TempDir()
	result, err = Download(context.Background(), nzb, dir, testConfig(down, 1), nil)
	if !Unavailable(err) || strings.Contains(err.Error(), "missing") || result.MissingSegments != 0 {
		t.Fatalf("download during an outage = %+v, %v; want a provider failure with nothing missing", result, err)
	}
	// What arrived before the outage is kept, so the next attempt only fetches the rest.
	down.failFirst = nil
	result, err = Download(context.Background(), nzb, dir, testConfig(down, 1), nil)
	if err != nil || result.MissingSegments != 0 || down.fetchCount(ids[0]) != 1 {
		t.Fatalf("download after the outage = %+v, %v with segment 1 requested %d times; want completion from the cache", result, err, down.fetchCount(ids[0]))
	}
}

func TestDownloadAbortsEarlyWhenHopeless(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	// 1. No-PAR2 dead release (>20 segments) must fast-fail early.
	noParServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	noParIDs := make([]string, 45)
	for i := range noParIDs {
		noParIDs[i] = fmt.Sprintf("hopeless-nopar-%d@test", i+1)
	}
	_, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/45] "nopar.mkv" yEnc`, ids: noParIDs}), t.TempDir(), testConfig(noParServer, 1), nil)
	if err == nil || !strings.Contains(err.Error(), "missing articles") {
		t.Fatalf("hopeless no-PAR2 download error = %v, want missing articles abort", err)
	}
	noParFetched := 0
	for _, id := range noParIDs {
		noParFetched += noParServer.fetchCount(id)
	}
	if noParFetched >= 30 {
		t.Fatalf("hopeless no-PAR2 job fetched %d of %d segments, want early abort around 20", noParFetched, len(noParIDs))
	}

	// 1b. A data-only NZB retrying in a dir that already has a .par2 file must not fast-fail before PAR2 verification.
	preDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(preDir, "existing.par2"), []byte("par2"), 0o600); err != nil {
		t.Fatal(err)
	}
	preContent := pattern(25 * 100)
	preIDs := make([]string, 25)
	preArticles := map[string][]byte{}
	for i := range preIDs {
		preIDs[i] = fmt.Sprintf("pre-par2-%d@test", i+1)
		if i >= 22 {
			preArticles[preIDs[i]] = yencPart(t, "pre.bin", preContent[i*100:(i+1)*100], i+1, len(preIDs), int64(i*100), int64(len(preContent)))
		}
	}
	preServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", preArticles)
	preRes, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/25] "pre.bin" yEnc`, ids: preIDs}), preDir, testConfig(preServer, 1), nil)
	if err != nil || preRes.MissingSegments != 22 || len(preRes.Files) != 1 {
		t.Fatalf("pre-existing .par2 dir download = %+v, %v; want partial assembly without early abort", preRes, err)
	}

	// 1c. 19 transport hard errors followed by 430s must not trigger the missing-article cutoff or hide the provider error.
	hardServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	hardServer.bodyErrorFor = map[string]string{}
	hardIDs := make([]string, 25)
	for i := range hardIDs {
		hardIDs[i] = fmt.Sprintf("hard-err-%d@test", i+1)
		if i < 19 {
			hardServer.bodyErrorFor[hardIDs[i]] = "500 temporary server error"
		}
	}
	_, err = Download(context.Background(), buildNZB(nzbSpec{subject: `[1/25] "hard.bin" yEnc`, ids: hardIDs}), t.TempDir(), testConfig(hardServer, 1), nil)
	if err == nil || strings.Contains(err.Error(), "too many missing articles") || !strings.Contains(err.Error(), hardServer.host()) {
		t.Fatalf("hard transport error download = %v, want provider error rather than missing-article abort", err)
	}

	// 2. Releases with PAR2 files must never abort early before PAR2 verification, even with 20+ leading misses,
	// misnamed +count volumes, >2x yEnc expansion, or blocks supplied by another data file.
	par2Bin, err := exec.LookPath("par2")
	if err != nil {
		t.Skip("par2 not installed")
	}
	repDir := t.TempDir()
	const sliceSize = 16384
	// 0xd6 + 42 == 0x00, so every byte in block 0 is yEnc-escaped.
	repFile := make([]byte, sliceSize*2)
	for i := range sliceSize {
		repFile[i] = 0xd6
	}
	copy(repFile[sliceSize:], pattern(sliceSize))
	if err := os.WriteFile(filepath.Join(repDir, "escaped.bin"), repFile, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(par2Bin, "create", "-q", fmt.Sprintf("-s%d", sliceSize), "-c2", "-n1", "escaped.par2", "escaped.bin")
	cmd.Dir = repDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("par2 create escaped: %v (%s)", err, out)
	}
	repEntries, err := os.ReadDir(repDir)
	if err != nil {
		t.Fatal(err)
	}
	// Split block 0 into 22 missing segments so leading misses exceed fastFailMissingThreshold.
	const missingParts = 22
	repArticles := map[string][]byte{}
	var repNZB bytes.Buffer
	repNZB.WriteString(xml.Header)
	repNZB.WriteString(`<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`)
	repNZB.WriteString(`<file poster="t" date="1" subject="[1/23] &quot;escaped.bin&quot; yEnc"><groups><group>alt.test</group></groups><segments>`)
	for i := range missingParts {
		fmt.Fprintf(&repNZB, `<segment bytes="20000" number="%d">rep-miss-%d@test</segment>`, i+1, i+1)
	}
	present := yencPart(t, "escaped.bin", repFile[sliceSize:], missingParts+1, missingParts+1, sliceSize, int64(len(repFile)))
	repArticles["rep-present@test"] = present
	fmt.Fprintf(&repNZB, `<segment bytes="%d" number="%d">rep-present@test</segment></segments></file>`, len(present), missingParts+1)
	for _, e := range repEntries {
		name := e.Name()
		if name == "escaped.bin" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(repDir, name))
		if err != nil {
			t.Fatal(err)
		}
		// Rename the 2-block volume to +01 to prove misnamed +count volumes still complete and repair.
		subjectName := name
		if isPAR2Volume(name) {
			subjectName = "escaped.vol00+01.par2"
		}
		enc := yencPart(t, subjectName, raw, 1, 1, 0, int64(len(raw)))
		id := "rep-" + subjectName + "@test"
		repArticles[id] = enc
		fmt.Fprintf(&repNZB, `<file poster="t" date="1" subject="[1/1] &quot;%s&quot; yEnc"><groups><group>alt.test</group></groups><segments><segment bytes="%d" number="1">%s</segment></segments></file>`, escaped(subjectName), len(enc), escaped(id))
	}
	repNZB.WriteString(`</nzb>`)
	repOut := t.TempDir()
	repServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", repArticles)
	repRes, err := Download(context.Background(), repNZB.Bytes(), repOut, testConfig(repServer, 1), nil)
	if err != nil || repRes.MissingSegments != missingParts || len(repRes.Files) != 3 {
		t.Fatalf("repairable PAR2 download = %+v, %v; want completion with recovery volume fetched", repRes, err)
	}
	cmd = exec.Command(par2Bin, "repair", "-q", "escaped.par2")
	cmd.Dir = repOut
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("par2 repair escaped.bin: %v (%s)", err, out)
	}
	repaired, err := os.ReadFile(filepath.Join(repOut, "escaped.bin"))
	if err != nil || !bytes.Equal(repaired, repFile) {
		t.Fatalf("repaired escaped.bin differs from original (err=%v)", err)
	}
}

func TestDownloadDefersPAR2RecoveryVolumesUntilNeeded(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	movie := pattern(400)
	index := pattern(64)
	vol := pattern(200)
	dataIDs := []string{"lp-d1@test", "lp-d2@test", "lp-d3@test", "lp-d4@test"}
	idxIDs := []string{"lp-idx@test"}
	volIDs := []string{"lp-v1@test", "lp-v2@test"}

	buildArticles := func(dropDataIndex int) map[string][]byte {
		a := map[string][]byte{
			idxIDs[0]: yencPart(t, "movie.par2", index, 1, 1, 0, int64(len(index))),
			volIDs[0]: yencPart(t, "movie.vol00+02.par2", vol[:100], 1, 2, 0, int64(len(vol))),
			volIDs[1]: yencPart(t, "movie.vol00+02.par2", vol[100:], 2, 2, 100, int64(len(vol))),
		}
		for i, id := range dataIDs {
			if i == dropDataIndex {
				continue
			}
			a[id] = yencPart(t, "movie.mkv", movie[i*100:(i+1)*100], i+1, len(dataIDs), int64(i*100), int64(len(movie)))
		}
		return a
	}
	nzb := buildNZB(
		nzbSpec{subject: `[1/4] "movie.mkv" yEnc`, ids: dataIDs},
		nzbSpec{subject: `[1/1] "movie.par2" yEnc`, ids: idxIDs},
		nzbSpec{subject: `[1/2] "movie.vol00+02.par2" yEnc`, ids: volIDs},
	)

	// Healthy release: skip .vol00+02.par2 completely, preflight main batch only, and set DeferredPAR2.
	healthyServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", buildArticles(-1))
	var healthyProgress []Progress
	var healthyPreflights []int64
	healthyCfg := testConfig(healthyServer, 2)
	healthyCfg.Preflight = func(total int64) error {
		healthyPreflights = append(healthyPreflights, total)
		return nil
	}
	res, err := Download(context.Background(), nzb, t.TempDir(), healthyCfg, func(p Progress) {
		healthyProgress = append(healthyProgress, p)
	})
	if err != nil || res.MissingSegments != 0 || len(res.Files) != 2 || !res.DeferredPAR2 {
		t.Fatalf("healthy download = %+v, %v; want movie.mkv and movie.par2 only with DeferredPAR2", res, err)
	}
	if len(healthyPreflights) != 2 || healthyPreflights[0] != 5000 || healthyPreflights[1] != 5000 {
		t.Fatalf("healthy preflights = %v, want main-only [5000 5000]", healthyPreflights)
	}
	for _, id := range volIDs {
		if healthyServer.fetchCount(id) != 0 {
			t.Fatalf("healthy download fetched deferred recovery segment %s", id)
		}
	}
	lastHealthy := healthyProgress[len(healthyProgress)-1]
	if lastHealthy.CompletedSegments != 5 || lastHealthy.TotalSegments != 5 || lastHealthy.MissingSegments != 0 {
		t.Fatalf("healthy final progress = %+v, want 5/5 with 0 missing", lastHealthy)
	}

	// Damaged release: 1 missing data segment preflights expanded size and triggers phase 2 for .vol00+02.par2.
	damagedServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", buildArticles(2))
	var damagedProgress []Progress
	var damagedPreflights []int64
	damagedCfg := testConfig(damagedServer, 2)
	damagedCfg.Preflight = func(total int64) error {
		damagedPreflights = append(damagedPreflights, total)
		return nil
	}
	res, err = Download(context.Background(), nzb, t.TempDir(), damagedCfg, func(p Progress) {
		damagedProgress = append(damagedProgress, p)
	})
	if err != nil || res.MissingSegments != 1 || len(res.Files) != 3 || res.DeferredPAR2 {
		t.Fatalf("damaged download = %+v, %v; want movie.mkv, movie.par2, and movie.vol00+02.par2 with DeferredPAR2=false", res, err)
	}
	if len(damagedPreflights) != 3 || damagedPreflights[0] != 5000 || damagedPreflights[1] != 7000 || damagedPreflights[2] != 7000 {
		t.Fatalf("damaged preflights = %v, want [5000 7000 7000]", damagedPreflights)
	}
	for _, id := range volIDs {
		if damagedServer.fetchCount(id) != 1 {
			t.Fatalf("damaged download fetched recovery segment %s %d times, want 1", id, damagedServer.fetchCount(id))
		}
	}
	lastDamaged := damagedProgress[len(damagedProgress)-1]
	if lastDamaged.CompletedSegments != 6 || lastDamaged.TotalSegments != 7 || lastDamaged.MissingSegments != 1 {
		t.Fatalf("damaged final progress = %+v, want 6/7 with 1 missing", lastDamaged)
	}
}

func TestDownloadReportsZeroSpeedOnErrorChatter(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	// Run 430 responses past two 1s meter samples so raw-socket metering would report non-zero speed.
	missingServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	missingServer.delay = 140 * time.Millisecond
	ids := make([]string, 19)
	for i := range ids {
		ids[i] = fmt.Sprintf("zero-speed-430-%d@test", i+1)
	}
	cfg := testConfig(missingServer, 1)
	cfg.Limiter = rate.NewLimiter(rate.Inf, 1<<20)
	var speeds []int64
	_, err := Download(context.Background(), buildNZB(nzbSpec{subject: `[1/19] "missing.mkv" yEnc`, ids: ids}), t.TempDir(), cfg, func(p Progress) {
		speeds = append(speeds, p.BytesPerSecond)
	})
	if err == nil {
		t.Fatal("all-missing download succeeded")
	}
	for _, s := range speeds {
		if s != 0 {
			t.Fatalf("all-430 transfer reported non-zero speed %d B/s (all speeds: %v)", s, speeds)
		}
	}
}

func TestDownloadTrips502AuthBackupAndFastFailsMissingPAR2Release(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	primary := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", nil)
	backup := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "real-secret", nil)
	backup.authCode = 502
	backup.authMessage = "bonus.example: Authentication Failed"

	dataIDs := make([]string, 60)
	for i := range dataIDs {
		dataIDs[i] = fmt.Sprintf("prod-miss-%d@test", i+1)
	}
	nzb := buildNZB(
		nzbSpec{subject: `[1/3] "movie.vol-01.par2" yEnc (1/1)`, ids: []string{"prod-vol1@test"}},
		nzbSpec{subject: `[2/3] "movie.part01.rar" yEnc (1/60)`, ids: dataIDs},
		nzbSpec{subject: `[3/3] "movie.vol-02.par2" yEnc (1/2)`, ids: []string{"prod-vol2a@test", "prod-vol2b@test"}},
	)
	badBackup := backupServer(backup)
	badBackup.Password = "wrong-secret"
	cfg := Config{Servers: []Server{testServer(primary, 1), badBackup}}

	_, err := Download(context.Background(), nzb, t.TempDir(), cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "missing articles") {
		t.Fatalf("missing PAR2 release with 502-auth backup error = %v, want missing articles abort", err)
	}
	if conns := backup.connections(); conns > tripAfter {
		t.Fatalf("502-auth backup received %d connections, want it dropped after %d refusals", conns, tripAfter)
	}
	fetched := 0
	for _, id := range dataIDs {
		fetched += primary.fetchCount(id)
	}
	if fetched >= 35 {
		t.Fatalf("primary fetched %d of %d missing data segments, want early probe abort", fetched, len(dataIDs))
	}
	if primary.fetchCount("prod-vol2a@test") != 0 || primary.fetchCount("prod-vol2b@test") != 0 {
		t.Fatal("deferred .vol-02.par2 was fetched for a completely missing release")
	}
}

func TestDownloadAbortsWhenDamageExceedsPAR2Budget(t *testing.T) {
	par2Bin, err := exec.LookPath("par2")
	if err != nil {
		t.Skip("par2 not installed")
	}
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)

	const sliceSize = 16384
	workDir := t.TempDir()
	fileNames := []string{"part01.rar", "part02.rar", "part03.rar", "part04.rar", "part05.rar", "part06.rar"}
	fileData := make([][]byte, len(fileNames))
	for i, name := range fileNames {
		fileData[i] = pattern(sliceSize)
		if err := os.WriteFile(filepath.Join(workDir, name), fileData[i], 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := append([]string{"create", "-q", fmt.Sprintf("-s%d", sliceSize), "-c2", "-n1", "movie.par2"}, fileNames...)
	cmd := exec.Command(par2Bin, args...)
	cmd.Dir = workDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("par2 create: %v (%s)", err, out)
	}

	articles := map[string][]byte{}
	var specs []nzbSpec
	// Keep part01 and part06 present; drop part02..part05 (4 damaged blocks > 2 recovery blocks).
	for i, name := range fileNames {
		id := fmt.Sprintf("budget-data-%d@test", i+1)
		if i == 0 || i == 5 {
			articles[id] = yencPart(t, name, fileData[i], 1, 1, 0, int64(len(fileData[i])))
		}
		specs = append(specs, nzbSpec{subject: fmt.Sprintf(`[1/1] "%s" yEnc (1/1)`, name), ids: []string{id}})
	}
	var volID string
	entries, err := os.ReadDir(workDir)
	if err != nil {
		t.Fatal(err)
	}
	var nzb bytes.Buffer
	nzb.WriteString(xml.Header)
	nzb.WriteString(`<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`)
	for _, spec := range specs {
		fmt.Fprintf(&nzb, `<file poster="t" date="1" subject="%s"><groups><group>alt.test</group></groups><segments>`, escaped(spec.subject))
		for j, id := range spec.ids {
			fmt.Fprintf(&nzb, `<segment bytes="%d" number="%d">%s</segment>`, sliceSize+512, j+1, escaped(id))
		}
		nzb.WriteString(`</segments></file>`)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".par2") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(workDir, name))
		if err != nil {
			t.Fatal(err)
		}
		enc := yencPart(t, name, raw, 1, 1, 0, int64(len(raw)))
		id := "budget-" + name + "@test"
		articles[id] = enc
		if isPAR2Volume(name) {
			volID = id
		}
		fmt.Fprintf(&nzb, `<file poster="t" date="1" subject="[1/1] &quot;%s&quot; yEnc"><groups><group>alt.test</group></groups><segments><segment bytes="%d" number="1">%s</segment></segments></file>`, escaped(name), len(enc), escaped(id))
	}
	nzb.WriteString(`</nzb>`)

	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	_, err = Download(context.Background(), nzb.Bytes(), t.TempDir(), testConfig(server, 1), nil)
	if err == nil || !strings.Contains(err.Error(), "damaged blocks exceed") {
		t.Fatalf("unrepairable PAR2 download error = %v, want PAR2 budget abort", err)
	}
	if volID != "" && server.fetchCount(volID) != 0 {
		t.Fatal("deferred PAR2 recovery volume was fetched even though damage already exceeded budget")
	}
	if server.fetchCount("budget-data-6@test") != 0 {
		t.Fatal("download kept fetching later files after damage exceeded PAR2 budget")
	}

	// Missing optional sidecars outside the PAR2 recovery set must not trigger a budget abort.
	sidecarArticles := map[string][]byte{}
	var sidecarNZB bytes.Buffer
	sidecarNZB.WriteString(xml.Header)
	sidecarNZB.WriteString(`<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`)
	// 3 separate missing sidecars (> 2 recovery blocks), none listed in movie.par2.
	for j := 1; j <= 3; j++ {
		fmt.Fprintf(&sidecarNZB, `<file poster="t" date="1" subject="[1/1] &quot;release-%d.nfo&quot; yEnc"><groups><group>alt.test</group></groups><segments><segment bytes="%d" number="1">sidecar-miss-%d@test</segment></segments></file>`, j, sliceSize+512, j)
	}
	for i, name := range fileNames {
		id := fmt.Sprintf("sidecar-data-%d@test", i+1)
		sidecarArticles[id] = yencPart(t, name, fileData[i], 1, 1, 0, int64(len(fileData[i])))
		fmt.Fprintf(&sidecarNZB, `<file poster="t" date="1" subject="[1/1] &quot;%s&quot; yEnc"><groups><group>alt.test</group></groups><segments><segment bytes="%d" number="1">%s</segment></segments></file>`, escaped(name), sliceSize+512, escaped(id))
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".par2") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(workDir, name))
		if err != nil {
			t.Fatal(err)
		}
		enc := yencPart(t, name, raw, 1, 1, 0, int64(len(raw)))
		id := "sidecar-" + name + "@test"
		sidecarArticles[id] = enc
		fmt.Fprintf(&sidecarNZB, `<file poster="t" date="1" subject="[1/1] &quot;%s&quot; yEnc"><groups><group>alt.test</group></groups><segments><segment bytes="%d" number="1">%s</segment></segments></file>`, escaped(name), len(enc), escaped(id))
	}
	sidecarNZB.WriteString(`</nzb>`)
	sidecarServer := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", sidecarArticles)
	res, err := Download(context.Background(), sidecarNZB.Bytes(), t.TempDir(), testConfig(sidecarServer, 1), nil)
	if err != nil {
		t.Fatalf("missing unprotected sidecar caused abort: %v", err)
	}
	if len(res.Files) < len(fileNames) {
		t.Fatalf("downloaded %d files, want at least %d protected files", len(res.Files), len(fileNames))
	}
}

func testConfig(server *fakeNNTP, connections int) Config {
	return Config{Servers: []Server{testServer(server, connections)}}
}

func testServer(server *fakeNNTP, connections int) Server {
	return Server{Host: server.host(), Port: server.port(), TLS: true, Username: server.user, Password: server.pass, Connections: connections, Enabled: true}
}

func backupServer(server *fakeNNTP) Server {
	backup := testServer(server, 1)
	backup.Backup = true
	return backup
}

func testTLSMaterial(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	return testTLSMaterialFor(t, []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")})
}

func testTLSMaterialFor(t *testing.T, dnsNames []string, ips []net.IP) (*tls.Config, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ca key: %v", err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "usenet test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("ca cert: %v", err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse ca: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("server key: %v", err)
	}
	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "usenet test server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, ca, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("server cert: %v", err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{serverDER}, PrivateKey: serverKey}},
		MinVersion:   tls.VersionTLS12,
	}, roots
}

func withTestRoots(t *testing.T, roots *x509.CertPool) {
	t.Helper()
	previous := tlsRootCAs
	tlsRootCAs = roots
	t.Cleanup(func() { tlsRootCAs = previous })
}

type fakeNNTP struct {
	user  string
	pass  string
	delay time.Duration
	// last holds this article until every other one has been flushed, so it provably arrives last.
	last         string
	authCode     int
	authMessage  string
	bodyError    string
	bodyErrorFor map[string]string
	// refuseLogins is how many logins are refused before the right password is accepted.
	refuseLogins int
	// failFirst answers the first requests for an article with a server error.
	failFirst map[string]int
	mu        sync.Mutex
	articles  map[string][]byte
	// statAvailable makes STAT answer 223 for articles this host does not actually hold.
	statAvailable map[string]bool
	fetches       map[string]int
	served        []string
	connCount     int
	ln            net.Listener
	wg            sync.WaitGroup
}

// newFakeNNTP serves TLS, or plain TCP when tlsCfg is nil.
func newFakeNNTP(t *testing.T, tlsCfg *tls.Config, addr, user, pass string, articles map[string][]byte) *fakeNNTP {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err == nil && tlsCfg != nil {
		ln = tls.NewListener(ln, tlsCfg)
	}
	if err != nil {
		t.Fatalf("listen %s: %v", addr, err)
	}
	server := newFakeNNTPBehavior(user, pass, articles)
	server.ln = ln
	server.wg.Add(1)
	go func() {
		defer server.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			server.wg.Add(1)
			go func() {
				defer server.wg.Done()
				server.serve(conn)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		server.wg.Wait()
	})
	return server
}

func newFakeNNTPBehavior(user, pass string, articles map[string][]byte) *fakeNNTP {
	if articles == nil {
		articles = map[string][]byte{}
	}
	return &fakeNNTP{user: user, pass: pass, authMessage: "authentication rejected", articles: articles, fetches: map[string]int{}}
}

func (s *fakeNNTP) host() string {
	host, _, _ := net.SplitHostPort(s.ln.Addr().String())
	return host
}

func (s *fakeNNTP) port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

func (s *fakeNNTP) fetchCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetches[id]
}

// servedOrder waits a bounded time for n flushed articles, because the client can finish before the last one is recorded.
func (s *fakeNNTP) servedOrder(n int) []string {
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		served := append([]string(nil), s.served...)
		s.mu.Unlock()
		if len(served) >= n || time.Now().After(deadline) {
			return served
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *fakeNNTP) connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connCount
}

func (s *fakeNNTP) serve(conn net.Conn) {
	defer conn.Close()
	s.mu.Lock()
	s.connCount++
	s.mu.Unlock()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	send := func(format string, args ...any) {
		fmt.Fprintf(writer, format, args...)
		_ = writer.Flush()
	}
	send("200 fake NNTP ready\r\n")
	authed := s.user == ""
	userSeen := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(upper, "AUTHINFO USER"):
			userSeen = s.user != "" && strings.TrimSpace(cmd[len("AUTHINFO USER"):]) == s.user
			if userSeen {
				send("381 password required\r\n")
			} else {
				send("481 %s\r\n", s.authMessage)
			}
		case strings.HasPrefix(upper, "AUTHINFO PASS"):
			s.mu.Lock()
			refuse := s.refuseLogins > 0
			if refuse {
				s.refuseLogins--
			}
			s.mu.Unlock()
			if !refuse && userSeen && strings.TrimSpace(cmd[len("AUTHINFO PASS"):]) == s.pass {
				authed = true
				send("281 authentication accepted\r\n")
			} else {
				code := s.authCode
				if code == 0 {
					code = 481
				}
				send("%d %s\r\n", code, s.authMessage)
			}
		case !authed:
			send("480 authentication required\r\n")
		case upper == "DATE":
			send("111 20261003000000\r\n")
		case strings.HasPrefix(upper, "STAT "):
			id := messageIDArg(cmd)
			s.mu.Lock()
			_, stored := s.articles[id]
			lie := s.statAvailable[id]
			s.mu.Unlock()
			if stored || lie {
				send("223 0 <%s>\r\n", id)
			} else {
				send("430 no such article\r\n")
			}
		case strings.HasPrefix(upper, "BODY "):
			id := messageIDArg(cmd)
			s.mu.Lock()
			s.fetches[id]++
			failing := s.fetches[id] <= s.failFirst[id]
			delay, others := s.delay, len(s.articles)-1
			s.mu.Unlock()
			if failing {
				send("503 backend unavailable\r\n")
				continue
			}
			if delay > 0 {
				time.Sleep(delay)
			}
			// Dropping the connection fails the download, so part 1 can never reach the wire before the others.
			if id == s.last && len(s.servedOrder(others)) < others {
				return
			}
			if msg := s.bodyErrorFor[id]; msg != "" {
				send("%s\r\n", msg)
				continue
			}
			if s.bodyError != "" {
				send("%s\r\n", s.bodyError)
				continue
			}
			article, ok := s.article(id)
			if !ok {
				send("430 no such article\r\n")
				continue
			}
			send("222 0 <%s>\r\n", id)
			writeDotStuffed(writer, article)
			send(".\r\n")
			s.mu.Lock()
			s.served = append(s.served, id)
			s.mu.Unlock()
		case upper == "QUIT":
			send("221 bye\r\n")
			return
		default:
			send("500 command not recognized\r\n")
		}
	}
}

func (s *fakeNNTP) article(id string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	article, ok := s.articles[id]
	return article, ok
}

func messageIDArg(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) < 2 {
		return ""
	}
	return strings.Trim(fields[1], "<>")
}

func writeDotStuffed(w io.Writer, article []byte) {
	for len(article) > 0 {
		line := article
		if i := bytes.Index(article, []byte("\r\n")); i >= 0 {
			line, article = article[:i], article[i+2:]
		} else {
			article = nil
		}
		if len(line) > 0 && line[0] == '.' {
			_, _ = w.Write([]byte{'.'})
		}
		_, _ = w.Write(line)
		_, _ = w.Write([]byte("\r\n"))
	}
}

type nzbSpec struct {
	subject string
	ids     []string
}

func buildNZB(specs ...nzbSpec) []byte {
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`)
	for _, spec := range specs {
		subject := spec.subject
		if subject == "" {
			subject = fmt.Sprintf(`[1/%d] "file.bin" yEnc`, len(spec.ids))
		}
		fmt.Fprintf(&b, `<file poster="tests" date="1700000000" subject="%s">`, escaped(subject))
		b.WriteString(`<groups><group>alt.test</group></groups><segments>`)
		for i, id := range spec.ids {
			fmt.Fprintf(&b, `<segment bytes="1000" number="%d">%s</segment>`, i+1, escaped(id))
		}
		b.WriteString(`</segments></file>`)
	}
	b.WriteString(`</nzb>`)
	return []byte(b.String())
}

func escaped(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func yencPart(t *testing.T, name string, payload []byte, part, total int, offset, fileSize int64) []byte {
	t.Helper()
	var body bytes.Buffer
	enc, err := rapidyenc.NewEncoder(&body, rapidyenc.Meta{
		FileName:   name,
		FileSize:   fileSize,
		PartNumber: int64(part),
		TotalParts: int64(total),
		Offset:     offset,
		PartSize:   int64(len(payload)),
	})
	if err != nil {
		t.Fatalf("yEnc encoder: %v", err)
	}
	if _, err := enc.Write(payload); err != nil {
		t.Fatalf("yEnc write: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("yEnc close: %v", err)
	}
	return withHeaders(body.Bytes())
}

// plainYencPart writes yEnc without escaping a leading '.', forcing the transport to dot-stuff.
func plainYencPart(payload []byte, name string) []byte {
	var b bytes.Buffer
	size := len(payload)
	fmt.Fprintf(&b, "=ybegin part=1 total=1 line=128 size=%d name=%s\r\n", size, name)
	fmt.Fprintf(&b, "=ypart begin=1 end=%d\r\n", size)
	for i, c := range payload {
		if i > 0 && i%128 == 0 {
			b.WriteString("\r\n")
		}
		switch c {
		case 0, '\r', '\n', '=':
			b.WriteByte('=')
			b.WriteByte(c + 64)
		default:
			b.WriteByte(c + 42)
		}
	}
	fmt.Fprintf(&b, "\r\n=yend size=%d part=1 pcrc32=%08x\r\n", size, crc32.ChecksumIEEE(payload))
	return withHeaders(b.Bytes())
}

func withHeaders(body []byte) []byte {
	var b bytes.Buffer
	b.WriteString("Path: fake\r\nSubject: test part\r\nMessage-ID: <fake@test>\r\n\r\n")
	b.Write(body)
	return b.Bytes()
}

// breakCRC flips a payload byte without updating the announced pcrc32.
func breakCRC(t *testing.T, article []byte) []byte {
	t.Helper()
	end := bytes.Index(article, []byte("=yend"))
	if end < 0 {
		t.Fatal("article has no =yend")
	}
	lineEnd := bytes.LastIndex(article[:end], []byte("\r\n"))
	if lineEnd < 0 {
		t.Fatal("article has no data line before =yend")
	}
	lineStart := bytes.LastIndex(article[:lineEnd], []byte("\r\n")) + 2
	if lineStart >= lineEnd {
		t.Fatal("article has no data line before =yend")
	}
	out := append([]byte(nil), article...)
	out[lineStart] = 'Z'
	return out
}

func pattern(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i%251 + 1)
	}
	return p
}

// dotLeadingPayload places a byte at every 128-char line start so encoded lines begin with '.'.
func dotLeadingPayload(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		if i%128 == 0 {
			p[i] = 0x04
		} else {
			p[i] = 'a'
		}
	}
	return p
}

// cachedSegments returns the valid cache entries keyed by message id.
func cachedSegments(t *testing.T, dir string) map[string]segment {
	t.Helper()
	partsDir := filepath.Join(dir, cacheDirName)
	entries, err := os.ReadDir(partsDir)
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	cached := map[string]segment{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".part") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(partsDir, entry.Name()))
		if err != nil {
			continue
		}
		s, err := decodeSegment(raw)
		if err != nil {
			continue
		}
		if got := filepath.Base(cachePath(partsDir, s.MessageID)); got != entry.Name() {
			t.Fatalf("cache file %s does not hash its message id", entry.Name())
		}
		cached[s.MessageID] = s
	}
	return cached
}

func TestDownloadReportsStepsAndKeepsJoinedFiles(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	content := pattern(300)
	ids := []string{"j1@test", "j2@test", "j3@test"}
	articles := map[string][]byte{}
	for i, id := range ids {
		articles[id] = yencPart(t, "movie.bin", content[i*100:(i+1)*100], i+1, 3, int64(i*100), int64(len(content)))
	}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", articles)
	nzb := buildNZB(nzbSpec{subject: `[1/1] "movie.bin" yEnc (1/3)`, ids: ids})
	dir := t.TempDir()
	cfg := testConfig(server, 1)
	run := func() []string {
		t.Helper()
		var steps []string
		cfg.OnStep = func(step string, done, total int64) {
			if len(steps) == 0 || steps[len(steps)-1] != step {
				steps = append(steps, step)
			}
			if done > total {
				t.Errorf("step %q is at %d of %d", step, done, total)
			}
		}
		result, err := Download(context.Background(), nzb, dir, cfg, nil)
		if err != nil || len(result.Files) != 1 {
			t.Fatalf("Download = %+v, %v", result, err)
		}
		if got, err := os.ReadFile(result.Files[0]); err != nil || !bytes.Equal(got, content) {
			t.Fatalf("joined file differs: %v", err)
		}
		return steps
	}
	if got := run(); !slices.Equal(got, []string{"", StepJoining}) {
		t.Fatalf("first run steps = %q", got)
	}
	if bootID() == "" {
		t.Skip("joined files are only kept where the boot can be identified")
	}
	if got := run(); len(got) != 0 {
		t.Fatalf("resuming after the join repeated %q", got)
	}
	// A file that changed since, or a step about to change one, joins the parts again.
	if err := os.Truncate(filepath.Join(dir, "movie.bin"), 10); err != nil {
		t.Fatal(err)
	}
	if got := run(); !slices.Equal(got, []string{StepChecking, "", StepJoining}) {
		t.Fatalf("steps after the file changed = %q", got)
	}
	ForgetJoined(dir)
	if got := run(); !slices.Equal(got, []string{StepChecking, "", StepJoining}) {
		t.Fatalf("steps after forgetting = %q", got)
	}
}
