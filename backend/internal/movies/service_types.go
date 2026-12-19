package movies

import (
	"context"
	"sync"

	"github.com/IvanPopov200/Constellarr/backend/internal/downloads"
	"github.com/IvanPopov200/Constellarr/backend/internal/indexer"
	"github.com/IvanPopov200/Constellarr/backend/internal/library"
	"github.com/IvanPopov200/Constellarr/backend/internal/quality"
)

type Service struct {
	Store            *Store
	Downloads        *downloads.Manager
	syncMu           sync.Mutex
	startOnce        sync.Once
	cancel           context.CancelFunc
	workers          sync.WaitGroup
	wake             chan struct{}
	onJellyfinChange func(context.Context)
	observer         LibraryObserver
}

func (s *Service) SetJellyfinObserver(fn func(context.Context)) {
	s.onJellyfinChange = fn
}

// FileMove is one library video file that moved to a new root-relative path.
type FileMove struct{ ID, From, To string }

// LibraryObserver follows imported, moved and removed library videos; kind is "movie" or "episode".
type LibraryObserver interface {
	VideosImported(ctx context.Context, kind string, ids []string)
	VideosMoved(ctx context.Context, kind string, moves []FileMove)
	VideosRemoved(ctx context.Context, kind string, ids []string)
	// SubtitleProfileChanged follows a changed subtitle language selection of the titles owning these videos.
	SubtitleProfileChanged(ctx context.Context, kind string, ids []string)
}

// NoSubtitles is the subtitle selection that turns subtitles off for a title.
const NoSubtitles = "none"

// SetLibraryObserver must be called before Start.
func (s *Service) SetLibraryObserver(observer LibraryObserver) {
	s.observer = observer
}

type Release struct {
	indexer.Release
	Decision quality.Decision `json:"decision"`
	// Overridable is false when Grab refuses the release even with override.
	Overridable bool `json:"overridable"`
}
type Candidate struct {
	library.Candidate
	MatchedMovieID string `json:"matchedMovieId,omitempty"`
	InLibrary      bool   `json:"inLibrary,omitempty"`
	Error          string `json:"error,omitempty"`
}

func (s *Service) Get(ctx context.Context, id string) (Movie, error) {
	movie, err := s.Store.Get(ctx, id)
	if err != nil {
		return Movie{}, err
	}
	return s.decorated(ctx, movie)
}
