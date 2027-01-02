package media

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	par2Magic        = "PAR2\x00PKT"
	par2FileDescType = "PAR 2.0\x00FileDesc"
	par2UniNameType  = "PAR 2.0\x00UniFileN"
	par2HeaderBytes  = 64
	par2MaxPackets   = 1 << 20
	par2MaxBodyBytes = 64 << 10
	par2Timeout      = time.Hour

	par2Scanning  = "Scanning"
	par2Repairing = "Repairing"
)

var (
	// ErrInsufficientRecovery reports that PAR2 verification found damage that cannot be repaired with the recovery files on disk.
	ErrInsufficientRecovery = errors.New("PAR2 recovery data cannot repair the damaged payload")
	// ErrPAR2Unreadable reports that the PAR2 files on disk have no usable verification metadata.
	ErrPAR2Unreadable = errors.New("PAR2 recovery data is unreadable")
	errPAR2Names      = errors.New("PAR2 recovery data contains unusable file names; refusing to repair")
	par2Percent       = regexp.MustCompile(`^(\w+): ([0-9.]+)%$`)
	// par2Source matches a file that held data of a protected file under another name.
	par2Source     = regexp.MustCompile(`^File: "(.+)" - (?:is a match for|found [0-9]+ of [0-9]+ data blocks from) "`)
	par2Target     = regexp.MustCompile(`^Target: "(.+)" - `)
	par2VolumeName = regexp.MustCompile(`(?i)\.vol(?:[0-9]+[+\-][0-9]+|[+\-]?[0-9]+)\.par2$`)
)

func verifyAndRepair(ctx context.Context, dir string, missingSegments int, report Report) error {
	set, err := par2Set(dir)
	if err != nil {
		return err
	}
	if set == "" {
		if missingSegments > 0 {
			logger.Warn("no PAR2 files found for download with missing segments", "missing_segments", missingSegments)
			return fmt.Errorf("download has %d missing segment(s) and no PAR2 recovery data is available", missingSegments)
		}
		logger.Debug("no PAR2 files found; skipping verification")
		return nil
	}
	logger.Info("verifying download with PAR2", "set", set, "missing_segments", missingSegments)
	repair, err := runPAR2(ctx, dir, "verify", set, func(phase string, percent float64) {
		if phase == par2Scanning {
			report(stageVerifying, int64(percent), 100)
		}
	})
	if err != nil {
		return unrepaired(missingSegments, err)
	}
	if !repair {
		logger.Info("PAR2 verification passed without repair", "set", set)
		return nil
	}
	logger.Info("PAR2 verification found repairable damage; starting repair", "set", set, "missing_segments", missingSegments)
	report(stageRepairing, 0, 0)
	if _, err := runPAR2(ctx, dir, "repair", set, repairProgress(report)); err != nil {
		return unrepaired(missingSegments, err)
	}
	logger.Info("PAR2 repair succeeded", "set", set)
	return nil
}

// repairProgress spreads one bar over a repair, which reads the files, rebuilds them, then reads the result again.
func repairProgress(report Report) func(string, float64) {
	rebuilt := false
	return func(phase string, percent float64) {
		switch {
		case phase == par2Repairing:
			rebuilt = true
			report(stageRepairing, int64(20+percent*0.6), 100)
		case phase == par2Scanning && rebuilt:
			report(stageRepairing, int64(80+percent*0.2), 100)
		case phase == par2Scanning:
			report(stageRepairing, int64(percent*0.2), 100)
		}
	}
}

func unrepaired(missingSegments int, err error) error {
	if missingSegments > 0 {
		return fmt.Errorf("download has %d missing segment(s) and PAR2 recovery could not repair the payload: %w", missingSegments, err)
	}
	return err
}

// par2Set validates the file names embedded in every PAR2 file par2cmdline may load before picking one.
func par2Set(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", errors.New("download input directory could not be read")
	}
	var mains, volumes []string
	found := false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".par2") {
			continue
		}
		if !entry.Type().IsRegular() {
			return "", ErrPAR2Unreadable
		}
		found = true
		names, err := par2Names(filepath.Join(dir, entry.Name()))
		if err != nil {
			return "", err
		}
		for _, name := range names {
			if !safePAR2Name(name) {
				return "", errPAR2Names
			}
		}
		if len(names) == 0 {
			continue
		}
		if par2VolumeName.MatchString(entry.Name()) {
			volumes = append(volumes, entry.Name())
		} else {
			mains = append(mains, entry.Name())
		}
	}
	candidates := mains
	if len(candidates) == 0 {
		candidates = volumes
	}
	if len(candidates) == 0 {
		if found {
			return "", ErrPAR2Unreadable
		}
		return "", nil
	}
	sort.Strings(candidates)
	return candidates[0], nil
}

// safePAR2Name normalizes Windows separators before confining the name to the input directory.
func safePAR2Name(name string) bool {
	if strings.ContainsRune(name, ':') {
		return false
	}
	if strings.ContainsRune(name, '\\') {
		name = strings.ReplaceAll(name, `\`, "/")
	}
	_, ok := cleanRel(name)
	return ok
}

func par2Names(file string) ([]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, ErrPAR2Unreadable
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, ErrPAR2Unreadable
	}
	buf, header := make([]byte, 64<<10), make([]byte, par2HeaderBytes)
	var names []string
	seen := make(map[string]bool)
	packets, nameBytes := 0, 0
	budget := max(info.Size(), 1<<20)
	// Scan through damage and packet bodies so corrupt lengths cannot hide later file names.
	for offset := int64(0); offset < info.Size(); {
		n, err := f.ReadAt(buf, offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, ErrPAR2Unreadable
		}
		if n < len(par2Magic) {
			break
		}
		for start := 0; start <= n-len(par2Magic); {
			index := bytes.Index(buf[start:n], []byte(par2Magic))
			if index < 0 {
				break
			}
			position := offset + int64(start+index)
			start += index + len(par2Magic)
			packets++
			if packets > par2MaxPackets {
				return nil, ErrPAR2Unreadable
			}
			if _, err := f.ReadAt(header, position); err != nil {
				continue
			}
			size := binary.LittleEndian.Uint64(header[8:16])
			if size < par2HeaderBytes || size%4 != 0 || size > uint64(info.Size()-position) {
				continue
			}
			packetType := string(header[48:64])
			if packetType != par2FileDescType && packetType != par2UniNameType {
				continue
			}
			body := int64(size) - par2HeaderBytes
			budget -= body
			if body > par2MaxBodyBytes || budget < 0 {
				return nil, ErrPAR2Unreadable
			}
			packet := make([]byte, int(size)-32)
			if _, err := f.ReadAt(packet, position+32); err != nil {
				return nil, ErrPAR2Unreadable
			}
			digest := md5.Sum(packet)
			if !bytes.Equal(digest[:], header[16:32]) {
				continue
			}
			data := packet[32:]
			var name string
			if packetType == par2FileDescType && len(data) >= 56 {
				name = strings.TrimRight(string(data[56:]), "\x00")
			} else if packetType == par2UniNameType && len(data) >= 32 {
				name = par2UTF16Name(data[32:])
			} else {
				return nil, ErrPAR2Unreadable
			}
			if !seen[name] {
				nameBytes += len(name)
				if nameBytes > 16<<20 {
					return nil, ErrPAR2Unreadable
				}
				seen[name] = true
				names = append(names, name)
			}
		}
		offset += int64(n - len(par2Magic) + 1)
	}
	return names, nil
}

func par2UTF16Name(raw []byte) string {
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(raw[i:]))
	}
	return strings.TrimRight(string(utf16.Decode(units)), "\x00")
}

// par2Candidates lists regular payload files so par2cmdline can match renamed data by content.
func par2Candidates(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasSuffix(strings.ToLower(entry.Name()), ".par2") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names, nil
}

// runPAR2 reports whether verification found repairable damage.
func runPAR2(ctx context.Context, dir, mode, file string, progress func(phase string, percent float64)) (bool, error) {
	bin, err := exec.LookPath("par2")
	if err != nil {
		return false, errors.New("par2 command line tool is not available; install par2cmdline")
	}
	candidates, err := par2Candidates(dir)
	if err != nil {
		return false, errors.New("download input directory could not be read")
	}
	runCtx, cancel := context.WithTimeout(ctx, par2Timeout)
	defer cancel()
	args := append([]string{mode, "-t2", "-m256", "--", file}, candidates...)
	logger.Debug("running par2", "mode", mode, "set", file, "candidates", len(candidates))
	startedAt := time.Now()
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + os.TempDir(), "LC_ALL=C"}
	out := par2Output{progress: progress}
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	durationMS := time.Since(startedAt).Milliseconds()
	if runErr == nil {
		logger.Debug("par2 finished", "mode", mode, "set", file, "exit_code", 0, "duration_ms", durationMS)
		if mode == "repair" {
			return false, removeRebuilt(dir, candidates, out)
		}
		return false, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}
	if runCtx.Err() != nil {
		logger.Warn("par2 timed out", "mode", mode, "set", file, "duration_ms", durationMS)
		return false, fmt.Errorf("PAR2 %s timed out", mode)
	}
	code := -1
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		code = exitErr.ExitCode()
	}
	if code < 0 {
		logger.Warn("par2 failed to start", "mode", mode, "set", file, "error", runErr)
		return false, fmt.Errorf("PAR2 %s failed to run", mode)
	}
	if mode == "verify" && code == 1 {
		logger.Debug("par2 verify reported repairable damage", "set", file, "duration_ms", durationMS, "output", out.summary())
		return true, nil
	}
	logger.Warn("par2 exited with error", "mode", mode, "set", file, "exit_code", code, "duration_ms", durationMS, "output", out.summary())
	if mode == "verify" && code == 2 {
		if detail := out.detail(); detail != "" {
			return false, fmt.Errorf("%w: %s", ErrInsufficientRecovery, detail)
		}
		return false, ErrInsufficientRecovery
	}
	if mode == "verify" && code == 4 {
		if detail := out.detail(); detail != "" {
			return false, fmt.Errorf("%w: %s", ErrPAR2Unreadable, detail)
		}
		return false, ErrPAR2Unreadable
	}
	if detail := out.detail(); detail != "" {
		return false, fmt.Errorf("PAR2 %s failed (exit code %d): %s", mode, code, detail)
	}
	return false, fmt.Errorf("PAR2 %s failed (exit code %d)", mode, code)
}

// removeRebuilt deletes the damaged downloads a repair leaves beside the files it rebuilt under their protected names, so they are not extracted too.
func removeRebuilt(dir string, downloaded []string, out par2Output) error {
	// A volume too damaged to match any block is only known by the volumes posted with it.
	archives := make(map[string]bool)
	for _, name := range out.sources {
		archives[archiveBase(name)] = true
	}
	delete(archives, "")
	for _, name := range downloaded {
		if slices.Contains(out.targets, name) || !slices.Contains(out.sources, name) && !archives[archiveBase(name)] {
			continue
		}
		err := os.Remove(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return errors.New("damaged download file could not be removed after repair")
		}
		logger.Info("removed damaged file rebuilt by PAR2", "file", name)
	}
	return nil
}

// par2Output passes percentages on and keeps the end of everything else for error messages.
type par2Output struct {
	tail     []byte
	line     []byte
	sources  []string
	targets  []string
	progress func(phase string, percent float64)
}

const par2OutputTail = 8 << 10

func (o *par2Output) Write(p []byte) (int, error) {
	for _, c := range p {
		if c != '\r' && c != '\n' && len(o.line) < par2OutputTail {
			o.line = append(o.line, c)
			continue
		}
		if match := par2Percent.FindSubmatch(o.line); match != nil {
			percent, _ := strconv.ParseFloat(string(match[2]), 64)
			o.progress(string(match[1]), percent)
		} else {
			if match := par2Source.FindSubmatch(o.line); match != nil {
				o.sources = append(o.sources, string(match[1]))
			} else if match := par2Target.FindSubmatch(o.line); match != nil {
				o.targets = append(o.targets, string(match[1]))
			}
			o.tail = append(append(o.tail, o.line...), '\n')
		}
		o.line = o.line[:0]
	}
	if len(o.tail) > par2OutputTail {
		o.tail = append(o.tail[:0], o.tail[len(o.tail)-par2OutputTail:]...)
	}
	return len(p), nil
}

func (o *par2Output) text() string {
	return strings.TrimSpace(string(o.tail) + string(o.line))
}

func (o *par2Output) detail() string {
	text := o.text()
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		text = strings.TrimSpace(text[i+1:])
	}
	var b strings.Builder
	for _, r := range text {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	detail := strings.TrimSpace(b.String())
	if len(detail) > 160 {
		detail = detail[:160]
	}
	return detail
}

func (o *par2Output) summary() string {
	text := o.text()
	if len(text) > 1024 {
		text = text[len(text)-1024:]
	}
	return strings.ReplaceAll(text, "\r", "")
}
