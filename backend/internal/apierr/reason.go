package apierr

import (
	"regexp"
	"strings"
)

// publicFailures are fixed failure sentences Constellarr writes without paths or provider text, keyed without package tags and with numbers as #.
var publicFailures = map[string]bool{
	"the download contains no movie video":                                             true,
	"the download contains no episode video":                                           true,
	"the download contains no music files":                                             true,
	"the download has no requested episodes":                                           true,
	"the download output is not available":                                             true,
	"the download no longer exists":                                                    true,
	"the files do not identify one album":                                              true,
	"a file with an audio extension is not audio":                                      true,
	"no video files to import":                                                         true,
	"no movie video files to import":                                                   true,
	"no movie files were imported":                                                     true,
	"Usenet source is not configured":                                                  true,
	"source is not configured":                                                         true,
	"nzb is empty":                                                                     true,
	"nzb has no files":                                                                 true,
	"authentication failed (check the username and password)":                          true,
	"TLS handshake failed (check the host name and certificate)":                       true,
	"provider quota exceeded":                                                          true,
	"provider did not respond in time":                                                 true,
	"could not reach the provider (check the host, port and network)":                  true,
	"download has # missing segment(s) and no PAR2 recovery data is available":         true,
	"download has # missing segment(s) and PAR2 recovery could not repair the payload": true,
	"PAR2 recovery data cannot repair the damaged payload":                             true,
	"PAR2 recovery data is unreadable":                                                 true,
	"par2 command line tool is not available; install par2cmdline":                     true,
	"archive is incomplete or damaged and could not be extracted":                      true,
	"archive is encrypted; encrypted downloads are not supported":                      true,
	"archive uses an unsupported RAR version":                                          true,
	"ZIP archive could not be opened":                                                  true,
	"ZIP archive is damaged and could not be extracted":                                true,
	"ZIP archive is damaged or uses an unsupported compression method":                 true,
	"the download could not be extracted":                                              true,
	"no playable media found in the download":                                          true,
	"download produced no media files":                                                 true,
	"download output is not available":                                                 true,
	"media exceeds the download size limit":                                            true,
	"download output file could not be written":                                        true,
	"the disk is full":                                                                 true,
}

var digits = regexp.MustCompile(`\b[0-9]+\b`)

// FailureReason exposes a stored failure only when every part is one of Constellarr's fixed public sentences; any other text may name paths or hosts.
func FailureReason(status, stored string) string {
	kept := parts(strings.TrimSpace(stored))
	public := len(kept) > 0
	for _, part := range kept {
		public = public && publicFailures[digits.ReplaceAllString(part, "#")]
	}
	if public {
		return sentence(kept, nil)
	}
	if status == "import-failed" {
		return "The import failed; the history has the details"
	}
	return "The download failed; the history has the details"
}
