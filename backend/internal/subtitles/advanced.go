package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const advancedTimingPrefix = "Advanced timing · "

func timingDocument(ctx context.Context, root, videoPath, filename string) (*Document, error) {
	var data []byte
	var err error
	if root == "" {
		if data, err = readBoundedFile(ctx, filename); err == nil {
			_, track := subtitleParts(videoPath, filename)
			data, err = DecodeSubtitle(data, track.Language)
		}
	} else {
		var rel string
		rel, err = ResolveRelativePath(root, filename)
		if err == nil {
			data, err = ReadSubtitle(root, rel, videoPath)
		}
	}
	if err != nil {
		return nil, err
	}
	return ParseDocument(data)
}

// Helpers see only timestamps and unique labels. Their output never replaces the source text.
func writeTimingFile(path string, cues []Cue) error {
	var srt Document
	var data []byte
	for i, cue := range cues {
		if cue.End > 6*time.Hour || cue.Start >= cue.End || i > 0 && cue.Start < cues[i-1].Start {
			return fmt.Errorf("%w: timing alignment needs ordered, positive-length cues within six hours", ErrInvalid)
		}
		start, _ := srt.formatTime(cue.Start, false)
		end, _ := srt.formatTime(cue.End, false)
		data = fmt.Appendf(data, "%d\n%s --> %s\nCue %d\n\n", i+1, start, end, i+1)
	}
	return os.WriteFile(path, data, 0600)
}

func runLapse(ctx context.Context, helper string, opts SyncOptions) ([]byte, error) {
	log, err := runCommand(ctx, helper, []string{opts.Reference, opts.Input, "--output", opts.Output, "--no-backup", "--no-sidecar", "--no-cache", "--json"}, opts.timeout())
	if err != nil {
		return nil, err
	}
	var report struct {
		Verdict string
		Written bool
	}
	if json.Unmarshal([]byte(log), &report) != nil || report.Verdict != "solid" || !report.Written {
		return nil, ErrLowQualitySync
	}
	return readBoundedFile(ctx, opts.Output)
}

// A split can change the frame rate after ffsubsync reports its global scale.
// Cue lengths isolate that scale from the offset of each scene.
func timingScale(source, cues []Cue) float64 {
	var original, aligned float64
	for i, cue := range cues {
		original += float64(source[i].End - source[i].Start)
		aligned += float64(cue.End - cue.Start)
	}
	return aligned / original
}

func normalizeTiming(source, cues []Cue, scale, limit float64, precision time.Duration) bool {
	for i := range cues {
		c := &cues[i]
		c.Start, c.End = c.Start.Round(precision), c.End.Round(precision)
		if c.Text != fmt.Sprintf("Cue %d", i+1) || c.Start < 0 {
			return false
		}
		if i+1 < len(cues) {
			next := cues[i+1].Start.Round(precision)
			if c.Start > next {
				return false
			}
			if source[i].End <= source[i+1].Start {
				c.End = min(c.End, next)
			}
		}
		startShift := c.Start - scaleDuration(source[i].Start, scale)
		endShift := c.End - scaleDuration(source[i].End, scale)
		if c.End <= c.Start || limit > 0 && max(startShift.Abs(), endShift.Abs()).Seconds() > limit {
			return false
		}
	}
	return true
}

func runAdvancedSync(parent context.Context, opts SyncOptions) (SyncResult, []byte, error) {
	ctx, cancel := context.WithTimeout(parent, opts.timeout())
	defer cancel()
	doc, err := timingDocument(ctx, opts.RootPath, opts.VideoPath, opts.Input)
	if err != nil {
		return SyncResult{}, nil, err
	}
	ref, err := timingDocument(ctx, opts.RootPath, opts.VideoPath, opts.Reference)
	if err != nil {
		return SyncResult{}, nil, err
	}
	source, reference := doc.Cues(), ref.Cues()
	samples := sampleTiming(source, reference)
	if len(samples.indices) < 8 || len(samples.starts) < 8 {
		return SyncResult{}, nil, fmt.Errorf("%w: choose full subtitle tracks with more spoken dialogue", ErrLowQualitySync)
	}
	helper, err := resolveHelper(opts.HelperPath)
	if err != nil {
		return SyncResult{}, nil, err
	}
	work, err := os.MkdirTemp("", "constellarr-timing-")
	if err != nil {
		return SyncResult{}, nil, errors.New("subtitles: a timing directory could not be created")
	}
	defer os.RemoveAll(work)
	opts.Input, opts.Reference = filepath.Join(work, "input.srt"), filepath.Join(work, "reference.srt")
	if err := writeTimingFile(opts.Input, source); err != nil {
		return SyncResult{}, nil, err
	}
	if err := writeTimingFile(opts.Reference, reference); err != nil {
		return SyncResult{}, nil, err
	}
	limit := opts.MaxOffset
	if opts.QualityMaxOff > 0 && (limit == 0 || opts.QualityMaxOff < limit) {
		limit = opts.QualityMaxOff
	}
	precision := time.Millisecond
	if doc.Format == FormatASS || doc.Format == FormatSSA {
		precision = 10 * time.Millisecond
	}
	baseline := samples.score(source)
	best := baseline
	var chosen []Cue
	var chosenScale float64
	method := ""
	var failure error
	evaluated := false
	consider := func(name string, data []byte) bool {
		candidate, err := ParseDocument(data)
		if err != nil || len(candidate.cues) != len(source) {
			return false
		}
		cues := candidate.Cues()
		scale := timingScale(source, cues)
		if opts.NoFixFramerate && scale != 1 || opts.MaxFramerateDev > 0 && absFloat(scale-1) > opts.MaxFramerateDev {
			return false
		}
		if !normalizeTiming(source, cues, scale, limit, precision) {
			return false
		}
		evaluated = true
		score := samples.score(cues)
		if score.reliable() && score.loss < best.loss {
			method, chosen, chosenScale, best = name, cues, scale, score
		}
		return true
	}
	start := func(name string, percent int) {
		if opts.progress != nil {
			opts.progress(percent, "Checking "+name)
		}
		opts.Output = filepath.Join(work, fmt.Sprintf("candidate-%d.srt", percent))
	}
	try := func(name string, percent int, extra ...string) bool {
		if ctx.Err() != nil {
			return false
		}
		start(name, percent)
		_, data, err := runFFSubsync(ctx, helper, opts, extra...)
		if err != nil {
			if failure == nil {
				failure = err
			}
			return false
		}
		return consider(name, data)
	}

	opts.GoldenSection = false
	try("ffsubsync", 10)
	if !opts.NoFixFramerate {
		try("frame rate search", 25, "--gss")
	}
	// LAPSE has its own confidence scale and cannot honor a requested ffsubsync score floor.
	if path, err := exec.LookPath("lapse"); err == nil && opts.MinScore == 0 && ctx.Err() == nil {
		start("LAPSE", 45)
		if data, err := runLapse(ctx, path, opts); err == nil {
			consider("LAPSE", data)
		}
	}
	// The split search stores one int64 per cue and 10 ms offset. Bound that table to 128 MiB.
	opts.MaxOffset = min(limit, float64((128<<20)/8/len(source)-1)/200)
	if !try("split alignment", 60, "--split-penalty", "5") && opts.MaxOffset > 3 {
		opts.MaxOffset = 3
		try("narrow split alignment", 80, "--split-penalty", "5")
	}
	if parent.Err() != nil {
		return SyncResult{}, nil, parent.Err()
	}
	if ctx.Err() != nil {
		return SyncResult{}, nil, fmt.Errorf("%w: advanced timing exceeded %s", ErrTimeout, opts.timeout())
	}
	if !evaluated {
		if failure != nil {
			return SyncResult{}, nil, failure
		}
		return SyncResult{}, nil, fmt.Errorf("%w: no method preserved every cue within the timing limits", ErrLowQualitySync)
	}
	if chosen != nil {
		refined := samples.refine(chosen, best.errors)
		if normalizeTiming(source, refined, chosenScale, limit, precision) {
			score := samples.score(refined)
			if score.loss < best.loss && score.hits >= best.hits {
				method, chosen, best = method+" with local adjustments", refined, score
			}
		}
	}
	if baseline.loss-best.loss < 80*time.Millisecond {
		if !baseline.reliable() {
			return SyncResult{}, nil, fmt.Errorf("%w: check that the reference matches this release", ErrLowQualitySync)
		}
		return SyncResult{Mode: opts.Mode, Detail: advancedTimingPrefix + "No change recommended. The timing gain was too small."}, doc.data, nil
	}
	out, err := doc.rewrite(func(i int, _, _ time.Duration) (time.Duration, time.Duration) {
		return chosen[i].Start, chosen[i].End
	})
	if err != nil {
		return SyncResult{}, nil, err
	}
	return SyncResult{Mode: opts.Mode, Scale: chosenScale, Changed: true, Detail: advancedTimingPrefix + method}, out, nil
}
