package arrapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/requests"
)

// seerrFake serves canned answers for the HolyArrs routes the adapter calls and
// records each call as "METHOD /path?query body".
type seerrFake struct {
	mu      sync.Mutex
	answers map[string]string // "GET /api/v1/asks" (path only) → body
	codes   map[string]int
	headers map[string]string // route → a Retry-After to send
	calls   []string
	scopes  []string    // the caller's scopes as the last inner route saw them
	got     http.Header // the headers of the last Seerr answer
}

func (f *seerrFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	who, _ := webserver.From(r.Context())
	f.scopes = who.Scopes
	f.calls = append(f.calls, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(b)))
	key := r.Method + " " + r.URL.Path
	code := f.codes[key]
	if code == 0 {
		code = http.StatusOK
	}
	if ra := f.headers[key]; ra != "" {
		w.Header().Set("Retry-After", ra)
	}
	w.WriteHeader(code)
	_, _ = io.WriteString(w, f.answers[key])
}

func seerrServe(t *testing.T, f *seerrFake, method, target, body string) (int, map[string]any) {
	t.Helper()
	rt := webserver.NewRouter()
	(&Handlers{Deps: Deps{Inner: func() http.Handler { return f }, Options: func(_ *http.Request, kind string) (requests.RequestOptions, error) {
		return requests.RequestOptions{Standard: "standard", Auto: kind == "movie"}, nil
	}}}).Routes(rt)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	// as a person's own API key reaches it: a key with the write scope only
	req = req.WithContext(webserver.ContextWith(req.Context(), webserver.Caller{UserID: 3, Name: "ana", Via: "api_key", Perms: []webserver.Perm{webserver.PermAsk, webserver.PermAutoApprove}, Scopes: []string{webserver.ScopeWrite}}))
	rt.Mux().ServeHTTP(rec, req)
	f.got = rec.Header()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: not JSON: %q", method, target, rec.Body.String())
	}
	return rec.Code, out
}

func TestSearchMarksWhatHolyArrsHas(t *testing.T) {
	f := &seerrFake{answers: map[string]string{
		"GET /api/v1/titles/lookup": `{"movies":[
			{"name":"Dune","year":2021,"ids":{"tmdb":"438631"},"poster":"https://image.tmdb.org/t/p/w500/v1t.jpg","ask":{"state":"asked"},"votes":900},
			{"name":"Dune: Part Two","year":2024,"ids":{"tmdb":"693134"},"votes":100,"ask":{"id":3,"state":"approved"}},
			{"name":"No TMDB","ids":{"imdb":"tt1"}}]}`,
		"GET /api/v1/shows/lookup": `{"shows":[{"name":"Dune: Prophecy","year":2024,"ids":{"tmdb":"90228"},"votes":500,"seasons":[{"number":0,"name":"Specials"},{"number":1,"name":"Season 1"}]}]}`,
	}}
	code, out := seerrServe(t, f, "GET", "/seerr/api/v1/search?query=dune&page=1", "")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	rs := out["results"].([]any)
	if len(rs) != 3 || out["totalResults"].(float64) != 3 {
		t.Fatalf("want 3 results (the one with no TMDB id left out), got %v", rs)
	}
	// The most voted first, shows among movies.
	dune, show, two := rs[0].(map[string]any), rs[1].(map[string]any), rs[2].(map[string]any)
	if dune["title"] != "Dune" || dune["mediaType"] != "movie" || dune["id"].(float64) != 438631 || dune["posterPath"] != "/v1t.jpg" {
		t.Errorf("movie: %v", dune)
	}
	states := func(m map[string]any) [2]float64 {
		mi, _ := m["mediaInfo"].(map[string]any)
		s, _ := mi["status"].(float64)
		s4, _ := mi["status4k"].(float64)
		return [2]float64{s, s4}
	}
	if got := states(dune); got != [2]float64{mediaPending, mediaUnknown} {
		t.Errorf("a pending movie: %v", got)
	}
	if got := states(two); got != [2]float64{mediaProcessing, mediaUnknown} {
		t.Errorf("an approved movie: %v", got)
	}
	if got := states(show); show["name"] != "Dune: Prophecy" || show["mediaType"] != "tv" || got != [2]float64{} {
		t.Errorf("a new show: %v %v", got, show)
	}
	if show["numberOfSeasons"].(float64) != 1 || len(show["seasons"].([]any)) != 2 {
		t.Errorf("specials are listed, not counted: %v", show)
	}
	slices.Sort(f.calls)
	if strings.Join(f.calls, "|") != "GET /api/v1/shows/lookup?source=tmdb&term=dune|GET /api/v1/titles/lookup?term=dune" {
		t.Errorf("lookups: %v", f.calls)
	}
}

func TestRequestBecomesAnAsk(t *testing.T) {
	askAnswer := `{"ask":{"id":9,"kind":"show","tmdb_id":"95396","seasons":[1,2],"state":"approved","title_id":123,"asked_by":{"id":2,"name":"ana","display_name":"Ana B."},"asked_at":"2026-12-07T09:00:00Z"}}`
	for _, c := range []struct {
		body, want string
	}{
		{`{"mediaType":"movie","mediaId":438631}`, `{"quality":"standard","four_k":false,"id":"tmdb:438631"}`},
		{`{"mediaType":"tv","mediaId":95396,"seasons":"all"}`, `{"quality":"standard","four_k":false,"id":"tmdb:95396","kind":"show"}`},
		{`{"mediaType":"tv","mediaId":95396,"seasons":[1,2],"is4k":true}`, `{"four_k":true,"id":"tmdb:95396","kind":"show","seasons":[1,2]}`},
	} {
		f := &seerrFake{answers: map[string]string{"POST /api/v1/asks": askAnswer}, codes: map[string]int{"POST /api/v1/asks": 201}}
		code, out := seerrServe(t, f, "POST", "/seerr/api/v1/request", c.body)
		if code != 201 || len(f.calls) != 1 || f.calls[0] != "POST /api/v1/asks "+c.want {
			t.Fatalf("%s: code %d, calls %q", c.body, code, f.calls)
		}
		if strings.Join(f.scopes, ",") != webserver.ScopeWrite {
			t.Errorf("the ask ran with scopes %v, want the key's own (write), never more", f.scopes)
		}
		if out["id"].(float64) != 9 || out["status"].(float64) != 2 || out["type"] != "tv" || len(out["seasons"].([]any)) != 2 {
			t.Errorf("request: %v", out)
		}
		if by := out["requestedBy"].(map[string]any); by["displayName"] != "Ana B." || by["username"] != "ana" || by["permissions"] != nil {
			t.Errorf("requested by: %v", by)
		}
	}
	// Asking for what someone already asked for joins their ask: 200, not 201.
	f := &seerrFake{answers: map[string]string{"POST /api/v1/asks": askAnswer}}
	if code, _ := seerrServe(t, f, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":438631}`); code != 200 {
		t.Errorf("joined: %d", code)
	}
	for _, bad := range []string{`{"mediaType":"music","mediaId":1}`, `{"mediaType":"movie"}`, `{"mediaType":"tv","mediaId":1,"seasons":"some"}`, `nope`} {
		f := &seerrFake{}
		if code, _ := seerrServe(t, f, "POST", "/seerr/api/v1/request", bad); code != 400 || len(f.calls) != 0 {
			t.Errorf("%s: code %d, calls %v", bad, code, f.calls)
		}
	}
}

func TestRefusalKeepsHolyArrsWords(t *testing.T) {
	f := &seerrFake{answers: map[string]string{"POST /api/v1/asks": `{"error":"you may not ask for titles"}`}, codes: map[string]int{"POST /api/v1/asks": 403}}
	code, out := seerrServe(t, f, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":1}`)
	if code != 403 || out["message"] != "you may not ask for titles" {
		t.Errorf("code %d, %v", code, out)
	}
	f = &seerrFake{answers: map[string]string{"POST /api/v1/asks": `{"error":"weekly limit reached"}`}, codes: map[string]int{"POST /api/v1/asks": 429}, headers: map[string]string{"POST /api/v1/asks": "3600"}}
	if code, _ := seerrServe(t, f, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":1}`); code != 429 || f.got.Get("Retry-After") != "3600" {
		t.Errorf("weekly limit: %d, Retry-After %q", code, f.got.Get("Retry-After"))
	}
}

func TestListRequestsPagesAndFilters(t *testing.T) {
	for _, skip := range []string{"9223372036854775807", "9223372036854775808"} {
		if code, _ := seerrServe(t, &seerrFake{}, "GET", "/seerr/api/v1/request?take=1&skip="+skip, ""); code != 400 {
			t.Fatalf("skip %s: %d", skip, code)
		}
	}
	f := &seerrFake{answers: map[string]string{"GET /api/v1/asks": `{"total":45,"asks":[
		{"id":1,"kind":"movie","tmdb_id":"438631","state":"asked","asked_by":{"id":1,"name":"owner"},"asked_at":"2026-12-07T09:00:00Z"}]}`}}
	code, out := seerrServe(t, f, "GET", "/seerr/api/v1/request?take=20&skip=20&filter=pending&sort=added", "")
	if code != 200 || f.calls[0] != "GET /api/v1/asks?kind=movie%2Cshow&limit=20&offset=20" {
		t.Fatalf("code %d, calls %v", code, f.calls)
	}
	if rs := out["results"].([]any); len(rs) != 1 || rs[0].(map[string]any)["status"].(float64) != 1 {
		t.Errorf("results: %v", rs)
	}
	pi := out["pageInfo"].(map[string]any)
	if pi["pages"].(float64) != 3 || pi["page"].(float64) != 2 || pi["results"].(float64) != 45 {
		t.Errorf("pageInfo: %v", pi)
	}

	f.calls = nil
	seerrServe(t, f, "GET", "/seerr/api/v1/request?mediaType=tv", "")
	if len(f.calls) != 1 || f.calls[0] != "GET /api/v1/asks?kind=show&limit=10&offset=0" {
		t.Fatal(f.calls)
	}
	for _, c := range []struct {
		filter, state string
		adding, want  bool
	}{
		{"failed", "approved", false, true}, {"processing", "approved", false, false}, {"processing", "approved", true, true}, {"unavailable", "asked", false, true}, {"unavailable", "approved", true, true}, {"completed", "available", false, true}, {"pending", "available", false, false}, {"declined", "turned_down", false, true},
	} {
		v := requests.View{Kind: "movie", TMDBID: "7", State: c.state, Adding: c.adding, AskedBy: requests.Who{ID: 5}}
		if listFilter(c.filter, 5)(v) != c.want || listFilter(c.filter, 6)(v) {
			t.Errorf("filter %+v", c)
		}
	}
}

// A movie or show by its TMDB id: the lookup by that id, 404 when unknown.
func TestMovieAndShowByID(t *testing.T) {
	f := &seerrFake{answers: map[string]string{
		"GET /api/v1/titles/lookup": `{"movies":[{"name":"Dune","ids":{"tmdb":"438631"}}]}`,
		"GET /api/v1/shows/lookup":  `{"shows":[]}`,
	}}
	if code, out := seerrServe(t, f, "GET", "/seerr/api/v1/movie/+438631", ""); code != 200 || out["title"] != "Dune" {
		t.Errorf("movie: %d %v", code, out)
	}
	if code, _ := seerrServe(t, f, "GET", "/seerr/api/v1/tv/95396", ""); code != 404 {
		t.Errorf("an unknown show: %d", code)
	}
	want := "GET /api/v1/titles/lookup?term=tmdb:438631|GET /api/v1/shows/lookup?source=tmdb&term=tmdb:95396"
	if got := strings.Join(f.calls, "|"); got != want {
		t.Errorf("lookups %q, want %q", got, want)
	}
}

// A half that fails (its part off, its source down) is left empty; the
// other half still answers. Both failing fails the search.
func TestSearchSkipsAHalfThatFails(t *testing.T) {
	f := &seerrFake{
		answers: map[string]string{"GET /api/v1/titles/lookup": `{"movies":[{"name":"Dune","ids":{"tmdb":"438631"}}]}`, "GET /api/v1/shows/lookup": `{"error":"this part is off"}`},
		codes:   map[string]int{"GET /api/v1/shows/lookup": 409},
	}
	code, out := seerrServe(t, f, "GET", "/seerr/api/v1/search?query=dune", "")
	if code != 200 || out["totalResults"].(float64) != 1 {
		t.Fatalf("code %d, %v", code, out)
	}
	f.codes["GET /api/v1/titles/lookup"] = 503
	if code, _ := seerrServe(t, f, "GET", "/seerr/api/v1/search?query=dune", ""); code != 503 {
		t.Errorf("both halves failing: %d", code)
	}
}

func TestMeAndConnectRoutes(t *testing.T) {
	f := &seerrFake{}
	_, me := seerrServe(t, f, "GET", "/seerr/api/v1/auth/me", "")
	if me["id"].(float64) != 3 || me["displayName"] != "ana" || int(me["permissions"].(float64)) != seerrRequest|autoMovies {
		t.Errorf("me: %v", me)
	}
	if _, st := seerrServe(t, f, "GET", "/seerr/api/v1/status", ""); st["version"] != SeerrVersion {
		t.Errorf("status: %v", st)
	}
	if _, ps := seerrServe(t, f, "GET", "/seerr/api/v1/settings/public", ""); ps["initialized"] != true || ps["localLogin"] != false {
		t.Errorf("public settings: %v", ps)
	}
	if code, _ := seerrServe(t, f, "GET", "/seerr/api/v1/movie/abc", ""); code != 404 {
		t.Errorf("a bad id: %d", code)
	}
}

// One request by number: a movie or show answers, a music ask is 404 as
// the list leaves it out.
func TestGetRequestLeavesMusicOut(t *testing.T) {
	for kind, want := range map[string]int{"movie": 200, "show": 200, "artist": 404} {
		f := &seerrFake{answers: map[string]string{"GET /api/v1/asks/7": `{"id":7,"kind":"` + kind + `","tmdb_id":"438631","state":"asked","asked_by":{"id":1,"name":"owner"},"asked_at":"2026-12-07T09:00:00Z"}`}}
		if code, out := seerrServe(t, f, "GET", "/seerr/api/v1/request/7", ""); code != want {
			t.Errorf("%s: %d %v", kind, code, out)
		}
	}
}

func TestSeerrInvalidSeasons(t *testing.T) {
	for _, raw := range []string{"[]", "null", "[null]", "[-1]", "false", "[1.2]", "[1]}{}"} {
		f := &seerrFake{}
		code, _ := seerrServe(t, f, "POST", "/seerr/api/v1/request", `{"mediaType":"tv","mediaId":1,"seasons":`+raw+"}")
		if code != 400 || len(f.calls) != 0 {
			t.Errorf("%s: %d %v", raw, code, f.calls)
		}
	}
}
func TestSeerrScopeAndApproval(t *testing.T) {
	c := webserver.Caller{Via: "api_key", Scopes: []string{"read"}, Role: "owner"}
	if permissions(c, requests.RequestOptions{Standard: "standard"}, requests.RequestOptions{})&(seerrRequest|seerrRequest4K|2) != 0 {
		t.Fatal("read key advertises writes")
	}
	c.Role = "member"
	c.Scopes = []string{"read", "write"}
	c.Perms = []webserver.Perm{webserver.PermAsk, webserver.PermAskFourK, webserver.PermAutoApproveShows, webserver.PermAutoApproveFourK}
	if got := permissions(c, requests.RequestOptions{Standard: "standard", FourK: true}, requests.RequestOptions{Standard: "standard", FourK: true, Auto: true, AutoFourK: true}); got != seerrRequest|seerrRequest4K|autoShows|autoShows4K {
		t.Fatal(got)
	}
}
func TestSeerrAvailability(t *testing.T) {
	for _, fourK := range []bool{false, true} {
		got := request(requests.View{Kind: "movie", TMDBID: "123", State: "available", FourK: fourK}, requests.Copies{}, seerrUser{})
		if got.Status != requestCompleted || got.Media.Status != mediaUnknown || got.Media.Status4K != mediaUnknown {
			t.Fatalf("removed title: %+v", got)
		}
	}
	for _, fourK := range []bool{false, true} {
		c := requests.Copies{}
		other := &c.FourK
		if fourK {
			other = &c.Plain
		}
		other.Ready = true
		got := request(requests.View{Kind: "movie", TMDBID: "123", State: "asked", FourK: fourK}, c, seerrUser{})
		primary, secondary := got.Media.Status, got.Media.Status4K
		if fourK {
			primary, secondary = secondary, primary
		}
		if got.Status != requestPending || primary != mediaPending || secondary != mediaAvailable {
			t.Fatalf("other copy lost: %+v", got)
		}
	}
	for _, c := range []struct {
		copy requests.CopyStatus
		want int
	}{
		{requests.CopyStatus{Configured: true}, mediaProcessing}, {requests.CopyStatus{Ready: true}, mediaAvailable}, {requests.CopyStatus{Ready: true, Partial: true}, mediaPartial},
	} {
		if mediaState(c.copy) != c.want {
			t.Fatal(c)
		}
	}
	f := &seerrFake{answers: map[string]string{"GET /api/v1/shows/lookup": `{"shows":[{"ids":{"tmdb":"1"},"seasons":[{"number":1,"episode_count":12}]}]}`}}
	_, out := seerrServe(t, f, "GET", "/seerr/api/v1/tv/1", "")
	if out["seasons"].([]any)[0].(map[string]any)["episodeCount"] != float64(12) {
		t.Fatal(out)
	}
}

func TestSeerrConcurrentSearch(t *testing.T) {
	started := make(chan string, 2)
	release := make(chan struct{})
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- r.URL.Path
		<-release
		if r.URL.Path == "/api/v1/shows/lookup" {
			panic("source unavailable")
		}
		webserver.WriteJSON(w, 200, requests.MovieResults{Movies: []requests.MovieLookup{}})
	})
	h := Seerr(Deps{Inner: func() http.Handler { return inner }})
	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/seerr/api/v1/search?query=test", nil))
		done <- rec.Code
	}()
	for range 2 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("lookups did not run concurrently")
		}
	}
	close(release)
	select {
	case st := <-done:
		if st != 200 {
			t.Fatal(st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("search did not return")
	}
}

func TestSeerrUnlinkedAndDevice(t *testing.T) {
	for _, id := range []string{"", "0", "tvdb:42", "-1"} {
		if listFilter("all", 0)(requests.View{Kind: "show", TMDBID: id}) {
			t.Errorf("listed %q", id)
		}
		f := &seerrFake{answers: map[string]string{"GET /api/v1/asks/3": `{"kind":"show","tmdb_id":"` + id + `"}`}}
		if st, _ := seerrServe(t, f, "GET", "/seerr/api/v1/request/3", ""); st != 404 {
			t.Errorf("%q: %d", id, st)
		}
	}
	c := webserver.Caller{Via: "api_key", Scopes: []string{webserver.ScopeApp}, Perms: []webserver.Perm{webserver.PermAsk}}
	movie := requests.RequestOptions{Standard: "standard", FourK: true}
	if got := permissions(c, movie, requests.RequestOptions{}); got != 262144|2048 {
		t.Fatalf("app movie permission %d", got)
	}
}

func TestSeerrJoinTVDBOnly(t *testing.T) {
	f := &seerrFake{answers: map[string]string{"POST /api/v1/asks": `{"ask":{"id":7,"kind":"show","state":"asked","ref":"tvdb:42"}}`}}
	code, out := seerrServe(t, f, "POST", "/seerr/api/v1/request", `{"mediaType":"tv","mediaId":900,"seasons":[1]}`)
	if code != 200 || out["media"].(map[string]any)["tmdbId"] != float64(900) {
		t.Fatalf("%d: %v", code, out)
	}
}

func TestSeerrSummarySelection(t *testing.T) {
	older := time.Unix(1, 0)
	newer := time.Unix(2, 0)
	changed := time.Unix(3, 0)
	views := []requests.View{
		{ID: 1, Kind: "movie", TMDBID: "1", State: "asked", AskedAt: older, DecidedAt: &changed},
		{ID: 2, Kind: "movie", TMDBID: "2", State: "available", AskedAt: newer},
		{ID: 3, Kind: "movie", TMDBID: "3", State: "asked", QualityExtra: true},
		{ID: 4, Kind: "show", TMDBID: "4", State: "available", QualityExtra: true, FourK: true, AskedAt: older},
	}
	for _, tc := range []struct {
		filter, sort string
		want         []int64
	}{
		{"", "added", []int64{2, 4, 1}},
		{"", "modified", []int64{1, 2, 4}},
		{"available", "added", []int64{4}},
		{"unavailable", "added", []int64{2, 1}},
		{"completed", "added", []int64{2, 4}},
	} {
		s := requestSelection{filter: tc.filter, sort: tc.sort, copies: map[requests.CopyLookup]requests.Copies{views[3].CopyLookup(): {FourK: requests.CopyStatus{Ready: true}}, views[1].CopyLookup(): {FourK: requests.CopyStatus{Ready: true}}}}
		got, err := s.selectViews(t.Context(), &seerr{}, slices.Clone(views))
		var ids []int64
		for _, v := range got {
			ids = append(ids, v.ID)
		}
		if err != nil || !slices.Equal(ids, tc.want) {
			t.Errorf("%s %s got %v, want %v: %v", tc.filter, tc.sort, ids, tc.want, err)
		}
	}
}

func TestSeerrSeasonLookupsShareCopies(t *testing.T) {
	var selection requestSelection
	views := []requests.View{{ID: 1, Kind: "show", TMDBID: "12", Seasons: []int{1}}, {ID: 2, Kind: "show", TMDBID: "12", Seasons: []int{2}}, {ID: 3, Kind: "movie", TMDBID: "12"}}
	if err := selection.load(t.Context(), &seerr{}, views); err != nil || len(selection.copies) != 2 {
		t.Fatalf("copies: %v %v", selection.copies, err)
	}
}
