package subtitles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestDefaultConfigBoundsEmbeddedStreams(t *testing.T) {
	cfg := defaultConfig()
	if cfg.Sync.MaxEmbeddedStreamIndex != 64 {
		t.Fatalf("default max embedded stream index = %d", cfg.Sync.MaxEmbeddedStreamIndex)
	}
	if cfg.Sync.TimeoutSeconds == 0 || cfg.AI.MaxTokens == 0 || cfg.AI.MaxCharacters == 0 {
		t.Fatalf("default config has zero budgets: %+v", cfg)
	}
	legacy := applyConfigDefaults(Config{})
	if legacy.Sync.MaxEmbeddedStreamIndex != 64 || legacy.ScanMinutes == 0 || legacy.DefaultProfileID == "" || len(legacy.Providers) == 0 {
		t.Fatalf("legacy zero config was not filled: %+v", legacy)
	}
}

func TestEpisodeLabelOmitsSeriesTitle(t *testing.T) {
	label := episodeLabel(tv.Episode{Season: 1, Number: 4, Title: "Magic Xylophone"})
	if label != "S01E04 · Magic Xylophone" {
		t.Fatalf("episode label = %q", label)
	}
	if label := episodeLabel(tv.Episode{Season: 2, Number: 10}); label != "S02E10" {
		t.Fatalf("untitled episode label = %q", label)
	}
}

func TestScanAdmissionRefusesAfterClose(t *testing.T) {
	service := &Service{jobs: map[string]context.CancelFunc{}, wake: make(chan struct{}, 1)}
	service.Close()
	if err := service.launchScan(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("scan admission after close = %v", err)
	}
	if service.scanRunning.Load() {
		t.Fatal("a refused scan must not keep the scan slot")
	}
}

func TestWantedRowsSkipALanguageTheAudioHas(t *testing.T) {
	profile := Profile{Languages: []LanguagePreference{{Code: "en"}, {Code: "bg"}}, SkipAudioLanguages: true}
	wanted := func(profile Profile, audio []string) []string {
		out := []string{}
		for _, row := range wantedRows(profile, nil, audio, false, time.Time{}) {
			out = append(out, fmt.Sprintf("%s/%t", row.Language, row.Forced))
		}
		return out
	}
	english := audioLanguages([]Stream{{Type: "audio", Language: "eng"}, {Type: "audio", Language: "und"}, {Type: "audio"}, {Type: "subtitle", Language: "bg"}})
	if !slices.Equal(english, []string{"en"}) {
		t.Fatalf("audio languages = %v", english)
	}
	if got := wanted(profile, english); !slices.Equal(got, []string{"bg/false"}) {
		t.Fatalf("English audio wants %v, not only Bulgarian", got)
	}
	profile.Languages[0].Forced = true
	if got := wanted(profile, english); !slices.Equal(got, []string{"en/true", "bg/false"}) {
		t.Fatalf("English audio must still want English forced: %v", got)
	}
	// Untagged audio, or the rule off, keeps every language wanted.
	if got := wanted(profile, audioLanguages([]Stream{{Type: "audio", Language: "und"}})); len(got) != 3 {
		t.Fatalf("untagged audio wants %v", got)
	}
	profile.SkipAudioLanguages = false
	if got := wanted(profile, english); len(got) != 3 {
		t.Fatalf("with the rule off English audio wants %v", got)
	}
}

func TestHearingPreferenceWantsOneSubtitlePerLanguage(t *testing.T) {
	var profile Profile
	if err := json.Unmarshal([]byte(`{"id":"old","languages":[{"code":"en","forced":true,"hi":true},{"code":"de","hi":false},{"code":"fr","hearingImpaired":"avoid"}]}`), &profile); err != nil {
		t.Fatal(err)
	}
	hearing := []Hearing{}
	for _, language := range profile.Languages {
		hearing = append(hearing, language.HearingImpaired)
	}
	if !slices.Equal(hearing, []Hearing{HearingPrefer, HearingAny, HearingAvoid}) || profile.SkipAudioLanguages {
		t.Fatalf("stored hi switch must load as prefer and keep the audio rule off: %+v", profile)
	}
	rows := wantedRows(profile, nil, nil, false, time.Time{})
	if len(rows) != 4 || rows[0].Language != "en" || rows[0].Forced || rows[1].Language != "en" || !rows[1].Forced || rows[0].HI {
		t.Fatalf("one English subtitle and its forced one must be wanted, not a second HI file: %+v", rows)
	}
	// Only a required hearing-impaired file marks the wanted row, and a plain file satisfies a preference.
	profile.Languages[0].HearingImpaired = HearingRequire
	rows = wantedRows(profile, []Sidecar{{Language: "en"}, {Language: "en", Forced: true}}, nil, false, time.Time{})
	if !rows[0].HI || rows[0].Status != "wanted" || rows[1].HI || rows[1].Status != "satisfied" {
		t.Fatalf("requiring HI for full dialogue must still accept a regular forced track: %+v", rows)
	}
	profile.Languages[0].HearingImpaired = HearingPrefer
	if rows := wantedRows(profile, []Sidecar{{Language: "en"}}, nil, false, time.Time{}); rows[0].Status != "satisfied" {
		t.Fatalf("preferred HI row = %+v", rows[0])
	}
}
