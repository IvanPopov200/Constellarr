package media

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/applog"
)

var logger = applog.New("media")

const (
	stageVerifying  = "verifying"
	stageRepairing  = "repairing"
	stageExtracting = "extracting"

	maxFileBytes  = 100 << 30
	maxTotalBytes = 100 << 30
)

type File struct {
	Name string
	Size int64
}

// Report hears about each stage as it starts, with no total, and then how far along it is.
type Report func(stage string, done, total int64)

func Process(ctx context.Context, inputDir, outputDir string, missingSegments int, report Report) ([]File, error) {
	if report == nil {
		report = func(string, int64, int64) {}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	in, err := filepath.Abs(inputDir)
	if err != nil {
		return nil, errors.New("download input directory is invalid")
	}
	out, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, errors.New("download output directory is invalid")
	}
	if info, statErr := os.Stat(in); statErr != nil || !info.IsDir() {
		return nil, errors.New("download input directory is not available")
	}
	if within(in, out) {
		return nil, errors.New("download output directory must not be inside the input directory")
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return nil, errors.New("download output directory could not be created")
	}
	inRoot, err := os.OpenRoot(in)
	if err != nil {
		return nil, errors.New("download input directory could not be opened")
	}
	defer inRoot.Close()

	startedAt := time.Now()
	logger.Info("media processing started", "missing_segments", missingSegments)
	report(stageVerifying, 0, 0)
	if err := verifyAndRepair(ctx, in, missingSegments, report); err != nil {
		logger.Warn("media verification or repair failed", "missing_segments", missingSegments, "duration_ms", time.Since(startedAt).Milliseconds(), "error", err)
		return nil, err
	}
	report(stageExtracting, 0, 0)
	files, err := extract(ctx, inRoot, out, report)
	if err != nil {
		logger.Warn("media extraction failed", "duration_ms", time.Since(startedAt).Milliseconds(), "error", err)
		return nil, err
	}
	if !slices.ContainsFunc(files, func(f File) bool { return isMedia(f.Name) }) {
		logger.Warn("no playable media found after extraction", "extracted_files", len(files))
		return nil, errors.New("no playable media found in the download")
	}
	logger.Info("media processing finished", "files", len(files), "duration_ms", time.Since(startedAt).Milliseconds())
	return files, nil
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

var mediaExtensions = map[string]bool{
	".mkv":  true,
	".mp4":  true,
	".avi":  true,
	".mov":  true,
	".m4v":  true,
	".webm": true,
	".mpeg": true,
	".mpg":  true,
	".ts":   true,
	".wmv":  true,
	".flac": true,
	".mp3":  true,
	".m4a":  true,
	".alac": true,
	".aac":  true,
	".ogg":  true,
	".opus": true,
	".wav":  true,
	".aiff": true,
	".ape":  true,
	".wv":   true,
}

func isMedia(name string) bool {
	return mediaExtensions[strings.ToLower(path.Ext(name))]
}

func isPayload(name string) bool {
	if isMedia(name) {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".srt", ".vtt", ".ass", ".ssa", ".sub", ".idx", ".sup", ".lrc", ".cue":
		return true
	}
	return false
}
