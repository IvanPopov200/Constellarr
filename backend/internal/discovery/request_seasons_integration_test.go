package discovery_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/IvanPopov200/Constellarr/backend/internal/discovery"
	"github.com/IvanPopov200/Constellarr/backend/internal/movies"
)

func TestSeasonRequestsApproveDeclineAndFulfil(t *testing.T) {
	ctx := context.Background()
	fixture := newOMDbFixture(t)
	serveTMDB(t, fixture)
	env := newEnvironment(t, envOptions{withActor: true, metadata: fixture})
	approver := callOptions{user: testApprover, canApprove: true, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionLibraryWrite}}
	requester := callOptions{user: testUserA, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionRequestsWrite}}
	ask := func(caller callOptions, body string) discovery.Request {
		t.Helper()
		status, raw := env.call(t, http.MethodPost, "/api/v1/requests", body, caller)
		if status != http.StatusCreated && status != http.StatusOK {
			t.Fatalf("POST requests %s: status %d, body %s", body, status, raw)
		}
		return decode[discovery.Request](t, raw)
	}
	detail := func(id string) discovery.Request {
		t.Helper()
		_, raw := env.call(t, http.MethodGet, "/api/v1/requests/"+url.PathEscape(id), "", approver)
		return decode[discovery.Detail](t, raw).Request
	}

	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests", `{"mediaType":"movie","providerId":"tt0133093","title":"The Matrix","seasons":[1]}`, requester); status != http.StatusBadRequest {
		t.Fatalf("movie request with seasons: status %d, body %s; want 400", status, raw)
	}
	series := ask(requester, `{"mediaType":"tv","providerId":"tt2234567","title":"Synthetic Series","year":2026,"seasons":[2]}`)
	// Asking again for more seasons widens the open request instead of failing as a duplicate.
	if again := ask(requester, `{"mediaType":"tv","providerId":"tt2234567","title":"Synthetic Series","year":2026,"seasons":[3,2]}`); again.ID != series.ID || !slices.Equal(again.Seasons, []int{2, 3}) {
		t.Fatalf("second season request = %+v; want request %s with seasons 2 and 3", again, series.ID)
	}

	// Approving with a manual search adds the series monitoring only the requested seasons, without automatic downloads.
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(series.ID)+"/approve", `{"monitorMode":"all","search":"manual"}`, approver); status != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", status, raw)
	}
	approved := detail(series.ID)
	added, err := env.tv.Get(ctx, approved.LibraryID)
	if err != nil || approved.Status != discovery.StatusApproved || approved.DecidedBy != testApprover || !slices.Equal(added.MonitoredSeasons, []int{2, 3}) || *added.AutoDownload {
		t.Fatalf("approved request %+v, series %+v, err %v; want seasons 2 and 3 monitored without automatic downloads", approved, added, err)
	}
	if _, err := env.tv.Refresh(ctx, added.ID); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if added, err = env.tv.Get(ctx, added.ID); err != nil {
		t.Fatalf("Get: %v", err)
	}
	seen := map[int]bool{}
	for _, episode := range added.Episodes {
		seen[episode.Season] = true
		if episode.Monitored != (episode.Season == 2 || episode.Season == 3) {
			t.Fatalf("episode S%dE%d monitored %v; want only requested seasons monitored", episode.Season, episode.Number, episode.Monitored)
		}
	}
	if !seen[1] || !seen[2] {
		t.Fatalf("episodes = %+v; want seasons 1 and 2 loaded", added.Episodes)
	}
	// A season the approved request does not cover sends it back for review with the wider list.
	if reopened := ask(requester, `{"mediaType":"tv","providerId":"tt2234567","title":"Synthetic Series","year":2026,"seasons":[1]}`); reopened.ID != series.ID || reopened.Status != discovery.StatusPending || !slices.Equal(reopened.Seasons, []int{1, 2, 3}) {
		t.Fatalf("request for another season = %+v; want the same request pending for seasons 1 to 3", reopened)
	}
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(series.ID)+"/approve", `{"monitorMode":"all"}`, approver); status != http.StatusOK {
		t.Fatalf("approve again: status %d, body %s", status, raw)
	}
	if added, err = env.tv.Get(ctx, added.ID); err != nil || !slices.Equal(added.MonitoredSeasons, []int{1, 2, 3}) {
		t.Fatalf("series after the second approval = %+v, %v; want seasons 1 to 3", added, err)
	}

	// Declining records the reason for the requester.
	other := callOptions{user: testUserB, perms: []string{discovery.PermissionLibraryRead, discovery.PermissionRequestsWrite}}
	declined := ask(other, `{"mediaType":"movie","providerId":"tt0133093","title":"The Matrix","year":1999}`)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/requests/"+url.PathEscape(declined.ID)+"/reject", `{"reason":"Not this one"}`, approver); status != http.StatusOK {
		t.Fatalf("reject: status %d, body %s", status, raw)
	}
	if rejected := detail(declined.ID); rejected.Status != discovery.StatusRejected || rejected.DecisionNote != "Not this one" || rejected.DecidedBy != testApprover {
		t.Fatalf("declined request = %+v", rejected)
	}
	// The requester sees the decision and its reason on the title page.
	status, raw := env.call(t, http.MethodGet, "/api/v1/explore/title?type=movie&tmdb=603", "", other)
	if card := decode[discovery.TitleView](t, raw).Card; status != http.StatusOK || card.RequestStatus != discovery.StatusRejected || card.RequestNote != "Not this one" {
		t.Fatalf("declined title card: status %d, card %+v", status, card)
	}

	// Adding a requested title from Explore fulfils the open request and credits the adder.
	wanted := ask(requester, `{"mediaType":"movie","providerId":"tt0133093","title":"The Matrix","year":1999}`)
	if status, raw := env.call(t, http.MethodPost, "/api/v1/explore", `{"mediaType":"movie","tmdbId":603,"action":"add","search":"manual"}`, approver); status != http.StatusOK {
		t.Fatalf("explore add: status %d, body %s", status, raw)
	}
	if fulfilled := detail(wanted.ID); fulfilled.Status != discovery.StatusApproved || fulfilled.DecidedBy != testApprover || fulfilled.LibraryID == "" {
		t.Fatalf("request after an Explore add = %+v; want it approved by the adder", fulfilled)
	}

	// A title added through the library's own add dialog fulfils the request on the next pass.
	lookup := ask(requester, `{"mediaType":"movie","providerId":"tt1234567","title":"Synthetic Lookup","year":2026}`)
	movie, err := env.movies.Add(ctx, movies.AddInput{IMDbID: "tt1234567", Monitored: true})
	if err != nil {
		t.Fatalf("movies.Add: %v", err)
	}
	if _, err := env.service.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if fulfilled := detail(lookup.ID); fulfilled.Status != discovery.StatusApproved || fulfilled.LibraryID != movie.ID {
		t.Fatalf("request after a library add = %+v; want it approved and linked to %s", fulfilled, movie.ID)
	}
}
