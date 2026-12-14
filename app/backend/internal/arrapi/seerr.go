package arrapi

// The Seerr side (/seerr/) answers request apps that speak the Seerr
// API. It lives beside /sonarr/ and /radarr/ because HolyArrs' own API
// already holds /api/v1/search and friends.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
)

// SeerrVersion is the Seerr version the Seerr side's status
// answers; apps check it is recent enough to speak the v1 API.
const SeerrVersion = "2.7.3"

// seerrPrefix is where the side lives: apps take
// http://host:6262/seerr as the server address and add /api/v1.
const seerrPrefix = "/seerr"

type seerr struct {
	inner func() http.Handler
}

// Seerr serves the Seerr side: the Seerr (Overseerr, Jellyseerr)
// API, so phone request apps can search and ask for titles. Every call
// becomes a call on HolyArrs' own routes (lookup, asks, auth/me) as the
// person who made the side's key, through the same permission, part and
// kid gates, as the AI adapter does. So a request is a HolyArrs ask:
// approved straight away for people who auto-approve, else waiting.
func Seerr(d Deps) http.Handler {
	h := &seerr{inner: d.Inner}
	// in, not mux: the route tests read m.Handle and mux.Handle calls as app
	// routes. Each pattern holds the whole path, as the apps send it.
	const v1 = seerrPrefix + "/api/v1"
	in := http.NewServeMux()
	in.HandleFunc("GET /seerr/api/v1/status", status)
	in.HandleFunc("GET /seerr/api/v1/settings/public", publicSettings)
	in.HandleFunc("GET /seerr/api/v1/auth/me", h.me)
	in.HandleFunc("GET /seerr/api/v1/search", h.search)
	in.HandleFunc("GET /seerr/api/v1/movie/{id}", h.movie)
	in.HandleFunc("GET /seerr/api/v1/tv/{id}", h.tv)
	in.HandleFunc("GET /seerr/api/v1/request", h.listRequests)
	in.HandleFunc("GET /seerr/api/v1/request/{id}", h.getRequest)
	in.HandleFunc("POST /seerr/api/v1/request", h.makeRequest)
	in.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, v1+"/") {
			notFound(w)
			return
		}
		r2 := r.Clone(webserver.ContextWith(r.Context(), innerCaller(r)))
		r2.URL.Path, r2.URL.RawPath = strings.TrimSuffix(r.URL.Path, "/"), ""
		in.ServeHTTP(w, r2)
	})
}

// innerCaller is the key's maker with read and write in place of the
// compat scope, so the inner routes this side calls (and only those, as
// the outer gate let nothing else through) accept them.
func innerCaller(r *http.Request) webserver.Caller {
	who, _ := webserver.From(r.Context())
	who.Scopes = []string{webserver.ScopeRead, webserver.ScopeWrite}
	return who
}

// call runs one HolyArrs route as the caller and returns its answer.
func (h *seerr) call(r *http.Request, method, target string, body any) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	var inner http.Handler
	if h.inner != nil {
		inner = h.inner()
	}
	if inner == nil {
		rec.WriteHeader(http.StatusServiceUnavailable)
		return rec
	}
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequestWithContext(r.Context(), method, target, rd)
	req.RemoteAddr, req.Host = r.RemoteAddr, r.Host
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	inner.ServeHTTP(rec, req)
	return rec
}

// read runs a GET and decodes its answer into v. On a refusal it answers
// the caller with the route's own words and returns false.
func (h *seerr) read(w http.ResponseWriter, r *http.Request, target string, v any) bool {
	return answered(w, h.call(r, http.MethodGet, target, nil), v)
}

// answered decodes a 2xx answer into v. Else it answers the caller with
// the route's own words and its Retry-After (a weekly limit), and false.
func answered(w http.ResponseWriter, rec *httptest.ResponseRecorder, v any) bool {
	code, b := rec.Code, rec.Body.Bytes()
	if code < 200 || code > 299 {
		if ra := rec.Header().Get("Retry-After"); ra != "" {
			w.Header().Set("Retry-After", ra)
		}
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = http.StatusText(code)
		}
		message(w, code, e.Error)
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		message(w, http.StatusBadGateway, "HolyArrs gave an answer this API cannot read")
		return false
	}
	return true
}

// seerrOpen are the calls Seerr answers without a key. Request apps make
// them to test the address before they send one; they tell nothing about
// this install.
var seerrOpen = map[string]http.HandlerFunc{seerrPrefix + "/api/v1/status": status, seerrPrefix + "/api/v1/settings/public": publicSettings}

func status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"version": SeerrVersion, "commitTag": "holyarrs", "updateAvailable": false, "commitsBehind": 0, "restartRequired": false})
}

func publicSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": true, "applicationTitle": "HolyArrs", "applicationUrl": "", "hideAvailable": false,
		"localLogin": true, "movie4kEnabled": true, "series4kEnabled": true, "region": "", "originalLanguage": "",
		"mediaServerType":        4, // not configured: HolyArrs is not the media server
		"partialRequestsEnabled": true, "cacheImages": false, "vapidPublic": "", "enablePushRegistration": false,
		"locale": "en", "emailEnabled": false,
	})
}

// Seerr permission bits for the HolyArrs permissions that match one.
var permBits = map[string]int{
	"settings": 4, "approve": 16, "ask": 32 | 262144 | 524288, "auto_approve": 128 | 256 | 512,
	"ask_four_k": 1024 | 2048 | 4096, "auto_approve_four_k": 32768 | 65536 | 131072,
}

type person struct {
	ID    int64    `json:"id"`
	Name  string   `json:"name"`
	Role  string   `json:"role"`
	Perms []string `json:"perms"`
}

// user is a person as Seerr shows one.
func user(p person) map[string]any {
	bits := 0
	if p.Role == "owner" {
		bits = 2 // admin
	}
	for _, x := range p.Perms {
		bits |= permBits[x]
	}
	return map[string]any{"id": p.ID, "email": "", "username": p.Name, "displayName": p.Name, "plexUsername": "",
		"userType": 2, "permissions": bits, "avatar": "", "requestCount": 0}
}

func (h *seerr) me(w http.ResponseWriter, r *http.Request) {
	var p person
	if h.read(w, r, "/api/v1/auth/me", &p) {
		writeJSON(w, http.StatusOK, user(p))
	}
}

// brief is an open ask as the lookup routes show it.
type brief struct {
	ID    int64  `json:"id"`
	State string `json:"state"`
}

// item is one movie or show as the lookup routes show it.
type item struct {
	Name     string            `json:"name"`
	Year     int               `json:"year"`
	Overview string            `json:"overview"`
	Language string            `json:"original_language"`
	Runtime  int               `json:"runtime"`
	IDs      map[string]string `json:"ids"`
	Poster   string            `json:"poster"`
	Backdrop string            `json:"backdrop"`
	Genres   []string          `json:"genres"`
	Score    float64           `json:"score"`
	Votes    int               `json:"votes"`
	Cinema   *time.Time        `json:"cinema_date"`
	Seasons  []struct {
		Number int    `json:"number"`
		Name   string `json:"name"`
	} `json:"seasons"`
	TitleID int64  `json:"title_id"`
	Ask     *brief `json:"ask"`
	Has4K   bool   `json:"has_4k"`
	Ask4K   *brief `json:"ask_4k"`
}

// tmdbPath is the TMDB picture path Seerr apps add to their own TMDB
// address ("/abc.jpg"); "" when the picture is not a TMDB one.
func tmdbPath(u string) string {
	if !strings.HasPrefix(u, "https://image.tmdb.org/") {
		return ""
	}
	return "/" + path.Base(u)
}

// Seerr media states.
const (
	mediaUnknown    = 1
	mediaPending    = 2
	mediaProcessing = 3
	mediaAvailable  = 5
)

// mediaInfo says whether HolyArrs has the title or someone asked for it;
// nil when neither, as Seerr leaves it out for a title it never saw.
// shortcut: a title in the Library counts as available even before its file
// arrives; read /api/v1/titles/{id} here if apps need "processing" for it.
func mediaInfo(kind string, it item) map[string]any {
	st, st4 := mediaState(it.TitleID != 0, it.Ask), mediaState(it.Has4K, it.Ask4K)
	if st == mediaUnknown && st4 == mediaUnknown {
		return nil
	}
	tmdb := tmdbOf(it.IDs)
	return map[string]any{"id": tmdb, "tmdbId": tmdb, "mediaType": kind, "status": st, "status4k": st4, "requests": []any{}}
}

// mediaState is one copy's state: had, asked for, approved or unknown.
func mediaState(have bool, a *brief) int {
	switch {
	case have:
		return mediaAvailable
	case a != nil && a.State == "asked":
		return mediaPending
	case a != nil && a.State == "approved":
		return mediaProcessing
	}
	return mediaUnknown
}

func tmdbOf(ids map[string]string) int {
	n, _ := strconv.Atoi(ids["tmdb"])
	return n
}

func date(it item) string {
	if it.Cinema != nil {
		return it.Cinema.Format("2006-01-02")
	}
	if it.Year != 0 {
		return strconv.Itoa(it.Year) + "-01-01"
	}
	return ""
}

func genres(names []string) []map[string]any {
	out := []map[string]any{}
	for _, g := range names {
		out = append(out, map[string]any{"id": 0, "name": g})
	}
	return out
}

// result is a movie ("movie") or show ("tv") as Seerr's search and details
// show it.
func result(kind string, it item) map[string]any {
	tmdb := tmdbOf(it.IDs)
	out := map[string]any{
		"id": tmdb, "mediaType": kind, "overview": it.Overview, "originalLanguage": it.Language,
		"posterPath": tmdbPath(it.Poster), "backdropPath": tmdbPath(it.Backdrop),
		"voteAverage": it.Score, "voteCount": it.Votes, "genreIds": []int{}, "genres": genres(it.Genres),
		"popularity": 0, "adult": false, "mediaInfo": mediaInfo(kind, it),
	}
	if kind == "movie" {
		out["title"], out["originalTitle"], out["releaseDate"], out["runtime"] = it.Name, it.Name, date(it), it.Runtime
		out["externalIds"] = map[string]any{"imdbId": it.IDs["imdb"]}
		return out
	}
	out["name"], out["originalName"], out["firstAirDate"] = it.Name, it.Name, date(it)
	seasons, counted := []map[string]any{}, 0
	for _, s := range it.Seasons {
		seasons = append(seasons, map[string]any{"id": s.Number, "seasonNumber": s.Number, "name": s.Name, "episodeCount": 0})
		if s.Number > 0 { // season 0 holds the specials, which TMDB does not count
			counted++
		}
	}
	out["seasons"], out["numberOfSeasons"] = seasons, counted
	out["externalIds"] = map[string]any{"imdbId": it.IDs["imdb"], "tvdbId": atoiOrNil(it.IDs["tvdb"])}
	return out
}

func atoiOrNil(s string) any {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return nil
}

type lookedMovies struct {
	Movies []item `json:"movies"`
}

type lookedShows struct {
	Shows []item `json:"shows"`
}

// search answers ?query= with the movies and shows TMDB finds, the most
// voted first, so a known show is not buried under every movie.
// shortcut: everything comes on page 1; page through when apps need more.
func (h *seerr) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("query"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	out := []map[string]any{}
	if q != "" && page <= 1 {
		var ms lookedMovies
		var ss lookedShows
		// One half failing (its part off, its source down) leaves it empty;
		// only both failing fails the search, with the movies' refusal.
		mr := h.call(r, http.MethodGet, "/api/v1/titles/lookup?term="+url.QueryEscape(q), nil)
		sr := h.call(r, http.MethodGet, "/api/v1/shows/lookup?source=tmdb&term="+url.QueryEscape(q), nil)
		mOK := mr.Code/100 == 2 && json.Unmarshal(mr.Body.Bytes(), &ms) == nil
		sOK := sr.Code/100 == 2 && json.Unmarshal(sr.Body.Bytes(), &ss) == nil
		if !mOK && !sOK {
			answered(w, mr, &ms)
			return
		}
		for _, it := range ms.Movies {
			if it.IDs["tmdb"] != "" {
				out = append(out, result("movie", it))
			}
		}
		for _, it := range ss.Shows {
			if it.IDs["tmdb"] != "" {
				out = append(out, result("tv", it))
			}
		}
	}
	slices.SortStableFunc(out, func(a, b map[string]any) int { return cmp.Compare(b["voteCount"].(int), a["voteCount"].(int)) })
	writeJSON(w, http.StatusOK, map[string]any{"page": max(page, 1), "totalPages": 1, "totalResults": len(out), "results": out})
}

// positiveID reads {id} (a TMDB or ask id); false after answering 404.
func positiveID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		notFound(w)
		return "", false
	}
	return strconv.FormatInt(n, 10), true // "+5" is 5, not "+5" read back as " 5"
}

func (h *seerr) movie(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	var ms lookedMovies
	if !ok || !h.read(w, r, "/api/v1/titles/lookup?term=tmdb:"+id, &ms) {
		return
	}
	if len(ms.Movies) == 0 {
		notFound(w)
		return
	}
	writeJSON(w, http.StatusOK, result("movie", ms.Movies[0]))
}

func (h *seerr) tv(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	var ss lookedShows
	if !ok || !h.read(w, r, "/api/v1/shows/lookup?source=tmdb&term=tmdb:"+id, &ss) {
		return
	}
	if len(ss.Shows) == 0 {
		notFound(w)
		return
	}
	writeJSON(w, http.StatusOK, result("tv", ss.Shows[0]))
}

// who is a person as an ask names them: no role or permissions.
type who struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

// requester is the person who asked as Seerr shows one. HolyArrs does not
// send their permissions with an ask, so none are claimed.
func requester(p who) map[string]any {
	name := cmp.Or(p.DisplayName, p.Name)
	return map[string]any{"id": p.ID, "email": "", "username": p.Name, "displayName": name, "plexUsername": "", "userType": 2, "avatar": ""}
}

// ask is an ask as /api/v1/asks shows it.
type ask struct {
	ID      int64      `json:"id"`
	Kind    string     `json:"kind"`
	TMDBID  string     `json:"tmdb_id"`
	Seasons []int      `json:"seasons"`
	FourK   bool       `json:"four_k"`
	State   string     `json:"state"`
	AskedBy who        `json:"asked_by"`
	AskedAt time.Time  `json:"asked_at"`
	Decided *time.Time `json:"decided_at"`
	TitleID *int64     `json:"title_id"`
}

// Seerr request states by ask state, and the media state each gives.
var (
	requestState = map[string]int{"asked": 1, "approved": 2, "turned_down": 3, "available": 5}
	askMedia     = map[string]int{"asked": mediaPending, "approved": mediaProcessing, "turned_down": mediaUnknown, "available": mediaAvailable}
)

// request is an ask as Seerr shows a request.
func request(a ask) map[string]any {
	kind := "movie"
	if a.Kind == "show" {
		kind = "tv"
	}
	tmdb := tmdbOf(map[string]string{"tmdb": a.TMDBID})
	updated := a.AskedAt
	if a.Decided != nil {
		updated = *a.Decided
	}
	seasons := []map[string]any{}
	for _, n := range a.Seasons {
		seasons = append(seasons, map[string]any{"id": n, "seasonNumber": n, "status": requestState[a.State]})
	}
	media := map[string]any{"id": tmdb, "tmdbId": tmdb, "mediaType": kind, "status": askMedia[a.State], "status4k": mediaUnknown}
	if a.FourK {
		media["status"], media["status4k"] = mediaUnknown, askMedia[a.State]
	}
	by := requester(a.AskedBy)
	return map[string]any{
		"id": a.ID, "status": requestState[a.State], "type": kind, "is4k": a.FourK, "media": media, "seasons": seasons,
		"createdAt": a.AskedAt, "updatedAt": updated, "requestedBy": by, "modifiedBy": nil,
	}
}

// filterStates are Seerr's list filters that name one ask state. "all"
// and no filter list everything.
var filterStates = map[string]string{"pending": "asked", "approved": "approved", "processing": "approved", "available": "available", "completed": "available", "declined": "turned_down"}

// listRequests answers ?take=&skip=&filter= with the asks the person may
// see: everyone's for people who approve, else their own. Music asks are
// left out, and out of the counts, since Seerr has no music.
func (h *seerr) listRequests(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	take, _ := strconv.Atoi(q.Get("take"))
	if take <= 0 || take > 100 {
		take = 20
	}
	skip, _ := strconv.Atoi(q.Get("skip"))
	skip = max(skip, 0)
	v := url.Values{"limit": {strconv.Itoa(take)}, "offset": {strconv.Itoa(skip)}, "kind": {"movie,show"}}
	switch f := q.Get("filter"); {
	case filterStates[f] != "":
		v.Set("state", filterStates[f])
	case f != "" && f != "all":
		// shortcut: unavailable, failed and deleted name no one ask state, so they list
		// nothing rather than everything; map them when apps lean on them.
		writeJSON(w, http.StatusOK, map[string]any{"pageInfo": map[string]any{"pages": 0, "pageSize": take, "results": 0, "page": 1}, "results": []any{}})
		return
	}
	var list struct {
		Asks  []ask `json:"asks"`
		Total int   `json:"total"`
	}
	if !h.read(w, r, "/api/v1/asks?"+v.Encode(), &list) {
		return
	}
	out := []map[string]any{}
	for _, a := range list.Asks {
		out = append(out, request(a))
	}
	pages := (list.Total + take - 1) / take
	writeJSON(w, http.StatusOK, map[string]any{
		"pageInfo": map[string]any{"pages": pages, "pageSize": take, "results": list.Total, "page": skip/take + 1},
		"results":  out,
	})
}

func (h *seerr) getRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	var a ask
	if !ok || !h.read(w, r, "/api/v1/asks/"+id, &a) {
		return
	}
	if a.Kind != "movie" && a.Kind != "show" {
		notFound(w) // music: Seerr has none, and the list leaves it out
		return
	}
	writeJSON(w, http.StatusOK, request(a))
}

// makeRequest asks for a movie or show: {"mediaType": "movie" or "tv",
// "mediaId": <TMDB id>, "seasons": [1, 2] or "all", "is4k": false}.
func (h *seerr) makeRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MediaType string          `json:"mediaType"`
		MediaID   int64           `json:"mediaId"`
		Seasons   json.RawMessage `json:"seasons"`
		Is4K      bool            `json:"is4k"`
	}
	const help = `send {"mediaType": "movie" or "tv", "mediaId": <TMDB id>, "seasons": [1, 2] or "all"}`
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || body.MediaID <= 0 {
		message(w, http.StatusBadRequest, help)
		return
	}
	in := map[string]any{"id": "tmdb:" + strconv.FormatInt(body.MediaID, 10), "four_k": body.Is4K}
	switch body.MediaType {
	case "movie":
	case "tv":
		in["kind"] = "show"
		var seasons []int
		// "all" or nothing is the whole show, which an ask sends as no seasons.
		if len(body.Seasons) > 0 && string(body.Seasons) != `"all"` && json.Unmarshal(body.Seasons, &seasons) != nil {
			message(w, http.StatusBadRequest, help)
			return
		}
		in["seasons"] = seasons
	default:
		message(w, http.StatusBadRequest, help)
		return
	}
	rec := h.call(r, http.MethodPost, "/api/v1/asks", in)
	var made struct {
		Ask ask `json:"ask"`
	}
	if answered(w, rec, &made) {
		writeJSON(w, rec.Code, request(made.Ask)) // 200 when it joined an open ask, else 201
	}
}
