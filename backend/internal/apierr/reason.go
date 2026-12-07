package apierr

import "strings"

// publicFailures are fixed failure sentences Constellarr writes without paths or provider text, keyed without package tags.
var publicFailures = map[string]bool{
	"the download contains no movie video":        true,
	"the download contains no episode video":      true,
	"the download contains no music files":        true,
	"the download has no requested episodes":      true,
	"the download output is not available":        true,
	"the files do not identify one album":         true,
	"a file with an audio extension is not audio": true,
	"no video files to import":                    true,
	"no movie video files to import":              true,
	"no movie files were imported":                true,
}

// FailureReason exposes a stored failure only when it is one of Constellarr's fixed public sentences; any other text may name paths or hosts.
func FailureReason(status, stored string) string {
	if kept := parts(strings.TrimSpace(stored)); len(kept) == 1 && publicFailures[kept[0]] {
		return sentence(kept, nil)
	}
	if status == "import-failed" {
		return "The import failed; the history has the details"
	}
	return "The download failed; the history has the details"
}
