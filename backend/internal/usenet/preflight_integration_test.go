package usenet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A refused preflight must stop before the first article and again before any assembled file is written.
func TestDownloadPreflightStopsBeforeTransferAndAssembly(t *testing.T) {
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	content := pattern(200)
	ids := []string{"p1@test", "p2@test"}
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{
		ids[0]: yencPart(t, "space.bin", content[:100], 1, 2, 0, 200),
		ids[1]: yencPart(t, "space.bin", content[100:], 2, 2, 100, 200),
	})
	nzb := buildNZB(nzbSpec{subject: `[1/2] "space.bin" yEnc (1/2)`, ids: ids})
	dir := t.TempDir()
	full := errors.New("disk full")

	for _, refuse := range []int{1, 2} {
		calls := 0
		cfg := testConfig(server, 1)
		cfg.Preflight = func(total int64) error {
			calls++
			if total <= 0 {
				t.Fatalf("preflight got total %d, want the NZB size", total)
			}
			if calls == refuse {
				return full
			}
			return nil
		}
		if _, err := Download(context.Background(), nzb, dir, cfg, nil); !errors.Is(err, full) {
			t.Fatalf("refusing preflight call %d: Download returned %v", refuse, err)
		}
		fetched := server.fetchCount(ids[0]) + server.fetchCount(ids[1])
		if refuse == 1 && fetched != 0 {
			t.Fatalf("a refused transfer still fetched %d articles", fetched)
		}
		if refuse == 2 && fetched != 2 {
			t.Fatalf("articles fetched before the assembly check = %d, want 2", fetched)
		}
		if _, err := os.Stat(filepath.Join(dir, "space.bin")); !os.IsNotExist(err) {
			t.Fatalf("a refused preflight left an assembled file: %v", err)
		}
	}

	// Space returned: the cached articles assemble without being fetched again.
	result, err := Download(context.Background(), nzb, dir, testConfig(server, 1), nil)
	if err != nil || len(result.Files) != 1 {
		t.Fatalf("download after space returned = %+v, %v", result, err)
	}
	if fetched := server.fetchCount(ids[0]) + server.fetchCount(ids[1]); fetched != 2 {
		t.Fatalf("resumed download fetched %d articles in total, want 2", fetched)
	}
}

// A disk that fills during assembly must surface as ENOSPC so the download waits for space instead of failing.
func TestAssemblyKeepsDiskFullError(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("needs /dev/full to simulate a full disk")
	}
	tlsCfg, roots := testTLSMaterial(t)
	withTestRoots(t, roots)
	content := pattern(100)
	server := newFakeNNTP(t, tlsCfg, "127.0.0.1:0", "user", "secret", map[string][]byte{
		"f1@test": yencPart(t, "full.bin", content, 1, 1, 0, 100),
	})
	nzb := buildNZB(nzbSpec{subject: `[1/1] "full.bin" yEnc (1/1)`, ids: []string{"f1@test"}})
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, cacheDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/full", filepath.Join(dir, cacheDirName, "out-"+hashed("full.bin")+".tmp")); err != nil {
		t.Fatal(err)
	}
	if _, err := Download(context.Background(), nzb, dir, testConfig(server, 1), nil); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Download onto a full disk = %v, want ENOSPC", err)
	}
}
