package subtitles

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func timingFixture(t *testing.T, root, base string) (input, reference, original, aligned string) {
	t.Helper()
	input, reference = base+".bg.vtt", base+".en.srt"
	original, aligned = "WEBVTT\r\n\r\n", "WEBVTT\r\n\r\n"
	var english strings.Builder
	for i := 1; i <= 20; i++ {
		start := time.Duration(i) * 15 * time.Second
		end := start + 2*time.Second
		fmt.Fprintf(&english, "%d\n%s --> %s\nPlease wait on platform %d.\n\n", i, formatSRTTime(start), formatSRTTime(end), i)
		vtt := func(delay time.Duration) string {
			a, b := formatSRTTime(start+delay), formatSRTTime(end+delay)
			return fmt.Sprintf("line-%d\r\n%s --> %s align:start\r\n<i>Изчакайте на перон %d.</i>\r\n\r\n", i,
				strings.ReplaceAll(a, ",", "."), strings.ReplaceAll(b, ",", "."), i)
		}
		delay := 2 * time.Second
		if i > 10 {
			delay = 6 * time.Second
		}
		original += vtt(delay)
		aligned += vtt(0)
	}
	for name, data := range map[string]string{input: original, reference: english.String()} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Results are stored with LF line endings while the source on disk keeps CRLF.
	aligned = strings.ReplaceAll(aligned, "\r\n", "\n")
	return
}

func TestAdvancedTimingReview(t *testing.T) {
	f := newServiceFixture(t, nil)
	ctx := t.Context()
	input, reference, original, aligned := timingFixture(t, f.root, strings.TrimSuffix(f.video.Path, ".mkv"))
	if _, err := f.service.Sync(ctx, KindMovie, f.video.ID, SyncRequest{Mode: "advanced", Path: input, ReferencePath: input}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same-file reference: %v", err)
	}
	cfg, err := f.service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The global result drops a line, frame rate search swaps two, and split leaves 250 ms of drift.
	cfg.Sync.HelperPath, _ = writeFakeHelper(t, `
case " $* " in
  *" --split-penalty 5 "*) sed 's/,000/,250/g' "$1" > "$5" ;;
  *" --gss "*) sed 's/Cue 1$/Cue X/; s/Cue 2$/Cue 1/; s/Cue X$/Cue 2/' "$1" > "$5" ;;
  *) sed '1,4d' "$1" > "$5" ;;
esac`)
	cfg.Sync.MinScore = 1
	if _, err := f.service.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	run := func() Job {
		t.Helper()
		job, err := f.service.Sync(ctx, KindMovie, f.video.ID, SyncRequest{Mode: "advanced", Path: input, ReferencePath: reference})
		if err != nil {
			t.Fatal(err)
		}
		f.service.execute(ctx, job)
		stored, err := f.service.Job(ctx, job.ID)
		if err != nil || stored.Status != "done" {
			t.Fatalf("job = %+v, %v", stored, err)
		}
		return stored
	}
	job := run()
	outputs, err := f.service.store.Outputs(ctx, KindMovie, f.video.ID)
	if err != nil || len(outputs) != 1 || outputs[0].Payload != aligned || !strings.Contains(job.Detail, "split alignment with local adjustments") {
		t.Fatalf("unexpected preview for %+v (%d outputs), %v", job, len(outputs), err)
	}
	if got := string(mustRead(t, filepath.Join(f.root, input))); got != original {
		t.Fatal("source changed before review")
	}
	if err := os.WriteFile(filepath.Join(f.root, input), []byte(strings.ReplaceAll(original, "перон", "коловоз")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApplyOutput(ctx, outputs[0].ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("applying preview over new text: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.root, input), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApplyOutput(ctx, outputs[0].ID); err != nil {
		t.Fatal(err)
	}
	if after := run(); !strings.Contains(after.Detail, "No change") {
		t.Fatalf("second sync = %+v", after)
	}
	if outputs, err := f.service.store.Outputs(ctx, KindMovie, f.video.ID); err != nil || len(outputs) != 0 {
		t.Fatalf("unexpected duplicate preview: %d, %v", len(outputs), err)
	}
}

func TestAdvancedTimingFailsClosed(t *testing.T) {
	dir := t.TempDir()
	input, ref, _, _ := timingFixture(t, dir, "film")
	opts := realHelperOptions("", filepath.Join(dir, input), filepath.Join(dir, ref))
	opts.Mode, opts.MinScore = "advanced", 1
	for _, tc := range []struct {
		name, script string
		limit        float64
	}{
		{"missing cue", `sed '1,4d' "$1" > "$5"`, 30},
		{"wrong order", `sed 's/Cue 1$/Cue X/; s/Cue 2$/Cue 1/; s/Cue X$/Cue 2/' "$1" > "$5"`, 30},
		{"excessive shift", `cp "$1" "$5"`, 3},
		{"poor timing", `cp "$3" "$5"`, 30},
		{"low score", `cp "$1" "$5"; echo 'low-quality alignment (score too low)'`, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts.HelperPath, _ = writeFakeHelper(t, tc.script)
			opts.MaxOffset = tc.limit
			if _, out, err := RunSync(t.Context(), opts); !errors.Is(err, ErrLowQualitySync) || out != nil {
				t.Fatalf("output size %d, error %v", len(out), err)
			}
		})
	}
}

func TestAdvancedTimingBoundsOffsetAfterFrameRateConversion(t *testing.T) {
	dir := t.TempDir()
	input, ref, _, aligned := timingFixture(t, dir, "film")
	doc, err := ParseDocument([]byte(aligned))
	if err != nil {
		t.Fatal(err)
	}
	scaled, err := doc.Scale(24, 25)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, input), scaled, 0600); err != nil {
		t.Fatal(err)
	}
	helper, _ := writeFakeHelper(t, `cp "$1" "$5"`)
	opts := realHelperOptions(helper, filepath.Join(dir, input), filepath.Join(dir, ref))
	opts.Mode, opts.MaxOffset, opts.MinScore = "advanced", 1, 1
	if _, out, err := RunSync(t.Context(), opts); err != nil || string(out) != aligned {
		t.Fatalf("frame-rate conversion = %d bytes, %v", len(out), err)
	}
	opts.NoFixFramerate = true
	if _, out, err := RunSync(t.Context(), opts); !errors.Is(err, ErrLowQualitySync) || out != nil {
		t.Fatalf("unexpected frame-rate conversion = %d bytes, %v", len(out), err)
	}
}

func TestRealHelperAdvancedTiming(t *testing.T) {
	dir := t.TempDir()
	var input, reference strings.Builder
	start := 10 * time.Second
	for i := 1; i <= 180; i++ {
		start += time.Duration(3000+i*1747%6101) * time.Millisecond
		end := start + time.Duration(1200+i*719%1501)*time.Millisecond
		delay := 3 * time.Second
		if i > 90 {
			delay = 9 * time.Second
		}
		fmt.Fprintf(&input, "%d\n%s --> %s\nИзчакайте на перон %d.\n\n", i, formatSRTTime(start+delay), formatSRTTime(end+delay), i)
		fmt.Fprintf(&reference, "%d\n%s --> %s\nPlease wait on platform %d.\n\n", i, formatSRTTime(start), formatSRTTime(end), i)
	}
	opts := realHelperOptions(realHelperPath(t), filepath.Join(dir, "input.srt"), filepath.Join(dir, "reference.srt"))
	opts.Mode, opts.NoFixFramerate = "advanced", true
	for name, data := range map[string]string{opts.Input: input.String(), opts.Reference: reference.String()} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if lapse := os.Getenv("TEST_LAPSE_PATH"); lapse != "" {
		opts.Output = filepath.Join(dir, "lapse.srt")
		data, err := runLapse(t.Context(), lapse, opts)
		if err != nil || len(data) == 0 {
			t.Fatalf("LAPSE: %v", err)
		}
	}
	result, out, err := RunSync(t.Context(), opts)
	if err != nil || !result.Changed {
		t.Fatalf("multi-cut sync = %+v, %v", result, err)
	}
	doc, err := ParseDocument(out)
	if err != nil || len(doc.cues) != 180 {
		t.Fatalf("invalid result: %v", err)
	}
	ref, err := ParseDocument([]byte(reference.String()))
	if err != nil {
		t.Fatal(err)
	}
	for i, cue := range doc.cues {
		if (cue.start - ref.cues[i].start).Abs() > 50*time.Millisecond {
			t.Fatalf("cue %d: %s vs %s (%s)", i+1, cue.start, ref.cues[i].start, result.Detail)
		}
	}
}
