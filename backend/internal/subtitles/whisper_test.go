package subtitles

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	whisperKey = "invented-whisper-key"
	whisperSRT = "1\n00:00:00,500 --> 00:00:02,000\nGenerated line.\n"
)

// whisperRequest is one request the invented Whisper server received.
type whisperRequest struct {
	path, query, key, fileName, contentType string
	size                                    int
	head                                    []byte
}

// whisperServer serves an invented whisper-asr-webservice below /asr-proxy, as behind a reverse proxy.
func whisperServer(t *testing.T, detected string, srt string) (*httptest.Server, func() []whisperRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []whisperRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := whisperRequest{path: r.URL.Path, query: r.URL.RawQuery, key: r.Header.Get("X-API-Key")}
		if media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && media == "multipart/form-data" {
			part, err := multipart.NewReader(r.Body, params["boundary"]).NextPart()
			if err == nil {
				data, _ := io.ReadAll(part)
				seen.fileName, seen.contentType, seen.size, seen.head = part.FileName(), part.FormName(), len(data), data[:min(len(data), 4)]
			}
		}
		mu.Lock()
		requests = append(requests, seen)
		mu.Unlock()
		if seen.key != whisperKey {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"detail":"Invalid or missing API key"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case seen.size == 0:
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"detail":[{"type":"missing","loc":["body","audio_file"],"msg":"Field required"}]}`))
		case r.URL.Path == "/asr-proxy/detect-language":
			w.Write([]byte(`{"detected_language":"invented","language_code":"` + detected + `","confidence":0.93}`))
		case r.URL.Path == "/asr-proxy/asr":
			w.Header().Set("Content-Type", "application/x-subrip")
			w.Write([]byte(srt))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server, func() []whisperRequest {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

func openWhisper(t *testing.T, settings map[string]string) *whisperAI {
	t.Helper()
	kind, _ := providerType(providerTypeWhisper)
	normalized, err := kind.normalize(settings)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	p, err := newWhisper(Provider{ID: "whisper", Name: "Whisper", Type: providerTypeWhisper, Enabled: true, Settings: normalized}, &http.Client{})
	if err != nil {
		t.Fatalf("newWhisper: %v", err)
	}
	return p
}

// whisperVideo builds a short file with an untagged tone and a tagged tone.
func whisperVideo(t *testing.T, language string) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	target := filepath.Join(t.TempDir(), "Film (2020).mkv")
	command := exec.Command(ffmpeg, "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=4", "-f", "lavfi", "-i", "sine=frequency=660:duration=4",
		"-map", "0:a", "-map", "1:a", "-c:a", "flac", "-metadata:s:a:0", "language=und", "-metadata:s:a:1", "language="+language, target)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot build the fixture: %v %s", err, output)
	}
	return target
}

func TestWhisperChoicesFollowAudioTracks(t *testing.T) {
	streams := []Stream{
		{Index: 0, Type: "video"},
		{Index: 1, Type: "audio"},
		{Index: 2, Type: "audio", Language: "fra"},
		{Index: 3, Type: "audio", Language: "fre", Title: "Commentary"},
		{Index: 4, Type: "audio", Language: "fra", Default: true},
		{Index: 5, Type: "audio", Language: "xho"},
		{Index: 6, Type: "subtitle", Language: "eng"},
	}
	ids := func(streams []Stream, out string) []string {
		var got []string
		for _, choice := range whisperChoices(streams, out) {
			got = append(got, choice.fileID(out))
		}
		return got
	}
	// The default track goes first, untagged audio is detected last and unsupported audio is skipped.
	if got := ids(streams, "fr"); !slices.Equal(got, []string{"transcribe/4/fr/fr", "transcribe/2/fr/fr", "transcribe/3/fr/fr", "detect/1/-/fr"}) {
		t.Fatalf("French choices = %v", got)
	}
	if got := ids(streams, "en"); !slices.Equal(got, []string{"translate/4/fr/en", "translate/2/fr/en", "translate/3/fr/en", "detect/1/-/en"}) {
		t.Fatalf("English choices = %v", got)
	}
	// An English track rules out translation.
	withEnglish := append(slices.Clone(streams), Stream{Index: 7, Type: "audio", Language: "eng"})
	if got := ids(withEnglish, "en"); !slices.Equal(got, []string{"transcribe/7/en/en", "detect/1/-/en"}) {
		t.Fatalf("English choices with English audio = %v", got)
	}
	if got := ids(streams, "de"); !slices.Equal(got, []string{"detect/1/-/de"}) {
		t.Fatalf("German choices = %v", got)
	}
	if got := ids(streams, "tlh"); got != nil {
		t.Fatalf("unsupported language choices = %v", got)
	}
	if label := whisperChoices(streams, "fr")[2].label("fr"); !strings.Contains(label, "Generated by Whisper") || !strings.Contains(label, `French audio track 3 "Commentary"`) {
		t.Fatalf("label = %q", label)
	}
}

func TestWhisperSettingsKeepTheServerAddressSafe(t *testing.T) {
	kind, _ := providerType(providerTypeWhisper)
	if !kind.manualOnly || !kind.Movies || !kind.TV || kind.missing(map[string]string{}) != "Server URL" {
		t.Fatalf("registry entry = %+v", kind)
	}
	for _, endpoint := range []string{"ftp://whisper.invalid", "http://user:pass@whisper.invalid", "http://whisper.invalid/?key=1", "http://whisper.invalid/#x", "whisper.invalid:9000"} {
		if _, err := newWhisper(Provider{Settings: map[string]string{"endpoint": endpoint}}, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("endpoint %q = %v", endpoint, err)
		}
	}
	for _, minutes := range []string{"4", "1441", "soon"} {
		if _, err := newWhisper(Provider{Settings: map[string]string{"endpoint": "http://whisper.invalid", "timeoutMinutes": minutes}}, nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("timeout %q = %v", minutes, err)
		}
	}
	p := openWhisper(t, map[string]string{"endpoint": "https://proxy.invalid/whisper/"})
	if p.endpoint != "https://proxy.invalid/whisper" || p.minutes != whisperTimeoutMinutes {
		t.Fatalf("provider = %+v", p)
	}
	// A draft without an address sends nothing.
	draft := openWhisper(t, map[string]string{})
	if _, err := draft.Test(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("draft test = %v", err)
	}
}

func TestWhisperTestAndSearchSendNoAudio(t *testing.T) {
	server, requests := whisperServer(t, "de", whisperSRT)
	ctx := context.Background()
	p := openWhisper(t, map[string]string{"endpoint": server.URL + "/asr-proxy", "apiKey": whisperKey})
	message, err := p.Test(ctx)
	if err != nil || !strings.Contains(message, "accepted the API key") {
		t.Fatalf("test = %q, %v", message, err)
	}
	wrong := openWhisper(t, map[string]string{"endpoint": server.URL + "/asr-proxy", "apiKey": "wrong"})
	if _, err := wrong.Test(ctx); !errors.Is(err, ErrNotConfigured) || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("wrong key = %v", err)
	}
	unprobed, err := p.Search(ctx, SearchQuery{Languages: []string{"pt-BR", "tlh"}})
	if err != nil || len(unprobed) != 1 || unprobed[0].FileID != "auto/-/-/pt" || unprobed[0].Language != "pt" || !unprobed[0].generated {
		t.Fatalf("unprobed results = %+v, %v", unprobed, err)
	}
	p.streams, p.probed = []Stream{{Index: 1, Type: "audio", Language: "ger"}}, true
	probed, err := p.Search(ctx, SearchQuery{Languages: []string{"de", "en", "fr"}})
	if err != nil || len(probed) != 2 || probed[0].FileID != "transcribe/1/de/de" || probed[1].FileID != "translate/1/de/en" {
		t.Fatalf("probed results = %+v, %v", probed, err)
	}
	got := requests()
	if len(got) != 2 || got[0].path != "/asr-proxy/detect-language" || got[0].size != 0 || got[0].query != "" || got[1].key != "wrong" {
		t.Fatalf("requests = %+v", got)
	}
}

func TestWhisperRefusesRedirectsAndHidesErrorBodies(t *testing.T) {
	var leaked sync.Map
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.URL.Path, r.Header.Get("X-API-Key"))
	}))
	defer elsewhere.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/asr") {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"detail":"cannot read /srv/private/Film (2020).mkv"}`))
			return
		}
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()
	ctx := context.Background()
	p := openWhisper(t, map[string]string{"endpoint": redirecting.URL, "apiKey": whisperKey})
	if _, err := p.Test(ctx); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirected test = %v", err)
	}
	audio := filepath.Join(t.TempDir(), "audio.wav")
	os.WriteFile(audio, []byte("RIFF"), 0o600)
	if _, err := p.detect(ctx, audio); err == nil {
		t.Fatal("an unreadable WAV must not be sent")
	}
	if _, err := p.generate(ctx, audio, "transcribe", "de"); err == nil || strings.Contains(err.Error(), "/srv") || strings.Contains(err.Error(), redirecting.URL) {
		t.Fatalf("error = %v", err)
	}
	leaked.Range(func(key, value any) bool {
		t.Fatalf("a redirect reached another origin: %v %v", key, value)
		return false
	})
}

func TestWhisperDownloadChecksTheVideoAndGenerates(t *testing.T) {
	video := whisperVideo(t, "deu")
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	server, requests := whisperServer(t, "de", whisperSRT)
	ctx := context.Background()
	download := func(fileID string, request DownloadRequest) (Downloaded, []whisperRequest, error) {
		before := len(requests())
		p := openWhisper(t, map[string]string{"endpoint": server.URL + "/asr-proxy/", "apiKey": whisperKey})
		p.job = &whisperJob{video: video, request: request, progress: func(int, string) {}}
		downloaded, err := p.Download(ctx, fileID)
		return downloaded, requests()[before:], err
	}

	downloaded, sent, err := download("transcribe/1/de/de", DownloadRequest{Language: "de"})
	if err != nil || string(downloaded.Data) != whisperSRT || len(sent) != 1 {
		t.Fatalf("transcribe = %q, %+v, %v", downloaded.Data, sent, err)
	}
	if upload := sent[0]; upload.path != "/asr-proxy/asr" || upload.query != "encode=true&language=de&output=srt&task=transcribe" ||
		upload.fileName != "audio.wav" || upload.contentType != "audio_file" || string(upload.head) != "RIFF" || upload.key != whisperKey {
		t.Fatalf("upload = %+v", upload)
	}
	if _, sent, err = download("translate/1/de/en", DownloadRequest{Language: "en"}); err != nil || len(sent) != 1 || sent[0].query != "encode=true&language=de&output=srt&task=translate" {
		t.Fatalf("translate = %+v, %v", sent, err)
	}
	// The selected original track can be translated even when a separate English dub is available.
	german := video
	video = whisperVideo(t, "eng")
	if _, sent, err = download("detect/0/-/en", DownloadRequest{Language: "en"}); err != nil || len(sent) != 2 ||
		sent[0].path != "/asr-proxy/detect-language" || sent[0].query != "encode=false" || sent[0].fileName != "audio.pcm" || sent[0].size == 0 || sent[0].size > whisperClipBytes ||
		sent[1].query != "encode=true&language=de&output=srt&task=translate" {
		t.Fatalf("detect = %+v, %v", sent, err)
	}
	video = german
	if _, sent, err = download("detect/0/-/fr", DownloadRequest{Language: "fr"}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "German") || len(sent) != 1 {
		t.Fatalf("wrong detected language = %+v, %v", sent, err)
	}
	if _, sent, err = download("auto/-/-/de", DownloadRequest{Language: "de"}); err != nil || len(sent) != 1 || !strings.Contains(sent[0].query, "task=transcribe") {
		t.Fatalf("auto = %+v, %v", sent, err)
	}
	// Stale, forged and mismatched selections are refused before any audio leaves.
	for _, attempt := range []struct {
		fileID  string
		request DownloadRequest
		want    error
	}{
		{"transcribe/5/de/de", DownloadRequest{Language: "de"}, ErrConflict},
		{"transcribe/0/de/de", DownloadRequest{Language: "de"}, ErrConflict},
		{"transcribe/1/de/de", DownloadRequest{Language: "fr"}, ErrConflict},
		{"transcribe/1/de/de", DownloadRequest{Language: "de", HI: true}, ErrInvalid},
		{"transcribe/1/de/de", DownloadRequest{Language: "de", Forced: true}, ErrInvalid},
		{"transcribe/1/de/de", DownloadRequest{Language: "de-AT"}, ErrInvalid},
		{"../../etc/passwd", DownloadRequest{Language: "de"}, ErrConflict},
	} {
		if _, sent, err := download(attempt.fileID, attempt.request); !errors.Is(err, attempt.want) || len(sent) != 0 {
			t.Fatalf("%s %+v = %+v, %v", attempt.fileID, attempt.request, sent, err)
		}
	}
	unattended := openWhisper(t, map[string]string{"endpoint": server.URL + "/asr-proxy", "apiKey": whisperKey})
	if _, err := unattended.Download(ctx, "transcribe/1/de/de"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("download without a job = %v", err)
	}
	broken, brokenRequests := whisperServer(t, "de", "not subtitles")
	p := openWhisper(t, map[string]string{"endpoint": broken.URL + "/asr-proxy", "apiKey": whisperKey})
	p.job = &whisperJob{video: video, request: DownloadRequest{Language: "de"}, progress: func(int, string) {}}
	if _, err := p.Download(ctx, "transcribe/1/de/de"); !errors.Is(err, ErrInvalid) || len(brokenRequests()) != 1 {
		t.Fatalf("unusable output = %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(scratch, "constellarr-whisper-*")); len(left) != 0 {
		t.Fatalf("temporary audio was left behind: %v", left)
	}
}

func TestWhisperDownloadStopsAtItsDeadline(t *testing.T) {
	video := whisperVideo(t, "deu")
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-release
	}))
	defer server.Close()
	defer close(release)
	p := openWhisper(t, map[string]string{"endpoint": server.URL})
	p.job = &whisperJob{video: video, request: DownloadRequest{Language: "de"}, progress: func(int, string) {}}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if _, err := p.Download(ctx, "transcribe/1/de/de"); !errors.Is(err, ErrTimeout) || !strings.Contains(err.Error(), "transcription timeout") {
		t.Fatalf("deadline = %v", err)
	}
}

func TestWhisperClipReadsPCMSamples(t *testing.T) {
	header := func(dataSize uint32) []byte {
		var b bytes.Buffer
		b.WriteString("RIFF\x00\x00\x00\x00WAVE")
		b.WriteString("LIST\x04\x00\x00\x00INFO")
		b.WriteString("fmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00")
		b.WriteString("data")
		b.Write([]byte{byte(dataSize), byte(dataSize >> 8), byte(dataSize >> 16), byte(dataSize >> 24)})
		return b.Bytes()
	}
	path := filepath.Join(t.TempDir(), "audio.wav")
	samples := bytes.Repeat([]byte{1, 2}, whisperClipBytes)
	// ffmpeg can leave the data size unset when it cannot seek back.
	for _, size := range []uint32{uint32(len(samples)), 0} {
		os.WriteFile(path, append(header(size), samples...), 0o600)
		clip, err := whisperClip(path)
		if err != nil || len(clip) != whisperClipBytes || clip[0] != 1 {
			t.Fatalf("clip = %d bytes, %v", len(clip), err)
		}
	}
	stereo := bytes.Replace(header(4), []byte("\x01\x00\x01\x00\x80"), []byte("\x01\x00\x02\x00\x80"), 1)
	os.WriteFile(path, append(stereo, 1, 2, 3, 4), 0o600)
	if _, err := whisperClip(path); !errors.Is(err, ErrInvalid) {
		t.Fatalf("stereo clip = %v", err)
	}
}

// Only an explicit download from Find sends audio, and the job works from the stored request after a restart.
func TestWhisperServiceGeneratesOnlyOnExplicitDownload(t *testing.T) {
	server, requests := whisperServer(t, "fr", whisperSRT)
	pool := testPool(t)
	movieService, movie, root := catalogFixture(t, pool)
	ctx := context.Background()
	service, err := New(ctx, pool, Options{Movies: movieService})
	if err != nil {
		t.Fatalf("subtitles.New: %v", err)
	}
	t.Cleanup(service.Close)
	cfg, err := service.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Enabled, cfg.AutoSearch, cfg.AutoDownload, cfg.CutoffScore = true, true, true, 0
	cfg.Providers = []Provider{{ID: "whisper", Name: "Whisper", Type: providerTypeWhisper, Enabled: true,
		Settings: map[string]string{"endpoint": server.URL + "/asr-proxy", "apiKey": whisperKey}}}
	if _, err := service.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	// Scanning stores the probe; scheduled and bulk searches skip a manual-only provider.
	if _, err := service.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	service.schedule(ctx)
	if _, err := service.SearchMissing(ctx, SearchMissingRequest{MovieID: movie.ID}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("bulk search = %v", err)
	}
	outcome, err := service.Search(ctx, KindMovie, movie.ID, []LanguagePreference{{Code: "fr"}, {Code: "en"}, {Code: "fr", Forced: true}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, result := range outcome.Results {
		ids = append(ids, result.FileID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"transcribe/1/fr/fr", "translate/1/fr/en"}) || len(requests()) != 0 {
		t.Fatalf("search = %v, %d requests", ids, len(requests()))
	}
	job, err := service.Download(ctx, KindMovie, movie.ID, DownloadRequest{ProviderID: "whisper", FileID: "transcribe/1/fr/fr", Language: "fr", Score: 40, MatchedBy: matchTitle})
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(ctx, pool, Options{Movies: movieService})
	if err != nil {
		t.Fatalf("subtitles.New after restart: %v", err)
	}
	t.Cleanup(restarted.Close)
	restarted.execute(ctx, job)
	if stored, err := restarted.Job(ctx, job.ID); err != nil || stored.Status != "done" {
		t.Fatalf("job = %+v, %v", stored, err)
	}
	if sent := requests(); len(sent) != 1 || sent[0].path != "/asr-proxy/asr" || !strings.Contains(sent[0].query, "task=transcribe") || string(sent[0].head) != "RIFF" {
		t.Fatalf("uploads = %+v", sent)
	}
	rel := "Fixture Movie (2020)/Fixture Movie (2020) [WEBDL-1080p].fr.srt"
	if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err != nil || string(data) != whisperSRT {
		t.Fatalf("sidecar = %q, %v", data, err)
	}
	// A generated file is never an upgrade candidate, and Try another never generates another one.
	sidecar, err := restarted.store.Sidecar(ctx, KindMovie, movie.ID, rel)
	if err != nil || sidecar.ProviderID != "whisper" || sidecar.MatchedBy != "" || sidecar.downloadDigest != "" {
		t.Fatalf("sidecar = %+v, %v", sidecar, err)
	}
	if result, err := restarted.TryAnother(ctx, KindMovie, movie.ID, rel); !errors.Is(err, ErrNotConfigured) || result.Job != nil || len(requests()) != 1 {
		t.Fatalf("try another = %+v, %v, %d requests", result, err, len(requests()))
	}
	if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err != nil || string(data) != whisperSRT {
		t.Fatalf("try another changed the current subtitle = %q, %v", data, err)
	}
}
