package discovery_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/events"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
	"github.com/IvanPopov200/Constellarr/backend/internal/tv"
)

func TestRequestDecisionsCreditWhoFulfilledThem(t *testing.T) {
	ctx := context.Background()
	fixture := newOMDbFixture(t)
	serveTMDB(t, fixture)
	env := newEnvironment(t, envOptions{withActor: true, metadata: fixture})
	approver := callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionLibraryWrite}}
	other := callOptions{user: testUserB, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionRequestsWrite}}
	detail := func(id string) discovery.Detail {
		t.Helper()
		_, raw := env.call(t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(id), "", approver)
		return decode[discovery.Detail](t, raw)
	}

	// Declining records the reason, which the requester sees on the title page.
	declined := addMovieRequest(t, env, "user-c", "tt0133093", "The Matrix", 1999)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(declined.ID)+"/reject", `{"reason":"Not this one"}`, approver); status != http.StatusOK {
		t.Fatalf("reject: status %d, body %s", status, raw)
	}
	if got := detail(declined.ID).Request; got.Status != discovery.StatusRejected || got.DecisionNote != "Not this one" || got.DecidedBy != testApprover {
		t.Fatalf("declined request = %+v", got)
	}
	status, raw := env.call(t, http.MethodGet, "/api/v1/explore/title?type=movie&tmdb=603", "", callOptions{user: "user-c", perms: []string{discovery.PermissionLibraryRead}})
	if card := decode[discovery.TitleView](t, raw).Card; status != http.StatusOK || card.RequestStatus != discovery.StatusRejected || card.RequestNote != "Not this one" {
		t.Fatalf("declined title card: status %d, card %+v", status, card)
	}

	// Approving one request adds the title for everyone still asking, credited to the approver; the declined request stays declined.
	first := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	second := addMovieRequest(t, env, testUserB, "tt0133093", "The Matrix", 1999)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(first.ID)+"/approve", `{"search":"manual"}`, approver); status != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", status, raw)
	}
	for _, id := range []string{first.ID, second.ID} {
		if got := detail(id).Request; got.Status != discovery.StatusApproved || got.DecidedBy != testApprover || got.LibraryID == "" {
			t.Fatalf("request %s after approval = %+v; want approved by the approver", id, got)
		}
	}
	if got := detail(declined.ID).Request; got.Status != discovery.StatusRejected {
		t.Fatalf("declined request after the title was approved = %+v; want it to stay declined", got)
	}

	// A title added outside Requests fulfils open requests on the next pass without naming an approver,
	// and leaves the declined one declined.
	refused := addMovieRequest(t, env, testUserA, "tt1234567", "Synthetic Lookup", 2026)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(refused.ID)+"/reject", `{"reason":"Later"}`, approver); status != http.StatusOK {
		t.Fatalf("reject: status %d, body %s", status, raw)
	}
	open := addMovieRequest(t, env, testUserB, "tt1234567", "Synthetic Lookup", 2026)
	movie, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt1234567", Monitored: true})
	if err != nil {
		t.Fatalf("movies.Add: %v", err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got := detail(open.ID); got.Request.Status != discovery.StatusApproved || got.Request.DecidedBy != "" || got.Request.LibraryID != movie.ID || !hasEvent(got, "library-added") {
		t.Fatalf("request after a library add = %+v; want approved by the library", got)
	}
	if got := detail(refused.ID).Request; got.Status != discovery.StatusRejected {
		t.Fatalf("declined request after a library add = %+v; want it to stay declined", got)
	}

	// An unmonitored add from Explore does not fulfil a request; a monitored one does, credited to the adder.
	series := addRequest(t, env, other, `{"mediaType":"tv","providerId":"tt2234567","title":"Synthetic Series","year":2026}`)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add","monitored":false,"search":"manual"}`, approver); status != http.StatusOK {
		t.Fatalf("unmonitored explore add: status %d, body %s", status, raw)
	}
	if got := detail(series.ID).Request; got.Status != discovery.StatusPending {
		t.Fatalf("request after an unmonitored add = %+v; want it still pending", got)
	}
	if status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"tv","tmdbId":1399,"action":"add","monitorMode":"all","search":"manual"}`, approver); status != http.StatusOK {
		t.Fatalf("explore add: status %d, body %s", status, raw)
	}
	if got := detail(series.ID).Request; got.Status != discovery.StatusApproved || got.DecidedBy != testApprover {
		t.Fatalf("request after an Explore add = %+v; want it approved by the adder", got)
	}
}

// A series request is available only when every aired regular-season episode has a file, monitored or not.
func TestSeriesRequestAvailableOnlyWhenEveryAiredEpisodeHasAFile(t *testing.T) {
	ctx := context.Background()
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	request := addRequest(t, env, callOptions{user: testUserA}, `{"mediaType":"tv","providerId":"tt2234567","title":"Synthetic Series","year":2026}`)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(request.ID)+"/approve", `{"search":"manual"}`, callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryWrite}}); status != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", status, raw)
	}
	_, raw := env.call(t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(request.ID), "", callOptions{user: testApprover, canApprove: true})
	seriesID := decode[discovery.Detail](t, raw).Request.LibraryID
	for range 5 {
		if _, err := env.tv.Refresh(ctx, seriesID); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
	}
	if _, err := env.tv.AddEpisode(ctx, seriesID, tv.Episode{Season: 1, Number: 2, Title: "Synthetic Second", AirDate: "2026-01-08"}); err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	series, err := env.tv.Get(ctx, seriesID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	today := time.Now().UTC().Format(time.DateOnly)
	aired := series.Episodes[:0]
	for _, episode := range series.Episodes {
		if episode.Season > 0 && episode.AirDate != "" && episode.AirDate <= today {
			aired = append(aired, episode)
		}
	}
	if len(aired) < 2 {
		t.Fatalf("episodes = %+v; want at least two aired regular episodes", series.Episodes)
	}
	cfg, err := env.tv.Config(ctx)
	if err != nil {
		t.Fatalf("tv config: %v", err)
	}
	root := t.TempDir()
	cfg.RootFolders = append(cfg.RootFolders, movies.RootFolder{ID: "tv-files", Path: root})
	if _, err := env.tv.SetConfig(ctx, cfg); err != nil {
		t.Fatalf("add root folder: %v", err)
	}
	file := func(index int) {
		t.Helper()
		episode := aired[index]
		path := fmt.Sprintf("Synthetic Series - S01E%02d.mkv", episode.Number)
		if err := os.WriteFile(filepath.Join(root, path), []byte("synthetic video"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := env.tv.Store.PatchEpisode(ctx, episode.ID, map[string]any{"files": []movies.File{{RootID: "tv-files", Path: path, Size: 15}}}); err != nil {
			t.Fatalf("PatchEpisode: %v", err)
		}
	}
	state := func() discovery.Request {
		t.Helper()
		if _, err := env.service.Sync(ctx); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		_, raw := env.call(t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(request.ID), "", callOptions{user: testApprover, canApprove: true})
		return decode[discovery.Detail](t, raw).Request
	}

	// One file with the other aired episodes unmonitored and missing is not the whole series.
	file(0)
	for _, episode := range aired[1:] {
		if _, err := env.tv.Store.PatchEpisode(ctx, episode.ID, map[string]any{"monitored": false}); err != nil {
			t.Fatalf("PatchEpisode: %v", err)
		}
	}
	if got := state(); got.Status != discovery.StatusApproved {
		t.Fatalf("request with unmonitored missing episodes = %+v; want it still approved, not available", got)
	}
	for index := range aired {
		file(index)
	}
	// A missing special and an episode that has not aired yet do not count against the series.
	if _, err := env.tv.AddEpisode(ctx, seriesID, tv.Episode{Season: 0, Number: 1, Title: "Missing special", AirDate: "2020-01-01"}); err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	if _, err := env.tv.AddEpisode(ctx, seriesID, tv.Episode{Season: 2, Number: 2, Title: "Not aired", AirDate: "2099-01-01"}); err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	if got := state(); got.Status != discovery.StatusAvailable {
		t.Fatalf("request with every aired episode on disk = %+v; want available", got)
	}

	// A newly aired episode without a file returns the request to approved, keeping its approver and without a notification.
	notified := env.notified.count()
	if _, err := env.tv.AddEpisode(ctx, seriesID, tv.Episode{Season: 2, Number: 1, Title: "Newly aired", AirDate: "2020-01-01"}); err != nil {
		t.Fatalf("AddEpisode: %v", err)
	}
	if got := state(); got.Status != discovery.StatusApproved || got.DecidedBy != testApprover || got.Delivery.Available {
		t.Fatalf("request after a new episode aired = %+v; want approved by the original approver", got)
	}
	if env.notified.count() != notified {
		t.Fatal("a series becoming incomplete notified the requester")
	}

	// Its file arrives: the request is available again without a second notification.
	series, err = env.tv.Get(ctx, seriesID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	for _, episode := range series.Episodes {
		if episode.Title == "Newly aired" {
			path := "Synthetic Series - S02E01.mkv"
			if err := os.WriteFile(filepath.Join(root, path), []byte("synthetic video"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := env.tv.Store.PatchEpisode(ctx, episode.ID, map[string]any{"files": []movies.File{{RootID: "tv-files", Path: path, Size: 15}}}); err != nil {
				t.Fatalf("PatchEpisode: %v", err)
			}
		}
	}
	if got := state(); got.Status != discovery.StatusAvailable || env.notified.count() != notified {
		t.Fatalf("request back to complete = %+v, notifications %d; want available without a new notification", got, env.notified.count()-notified)
	}

	// A failed metadata refresh says nothing about the files on disk, so the request stays available.
	if _, err := env.tv.Store.Patch(ctx, seriesID, map[string]any{"error": "Episode metadata is still loading: the provider is unavailable"}); err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if got := state(); got.Status != discovery.StatusAvailable {
		t.Fatalf("request during a metadata outage = %+v; want it still available", got)
	}
}

// Every change to a request tells event-stream clients, including creating, cancelling, commenting, and a failed approval.
func TestRequestChangesPublishEvents(t *testing.T) {
	fixture := newOMDbFixture(t)
	env := newEnvironment(t, envOptions{withActor: true, metadata: fixture})
	client := events.Subscribe()
	defer client.Close()
	expect := func(step, id string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case event := <-client.Events:
				if item, ok := event.Data.(events.Item); ok && event.Topic == events.Requests && item.ID == id {
					for len(client.Events) > 0 {
						<-client.Events
					}
					return
				}
			case <-deadline:
				t.Fatalf("%s published no requests event for %s", step, id)
			}
		}
	}

	cancelled := addMovieRequest(t, env, testUserA, "tt1234567", "Synthetic Lookup", 2026)
	expect("create", cancelled.ID)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(cancelled.ID)+"/comments", `{"body":"Please"}`, callOptions{user: testUserA}); status != http.StatusCreated {
		t.Fatalf("comment: status %d, body %s", status, raw)
	}
	expect("comment", cancelled.ID)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(cancelled.ID)+"/cancel", `{}`, callOptions{user: testUserA}); status != http.StatusOK {
		t.Fatalf("cancel: status %d, body %s", status, raw)
	}
	expect("cancel", cancelled.ID)

	// A failed approval keeps its stored choices: retrying with other input resumes the same attempt.
	fixture.setHealthy(false)
	failing := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	expect("create", failing.ID)
	approver := callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryWrite}}
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(failing.ID)+"/approve", `{"monitored":false,"note":"First try","search":"manual"}`, approver); status != http.StatusBadGateway {
		t.Fatalf("failing approval: status %d, body %s; want 502", status, raw)
	}
	expect("approval failure", failing.ID)
	fixture.setHealthy(true)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(failing.ID)+"/approve", `{"monitored":true,"note":"","search":"auto"}`, approver); status != http.StatusOK {
		t.Fatalf("retry: status %d, body %s", status, raw)
	}
	_, raw := env.call(t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(failing.ID), "", approver)
	got := decode[discovery.Detail](t, raw).Request
	movie, err := env.movies.Get(context.Background(), got.LibraryID)
	if err != nil || got.Status != discovery.StatusApproved || got.DecisionNote != "First try" || movie.Monitored || movie.AutoDownload {
		t.Fatalf("retried approval = %+v, movie %+v (%v); want the first attempt's unmonitored, manual choices and note", got, movie, err)
	}
}

func addRequest(t *testing.T, env *environment, caller callOptions, body string) discovery.Request {
	t.Helper()
	status, raw := env.call(t, http.MethodPost, "/api/v1/requests", body, caller)
	if status != http.StatusCreated {
		t.Fatalf("POST requests %s: status %d, body %s", body, status, raw)
	}
	return decode[discovery.Request](t, raw)
}

// Approving with a search turns on automatic downloads for a title already catalogued without them.
func TestApprovalWithSearchTurnsOnAutomaticDownloads(t *testing.T) {
	ctx := context.Background()
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	manual := false
	movie, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt0133093", Monitored: true, AutoDownload: &manual})
	if err != nil || movie.AutoDownload {
		t.Fatalf("add manual movie = %+v, %v", movie, err)
	}
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(request.ID)+"/approve", `{"search":"auto"}`, callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryWrite}}); status != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", status, raw)
	}
	if movie, err = env.movies.Get(ctx, movie.ID); err != nil || !movie.AutoDownload {
		t.Fatalf("movie after Add and search = %+v, %v; want automatic downloads on", movie, err)
	}
}

// A background pass never reverts or repeats an approval that an approver's retry is still running.
func TestSyncLeavesARunningApprovalRetryAlone(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	retrying, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "metadata unavailable", http.StatusBadGateway)
			return
		}
		if calls.Load() == 2 {
			close(retrying)
		}
		select {
		case <-finish:
			fmt.Fprint(w, `{"Title":"The Matrix","imdbID":"tt0133093","Year":"1999","Type":"movie","Response":"True"}`)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	env := newEnvironment(t, envOptions{withActor: true, metadata: &omdbFixture{Server: server}})
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	if _, err := env.service.Approve(ctx, testApprover, request.ID, discovery.ApproveInput{Search: "manual"}); err == nil {
		t.Fatal("the first approval succeeded while metadata was down")
	}
	// The stored attempt has reached the cap and is old enough for the background pass to pick up.
	execSQL(t, env, `UPDATE discovery_requests SET delivery = json_set(delivery, '$.attempts', 5) WHERE id = ?1`, request.ID)
	backdate(t, env, request.ID, 5*time.Minute)
	type outcome struct {
		request discovery.Request
		err     error
	}
	retried := make(chan outcome, 1)
	go func() {
		got, err := env.service.Approve(ctx, testApprover, request.ID, discovery.ApproveInput{})
		retried <- outcome{got, err}
	}()
	select {
	case <-retrying:
	case <-ctx.Done():
		t.Fatal("the retry never reached the metadata provider")
	}
	result, err := env.service.Sync(ctx)
	close(finish)
	got := <-retried
	if err != nil || result.Reverted != 0 || result.Approved != 0 {
		t.Fatalf("sync during a retry = %+v, %v; want it to leave the approval alone", result, err)
	}
	if got.err != nil || got.request.Status != discovery.StatusApproved || got.request.LibraryID == "" {
		t.Fatalf("retry = %+v, %v; want approved with its library item", got.request, got.err)
	}
}

// Requests whose titles were added stay found however many unrelated pending requests are older.
func TestOlderPendingRequestsDoNotHideAddedTitles(t *testing.T) {
	ctx := t.Context()
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	for i := range 101 {
		addMovieRequest(t, env, testUserA, fmt.Sprintf("tt%07d", 4000000+i), "Unrelated title", 2024)
	}
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	execSQL(t, env, `UPDATE discovery_requests SET created_at = ?1 WHERE id <> ?2`, time.Now().UTC().Add(-time.Hour), request.ID)
	if _, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt0133093", Monitored: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err := env.service.Detail(ctx, testUserA, discovery.Permissions{}, request.ID)
	if err != nil || detail.Request.Status != discovery.StatusApproved {
		t.Fatalf("request behind 101 older ones = %+v, %v; want approved by the library add", detail.Request, err)
	}
}

// Choosing add and search options takes library.write; a plain approval does not.
func TestApprovalSearchChoiceNeedsLibraryWrite(t *testing.T) {
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	approver := callOptions{user: testApprover, perms: []string{discovery.PermissionRequestsApprove, discovery.PermissionLibraryRead}}
	path := "/api/v1/requests/" + url.PathEscape(request.ID) + "/approve"
	for _, body := range []string{`{"search":"manual"}`, `{"search":"auto"}`, `{"profileId":"any"}`, `{"monitored":false}`} {
		if status, raw := env.call(t, http.MethodPost, path, body, approver); status != http.StatusForbidden {
			t.Fatalf("approve %s without library.write = %d %s; want 403", body, status, raw)
		}
	}
	if status, raw := env.call(t, http.MethodPost, path, `{"note":"Enjoy"}`, approver); status != http.StatusOK || decode[discovery.Request](t, raw).Status != discovery.StatusApproved {
		t.Fatalf("plain approval without library.write = %d %s; want approved", status, raw)
	}
}

// Turning monitoring on for a title already in the library fulfils its pending requests, credited to the library.
func TestMonitoringALibraryTitleFulfilsItsRequest(t *testing.T) {
	ctx := t.Context()
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	movie, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt0133093"})
	if err != nil || movie.Monitored {
		t.Fatalf("add unmonitored movie = %+v, %v", movie, err)
	}
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	addMovieRequest(t, env, testUserA, "tt4000000", "Unrelated title", 2024)
	// A title page finds the caller's request for one title however many newer requests the account has.
	status, raw := env.call(t, http.MethodGet, "/api/v1/requests?type=movie&provider=tt0133093", "", callOptions{user: testUserA})
	if list := decode[discovery.List](t, raw); status != http.StatusOK || len(list.Requests) != 1 || list.Requests[0].ID != request.ID {
		t.Fatalf("requests for one title = %d %s; want only %s", status, raw, request.ID)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if detail, err := env.service.Detail(ctx, testUserA, discovery.Permissions{}, request.ID); err != nil || detail.Request.Status != discovery.StatusPending {
		t.Fatalf("request for an unmonitored library title = %+v, %v; want pending", detail.Request, err)
	}
	if _, err := env.movies.Update(ctx, movie.ID, movies.UpdateInput{Movie: movies.Movie{Monitored: true, Tags: movie.Tags}}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err := env.service.Detail(ctx, testUserA, discovery.Permissions{}, request.ID)
	if err != nil || detail.Request.Status != discovery.StatusApproved || detail.Request.DecidedBy != "" || detail.Request.LibraryID != movie.ID {
		t.Fatalf("request after monitoring was turned on = %+v, %v; want approved by the library", detail.Request, err)
	}
}

// requestEvents counts the stream events about one request that arrive within a short quiet period.
func requestEvents(client *events.Client, id string) int {
	count := 0
	for quiet := time.After(300 * time.Millisecond); ; {
		select {
		case event := <-client.Events:
			if item, ok := event.Data.(events.Item); ok && event.Topic == events.Requests && item.ID == id {
				count++
			}
			continue
		case <-quiet:
		}
		return count
	}
}

// A failed download and a relinked library item each reach the stream exactly once.
func TestDeliveryChangesPublishOneEvent(t *testing.T) {
	ctx := t.Context()
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	approved, err := env.service.Approve(ctx, testApprover, request.ID, discovery.ApproveInput{Search: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	client := events.Subscribe()
	defer client.Close()

	notified := env.notified.count()
	execSQL(t, env, `INSERT INTO downloads (id, release_id, title, nzb) VALUES (?1, ?1, 'The Matrix 1999', '')`, "import-job")
	if err := env.movies.Store.SaveAcquisition(ctx, movies.Acquisition{MovieID: approved.LibraryID, JobID: "import-job", Status: "import-failed", Error: "no video file in the download"}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := requestEvents(client, request.ID); got != 1 || env.notified.count() != notified+1 {
		t.Fatalf("failed download published %d events and %d notifications; want one of each", got, env.notified.count()-notified)
	}

	if err := env.movies.Remove(ctx, approved.LibraryID, false); err != nil {
		t.Fatal(err)
	}
	readded, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt0133093", Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, env, `INSERT INTO downloads (id, release_id, title, nzb) VALUES (?1, ?1, 'The Matrix 1999', '')`, "import-job-2")
	if err := env.movies.Store.SaveAcquisition(ctx, movies.Acquisition{MovieID: readded.ID, JobID: "import-job-2", Status: "import-failed", Error: "no video file in the download"}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err := env.service.Detail(ctx, testUserA, discovery.Permissions{}, request.ID)
	if got := requestEvents(client, request.ID); err != nil || detail.Request.LibraryID != readded.ID || got != 1 {
		t.Fatalf("relink to %s = %+v, %v with %d events; want it linked and published once", readded.ID, detail.Request, err, got)
	}
}

// Fulfilling a request for a monitored title whose download already failed reports that failure once.
func TestLibraryFulfilmentReportsAnExistingFailureOnce(t *testing.T) {
	ctx := t.Context()
	env := newEnvironment(t, envOptions{withActor: true, metadata: newOMDbFixture(t)})
	movie, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt0133093", Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, env, `INSERT INTO downloads (id, release_id, title, nzb) VALUES (?1, ?1, 'The Matrix 1999', '')`, "failed-job")
	if err := env.movies.Store.SaveAcquisition(ctx, movies.Acquisition{MovieID: movie.ID, JobID: "failed-job", Status: "import-failed", Error: "no video file in the download"}); err != nil {
		t.Fatal(err)
	}
	request := addMovieRequest(t, env, testUserA, "tt0133093", "The Matrix", 1999)
	client := events.Subscribe()
	defer client.Close()
	notified := env.notified.count()
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err := env.service.Detail(ctx, testUserA, discovery.Permissions{}, request.ID)
	if got := requestEvents(client, request.ID); err != nil || got != 1 || env.notified.count() != notified+1 {
		t.Fatalf("fulfilment of a failed download published %d events and %d notifications; want one of each", got, env.notified.count()-notified)
	}
	if detail.Request.Status != discovery.StatusApproved || detail.Request.Delivery.Phase != discovery.PhaseFailed {
		t.Fatalf("request = %+v; want approved by the library with the failed delivery", detail.Request)
	}
}
