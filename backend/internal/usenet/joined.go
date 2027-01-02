package usenet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const joinedName = "joined.json"

// joined lists the files a finished join left in the download folder, so a pause or restart does not check and join every part again.
type joined struct {
	// Boot ties the record to the running system: the files are not flushed to disk, so a crash or power loss voids it.
	Boot         string           `json:"boot"`
	Files        map[string]int64 `json:"files"`
	Missing      int              `json:"missing"`
	DeferredPAR2 bool             `json:"deferredPar2"`
}

func bootID() string {
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id))
}

// KeepJoined records the files now in dir as complete; losing the record only costs joining them again.
func KeepJoined(dir string, result Result) {
	record := joined{Boot: bootID(), Files: map[string]int64{}, Missing: result.MissingSegments, DeferredPAR2: result.DeferredPAR2}
	entries, err := os.ReadDir(dir)
	if record.Boot == "" || err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return
		}
		if info.Mode().IsRegular() {
			record.Files[entry.Name()] = info.Size()
		}
	}
	raw, _ := json.Marshal(record)
	path := filepath.Join(dir, cacheDirName, joinedName)
	if os.WriteFile(path+".tmp", raw, 0o600) != nil || os.Rename(path+".tmp", path) != nil {
		ForgetJoined(dir)
	}
}

// ForgetJoined must run before anything changes the joined files.
func ForgetJoined(dir string) {
	_ = os.Remove(filepath.Join(dir, cacheDirName, joinedName))
}

func loadJoined(dir string) (Result, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, cacheDirName, joinedName))
	var record joined
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Boot != bootID() || len(record.Files) == 0 {
		return Result{}, false
	}
	result := Result{MissingSegments: record.Missing, DeferredPAR2: record.DeferredPAR2}
	for name, size := range record.Files {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != size {
			return Result{}, false
		}
		result.Files = append(result.Files, path)
	}
	return result, true
}
