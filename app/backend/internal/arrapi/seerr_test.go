package arrapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
)

// seerrFake serves canned answers for the HolyArrs routes the adapter calls and
// records each call as "METHOD /path?query body".
type seerrFake struct {
	answers map[string]string // "GET /api/v1/asks" (path only) → body
	codes   map[string]int
	headers map[string]string // route → a Retry-After to send
	calls   []string
	scopes  []string    // the caller's scopes as the last inner route saw them
	got     http.Header // the headers of the last Seerr answer
}

func (f *seerrFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	(&Handlers{Deps: Deps{Inner: func() http.Handler { return f }}}).Routes(rt)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	// as an arr key's maker reaches the side: the compat scope only
	req = req.WithContext(webserver.ContextWith(req.Context(), webserver.Caller{UserID: 1, Scopes: []string{webserver.ScopeCompat}}))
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
			{"name":"Dune","year":2021,"ids":{"tmdb":"438631"},"poster":"https://image.tmdb.org/t/p/w500/v1t.jpg","title_id":7,"has_4k":true,"votes":900},
			{"name":"Dune: Part Two","year":2024,"ids":{"tmdb":"693134"},"votes":100,"ask":{"id":3,"state":"approved"}},
			{"name":"No TMDB","ids":{"imdb":"tt1"}}]}`,
		"GET /api/v1/shows/lookup": `{"shows":[{"name":"Dune: Prophecy","year":2024,"ids":{"tmdb":"90228"},"votes":500,"ask_4k":{"id":4,"state":"asked"},"seasons":[{"number":0,"name":"Specials"},{"number":1,"name":"Season 1"}]}]}`,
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
	if got := states(dune); got != [2]float64{mediaAvailable, mediaAvailable} {
		t.Errorf("a Library movie with a 4K copy: %v", got)
	}
	if got := states(two); got != [2]float64{mediaProcessing, mediaUnknown} {
		t.Errorf("an approved movie: %v", got)
	}
	if got := states(show); show["name"] != "Dune: Prophecy" || show["mediaType"] != "tv" || got != [2]float64{mediaUnknown, mediaPending} {
		t.Errorf("a show asked in 4K: %v %v", got, show)
	}
	if show["numberOfSeasons"].(float64) != 1 || len(show["seasons"].([]any)) != 2 {
		t.Errorf("specials are listed, not counted: %v", show)
	}
	if strings.Join(f.calls, "|") != "GET /api/v1/titles/lookup?term=dune|GET /api/v1/shows/lookup?source=tmdb&term=dune" {
		t.Errorf("lookups: %v", f.calls)
	}
}

func TestRequestBecomesAnAsk(t *testing.T) {
	askAnswer := `{"ask":{"id":9,"kind":"show","tmdb_id":"95396","seasons":[1,2],"state":"approved","asked_by":{"id":2,"name":"ana","display_name":"Ana B."},"asked_at":"2026-12-07T09:00:00Z"}}`
	for _, c := range []struct {
		body, want string
	}{
		{`{"mediaType":"movie","mediaId":438631}`, `{"four_k":false,"id":"tmdb:438631"}`},
		{`{"mediaType":"tv","mediaId":95396,"seasons":"all"}`, `{"four_k":false,"id":"tmdb:95396","kind":"show","seasons":null}`},
		{`{"mediaType":"tv","mediaId":95396,"seasons":[1,2],"is4k":true}`, `{"four_k":true,"id":"tmdb:95396","kind":"show","seasons":[1,2]}`},
	} {
		f := &seerrFake{answers: map[string]string{"POST /api/v1/asks": askAnswer}, codes: map[string]int{"POST /api/v1/asks": 201}}
		code, out := seerrServe(t, f, "POST", "/seerr/api/v1/request", c.body)
		if code != 201 || len(f.calls) != 1 || f.calls[0] != "POST /api/v1/asks "+c.want {
			t.Fatalf("%s: code %d, calls %q", c.body, code, f.calls)
		}
		if strings.Join(f.scopes, ",") != webserver.ScopeRead+","+webserver.ScopeWrite {
			t.Errorf("the ask ran with scopes %v, want read and write in place of compat", f.scopes)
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
	f := &seerrFake{answers: map[string]string{"GET /api/v1/asks": `{"total":45,"asks":[
		{"id":1,"kind":"movie","tmdb_id":"438631","state":"asked","asked_by":{"id":1,"name":"owner"},"asked_at":"2026-12-07T09:00:00Z"}]}`}}
	code, out := seerrServe(t, f, "GET", "/seerr/api/v1/request?take=20&skip=20&filter=pending&sort=added", "")
	if code != 200 || f.calls[0] != "GET /api/v1/asks?kind=movie%2Cshow&limit=20&offset=20&state=asked" {
		t.Fatalf("code %d, calls %v", code, f.calls)
	}
	if rs := out["results"].([]any); len(rs) != 1 || rs[0].(map[string]any)["status"].(float64) != 1 {
		t.Errorf("results: %v", rs)
	}
	pi := out["pageInfo"].(map[string]any)
	if pi["pages"].(float64) != 3 || pi["page"].(float64) != 2 || pi["results"].(float64) != 45 {
		t.Errorf("pageInfo: %v", pi)
	}
	for filter, want := range map[string]string{
		"all": "GET /api/v1/asks?kind=movie%2Cshow&limit=20&offset=0", "": "GET /api/v1/asks?kind=movie%2Cshow&limit=20&offset=0",
		"completed": "GET /api/v1/asks?kind=movie%2Cshow&limit=20&offset=0&state=available", "failed": "",
	} {
		f := &seerrFake{answers: f.answers}
		_, out := seerrServe(t, f, "GET", "/seerr/api/v1/request?filter="+filter, "")
		if got := strings.Join(f.calls, ""); got != want {
			t.Errorf("filter %q called %q, want %q", filter, got, want)
		}
		if rs, _ := out["results"].([]any); want == "" && len(rs) != 0 {
			t.Errorf("filter %q lists %v, want nothing", filter, rs)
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
	f := &seerrFake{answers: map[string]string{"GET /api/v1/auth/me": `{"id":3,"name":"ana","role":"member","perms":["ask","auto_approve"]}`}}
	_, me := seerrServe(t, f, "GET", "/seerr/api/v1/auth/me", "")
	if me["id"].(float64) != 3 || me["displayName"] != "ana" || int(me["permissions"].(float64)) != 32|262144|524288|128|256|512 {
		t.Errorf("me: %v", me)
	}
	if _, st := seerrServe(t, f, "GET", "/seerr/api/v1/status", ""); st["version"] != SeerrVersion {
		t.Errorf("status: %v", st)
	}
	if _, ps := seerrServe(t, f, "GET", "/seerr/api/v1/settings/public", ""); ps["initialized"] != true {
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
