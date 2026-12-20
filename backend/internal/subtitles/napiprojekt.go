package subtitles

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/library"
)

const (
	providerTypeNapiProjekt = "napiprojekt"
	napiProjektEndpoint     = "https://napiprojekt.pl/unit_napisy/dl.php"
	napiProjektHashBytes    = 10 << 20
)

// napiProjektInterval paces the keyless API per endpoint; a search makes one lookup.
var napiProjektInterval = time.Second

// errNoFrameRate marks a frame-based subtitle that cannot be timed without the video's frame rate.
var errNoFrameRate = fmt.Errorf("%w: the NapiProjekt subtitle counts frames and the video frame rate is unknown", ErrInvalid)

type napiProjekt struct {
	videoFPS float64
	id       string
	name     string
	api      *keyedAPI
}

func newNapiProjekt(cfg Provider, client *http.Client) (*napiProjekt, error) {
	api, err := newKeyedAPI("NapiProjekt", cfg, client, napiProjektEndpoint, "", "", napiProjektInterval)
	if err != nil {
		return nil, err
	}
	api.client.CheckRedirect = sameOriginRedirects
	return &napiProjekt{id: cfg.ID, name: cfg.Name, api: api}, nil
}

func (p *napiProjekt) ID() string   { return p.id }
func (p *napiProjekt) Name() string { return p.name }

// videoNapiHash opens the video below its library root only when a Polish NapiProjekt search needs it.
func videoNapiHash(video Video) string {
	handle, err := library.Open(video.rootPath, video.Path)
	if err != nil {
		return ""
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return napiProjektHash(handle, info.Size())
}

// napiProjektHash is the lowercase MD5 of the first 10 MiB, or of the whole shorter file.
func napiProjektHash(file io.Reader, size int64) string {
	want := min(size, napiProjektHashBytes)
	if want <= 0 {
		return ""
	}
	sum := md5.New()
	if n, err := io.CopyN(sum, file, want); err != nil || n != want {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// napiProjektSubhash is the protocol's short secondary identifier derived from the file hash.
func napiProjektSubhash(hash string) string {
	out := make([]byte, 0, 5)
	for i, at := range []int{0xe, 0x3, 0x6, 0x8, 0x2} {
		digit, _ := strconv.ParseUint(hash[at:at+1], 16, 8)
		start := []int{0, 0xd, 0x10, 0xb, 0x5}[i] + int(digit)
		value, _ := strconv.ParseUint(hash[start:min(start+2, len(hash))], 16, 16)
		product := strconv.FormatUint(value*uint64([]int{2, 2, 5, 4, 3}[i]), 16)
		out = append(out, product[len(product)-1])
	}
	return string(out)
}

var napiProjektFileID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Search asks for the Polish subtitle of this exact file and lists it only when it is a readable subtitle.
func (p *napiProjekt) Search(ctx context.Context, query SearchQuery) ([]Result, error) {
	polish := slices.ContainsFunc(query.Languages, func(language string) bool { return strings.EqualFold(strings.Split(language, "-")[0], "pl") })
	if !polish || query.napiHash == nil {
		return []Result{}, nil
	}
	hash := query.napiHash()
	if hash == "" {
		return []Result{}, nil
	}
	data, err := p.fetch(ctx, hash, query.Video.FPS)
	if errors.Is(err, errNoFrameRate) || (err == nil && data == nil) {
		return []Result{}, nil
	}
	if err != nil {
		return nil, err
	}
	format := string(detectFormat(data))
	return []Result{{
		ProviderID:   p.id,
		ProviderName: p.name,
		FileID:       hash,
		SubtitleID:   hash,
		Language:     "pl",
		Format:       format,
		Release:      truncate(query.VideoName, maxTextRunes),
		FileName:     truncate(query.VideoName+"."+format, maxTextRunes),
		MatchedBy:    matchHash,
	}}, nil
}

// Download asks for the same file hash again and repeats the checks and frame conversion of the search.
func (p *napiProjekt) Download(ctx context.Context, fileID string) (Downloaded, error) {
	if !napiProjektFileID.MatchString(fileID) {
		return Downloaded{}, fmt.Errorf("%w: a NapiProjekt file hash is required", ErrInvalid)
	}
	data, err := p.fetch(ctx, fileID, p.videoFPS)
	if err != nil {
		return Downloaded{}, err
	}
	if data == nil {
		return Downloaded{}, errors.New("NapiProjekt no longer has a subtitle for this file")
	}
	return Downloaded{Data: data, FileName: fileID + "." + string(detectFormat(data))}, nil
}

// Test asks for the all-zero hash, which the service answers with its NPc0 miss.
func (p *napiProjekt) Test(ctx context.Context) (string, error) {
	data, _, err := p.api.get(ctx, "", napiProjektParams(strings.Repeat("0", 32)), searchBodyLimit)
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(data, []byte("NPc0")) {
		return "", errors.New("NapiProjekt returned an unexpected response; check the API endpoint")
	}
	return "API reachable", nil
}

// napiProjektParams are the public, account-free file request fields; no title, path or file name is sent.
func napiProjektParams(hash string) url.Values {
	return url.Values{
		"v": {"dreambox"}, "kolejka": {"false"}, "nick": {""}, "pass": {""}, "napios": {"Linux"},
		"l": {"PL"}, "f": {hash}, "t": {napiProjektSubhash(hash)},
	}
}

// fetch returns the readable UTF-8 subtitle for a hash, or nil on a miss.
func (p *napiProjekt) fetch(ctx context.Context, hash string, fps float64) ([]byte, error) {
	data, _, err := p.api.get(ctx, "", napiProjektParams(hash), downloadBodyLimit)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(data, []byte("NPc0")) {
		return nil, nil
	}
	unreadable := errors.New("NapiProjekt returned a response that is not a readable subtitle")
	if archiveKind(data) != "" || bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		return nil, unreadable
	}
	text, err := DecodeSubtitle(data, "pl")
	if err != nil {
		return nil, unreadable
	}
	converted, err := microDVDToSRT(text, fps)
	if err != nil {
		return nil, err
	}
	if converted != nil {
		text = converted
	}
	if _, err := ParseDocument(text); err != nil {
		return nil, unreadable
	}
	return text, nil
}

var (
	microDVDLine = regexp.MustCompile(`^\{([0-9]+)\}\{([0-9]+)\}(.*)$`)
	microDVDTag  = regexp.MustCompile(`\{[A-Za-z]:[^}]*\}`)
)

// microDVDToSRT converts {start}{end} frame lines to SRT, nil when the text is not MicroDVD.
// A leading {1}{1}rate line declares the subtitle's own frame rate, which wins over the video's.
func microDVDToSRT(text []byte, videoFPS float64) ([]byte, error) {
	body := strings.TrimSpace(string(text))
	first, _, _ := strings.Cut(body, "\n")
	if !microDVDLine.MatchString(first) {
		return nil, nil
	}
	fps := 0.0
	var out strings.Builder
	cue, number := 0, 0
	for line := range strings.Lines(body) {
		number++
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxCueBytes+64 {
			return nil, fmt.Errorf("%w: NapiProjekt cue is too long", ErrInvalid)
		}
		parts := microDVDLine.FindStringSubmatch(line)
		if parts == nil {
			return nil, fmt.Errorf("%w: NapiProjekt subtitle line %d is not a MicroDVD cue", ErrInvalid, number)
		}
		start, _ := strconv.ParseInt(parts[1], 10, 64)
		end, _ := strconv.ParseInt(parts[2], 10, 64)
		if declared, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64); fps == 0 && start <= 1 && end <= 1 && err == nil && declared > 1 && declared < 200 {
			fps = declared
			continue
		}
		if fps == 0 {
			if videoFPS <= 1 || videoFPS >= 200 {
				return nil, errNoFrameRate
			}
			fps = videoFPS
		}
		var texts []string
		for part := range strings.SplitSeq(microDVDTag.ReplaceAllString(parts[3], ""), "|") {
			if part = strings.TrimSpace(part); part != "" {
				texts = append(texts, part)
			}
		}
		if len(texts) == 0 {
			continue
		}
		if end <= start || float64(end)/fps >= 360000 {
			return nil, fmt.Errorf("%w: NapiProjekt subtitle line %d has invalid times", ErrInvalid, number)
		}
		cue++
		fmt.Fprintf(&out, "%d\n%s --> %s\n%s\n\n", cue, srtTime(float64(start)/fps), srtTime(float64(end)/fps), strings.Join(texts, "\n"))
		if out.Len() > maxSubtitleBytes {
			return nil, fmt.Errorf("%w: converted NapiProjekt subtitle exceeds %d bytes", ErrInvalid, maxSubtitleBytes)
		}
	}
	return []byte(out.String()), nil
}

func srtTime(seconds float64) string {
	ms := int64(math.Round(seconds * 1000))
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
