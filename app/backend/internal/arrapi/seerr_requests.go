package arrapi

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/requests"
)

const (
	requestPending   = 1
	requestApproved  = 2
	requestDeclined  = 3
	requestFailed    = 4
	requestCompleted = 5
)

func requestStatus(a requests.View) (int, int) {
	if a.Failed() {
		return requestFailed, mediaUnknown
	}
	switch a.State {
	case "asked":
		return requestPending, mediaPending
	case "approved":
		return requestApproved, mediaProcessing
	case "available":
		// A completed request can outlive the file or title. Only live copies establish availability.
		return requestCompleted, mediaUnknown
	default:
		return requestDeclined, mediaUnknown
	}
}

func request(a requests.View, c requests.Copies, me seerrUser) seerrRequestView {
	kind := "movie"
	if a.Kind == "show" {
		kind = "tv"
	}
	tmdb, _ := strconv.Atoi(a.TMDBID)
	status, st := requestStatus(a)
	updated := requestUpdated(a)
	seasons := []seerrRequestedSeason{}
	for _, n := range a.Seasons {
		seasons = append(seasons, seerrRequestedSeason{ID: n, Number: n, Status: status})
	}
	media := seerrMedia{ID: tmdb, TMDB: tmdb, Kind: kind, Status: mediaState(c.Plain), Status4K: mediaState(c.FourK), Requests: []seerrRequestView{}}
	if a.FourK {
		if media.Status4K == mediaUnknown {
			media.Status4K = st
		}
	} else if media.Status == mediaUnknown {
		media.Status = st
	}
	p := a.AskedBy
	if p.ID == me.ID && me.DisplayName != "" {
		p.DisplayName = me.DisplayName
	}
	if p.DisplayName == "" {
		p.DisplayName = p.Name
	}
	return seerrRequestView{ID: a.ID, Status: status, Type: kind, FourK: a.FourK, Media: media, Seasons: seasons, Created: a.AskedAt, Updated: updated,
		By: seerrUser{ID: p.ID, Username: p.Name, DisplayName: p.DisplayName, UserType: 2}}
}

func representable(a requests.View) bool {
	n, err := strconv.Atoi(a.TMDBID)
	return (a.Kind == "movie" || a.Kind == "show") && (a.FourK || !a.QualityExtra) && err == nil && n > 0
}

// Filter the visible native views before counting and paging. In particular,
// a failed add has state approved until the file or title arrives.
func listFilter(filter string, by int64) func(requests.View) bool {
	return func(a requests.View) bool {
		if !representable(a) {
			return false
		}
		if by > 0 && a.AskedBy.ID != by && !slices.ContainsFunc(a.People, func(p requests.Asker) bool { return p.ID == by }) {
			return false
		}
		st, _ := requestStatus(a)
		switch filter {
		case "pending":
			return st == requestPending
		case "approved", "processing":
			return st == requestApproved
		case "failed":
			return st == requestFailed
		case "available", "unavailable":
			return st == requestPending || st == requestApproved || st == requestCompleted
		case "completed":
			return st == requestCompleted
		case "declined":
			return st == requestDeclined
		case "deleted":
			return false // HolyArrs removes deleted asks
		default:
			return true
		}
	}
}

func requestUpdated(a requests.View) time.Time {
	updated := a.AskedAt
	for _, at := range []*time.Time{a.DecidedAt, a.AvailableAt} {
		if at != nil && at.After(updated) {
			updated = *at
		}
	}
	return updated
}

// Availability filters need the current copy before paging. Retain the
// results so the page uses the same snapshot as its total.
type requestSelection struct {
	filter, sort string
	by           int64
	copies       map[requests.CopyLookup]requests.Copies
}

func (s *requestSelection) selectViews(ctx context.Context, h *seerr, views []requests.View) ([]requests.View, error) {
	include := listFilter(s.filter, s.by)
	views = slices.DeleteFunc(views, func(a requests.View) bool { return !include(a) })
	if s.filter == "available" || s.filter == "unavailable" {
		if err := s.load(ctx, h, views); err != nil {
			return nil, err
		}
		views = slices.DeleteFunc(views, func(a requests.View) bool {
			c := s.copies[a.CopyLookup()].Plain
			if a.FourK {
				c = s.copies[a.CopyLookup()].FourK
			}
			return (mediaState(c) == mediaAvailable) != (s.filter == "available")
		})
	}
	timestamp := func(a requests.View) time.Time { return a.AskedAt }
	if s.sort == "modified" {
		timestamp = requestUpdated
	}
	slices.SortFunc(views, func(a, b requests.View) int {
		if diff := timestamp(b).Compare(timestamp(a)); diff != 0 {
			return diff
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return views, nil
}

func (s *requestSelection) load(ctx context.Context, h *seerr, views []requests.View) error {
	if s.copies != nil {
		return nil
	}
	// One show can have a separate request for every season.
	copies := make(map[requests.CopyLookup]requests.Copies)
	var keys []requests.CopyLookup
	for _, a := range views {
		k := a.CopyLookup()
		if _, ok := copies[k]; !ok {
			keys = append(keys, k)
			copies[k] = requests.Copies{}
		}
	}
	states, err := h.copies(ctx, keys)
	if err != nil {
		return err
	}
	for i, k := range keys {
		copies[k] = states[i]
	}
	s.copies = copies
	return nil
}

func (h *seerr) listRequests(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	take, _ := strconv.Atoi(q.Get("take"))
	if take <= 0 || take > 100 {
		take = 10
	}
	var skip int
	if raw := q.Get("skip"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n/take == math.MaxInt {
			message(w, 400, "invalid offset")
			return
		}
		skip = n
	}
	kind := "movie,show"
	switch q.Get("mediaType") {
	case "movie":
		kind = "movie"
	case "tv":
		kind = "show"
	case "", "all":
	default:
		message(w, 400, "unknown media type")
		return
	}
	var by int64
	var err error
	if raw := q.Get("requestedBy"); raw != "" {
		by, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || by < 0 {
			message(w, 400, "invalid requester")
			return
		}
	}
	v := url.Values{"limit": {strconv.Itoa(take)}, "offset": {strconv.Itoa(skip)}, "kind": {kind}}
	selection := requestSelection{filter: q.Get("filter"), sort: q.Get("sort"), by: by}
	ctx := requests.WithSummaryFilter(r.Context(), func(ctx context.Context, views []requests.View) ([]requests.View, error) {
		return selection.selectViews(ctx, h, views)
	})
	var list requests.AskPage
	if !read(h, w, r.WithContext(ctx), "/api/v1/asks?"+v.Encode(), &list) {
		return
	}
	if err := selection.load(ctx, h, list.Asks); err != nil {
		webserver.Internal(w, "arrapi", err)
		return
	}
	me := h.caller(r)
	out := make([]seerrRequestView, 0, len(list.Asks))
	for _, a := range list.Asks {
		out = append(out, request(a, selection.copies[a.CopyLookup()], me))
	}
	writeJSON(w, 200, seerrList{Page: seerrPage{Pages: (list.Total + take - 1) / take, Size: take, Total: list.Total, Page: skip/take + 1}, Results: out})
}

func (h *seerr) getRequest(w http.ResponseWriter, r *http.Request) {
	id, ok := positiveID(w, r)
	var a requests.View
	if !ok || !read(h, w, r, "/api/v1/asks/"+id, &a) {
		return
	}
	if !representable(a) {
		notFound(w)
		return
	}
	h.writeRequest(w, r, 200, a)
}

func (h *seerr) writeRequest(w http.ResponseWriter, r *http.Request, code int, a requests.View) {
	states, err := h.copies(r.Context(), []requests.CopyLookup{a.CopyLookup()})
	if err != nil {
		if r.Method == http.MethodPost {
			// A successful write must not invite a retry if only the extra lookup failed.
			writeJSON(w, code, request(a, requests.Copies{}, h.caller(r)))
			return
		}
		webserver.Internal(w, "arrapi", err)
		return
	}
	writeJSON(w, code, request(a, states[0], h.caller(r)))
}

type askInput struct {
	Quality string `json:"quality,omitempty"`
	FourK   bool   `json:"four_k"`
	ID      string `json:"id"`
	Kind    string `json:"kind,omitempty"`
	Seasons []int  `json:"seasons,omitempty"`
}

// Only an explicit "all" may produce the empty selection HolyArrs treats as
// a whole show. A JSON null must not become season zero (specials).
func selectedSeasons(raw json.RawMessage) ([]int, bool) {
	if string(raw) == `"all"` {
		return nil, true
	}
	var numbers []*int
	if json.Unmarshal(raw, &numbers) != nil || len(numbers) == 0 {
		return nil, false
	}
	out := make([]int, 0, len(numbers))
	for _, n := range numbers {
		if n == nil || *n < 0 {
			return nil, false
		}
		out = append(out, *n)
	}
	return out, true
}

func (h *seerr) makeRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MediaType string          `json:"mediaType"`
		MediaID   int64           `json:"mediaId"`
		Seasons   json.RawMessage `json:"seasons"`
		Is4K      bool            `json:"is4k"`
	}
	const help = `send {"mediaType": "movie" or "tv", "mediaId": <TMDB id>, "seasons": [1, 2] or "all"}`
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.MediaID <= 0 {
		message(w, 400, help)
		return
	}
	in := askInput{FourK: body.Is4K, ID: "tmdb:" + strconv.FormatInt(body.MediaID, 10)}
	switch body.MediaType {
	case "movie":
	case "tv":
		in.Kind = "show"
		var ok bool
		in.Seasons, ok = selectedSeasons(body.Seasons)
		if !ok {
			message(w, 400, help)
			return
		}
	default:
		message(w, 400, help)
		return
	}
	if !in.FourK {
		if h.options == nil {
			message(w, 503, "Request settings unavailable")
			return
		}
		kind := in.Kind
		if kind == "" {
			kind = "movie"
		}
		options, err := h.options(r, kind)
		if err != nil {
			webserver.Internal(w, "arrapi", err)
			return
		}
		if options.Standard == "" {
			message(w, 403, "No regular copy is available to request")
			return
		}
		in.Quality = options.Standard
	}
	v := h.call(r, http.MethodPost, "/api/v1/asks", in)
	var made requests.AskResult
	if !decodeInner(v, &made) {
		v.failure(w)
		return
	}
	// A TVDB-only request may be joined through the same show's TMDB ID.
	// Keep that ID in the response without rewriting the existing request.
	if v.code == http.StatusOK && made.Ask.Kind == "show" && in.Kind == "show" && !representable(made.Ask) {
		made.Ask.TMDBID = strconv.FormatInt(body.MediaID, 10)
	}
	h.writeRequest(w, r, v.code, made.Ask)
}
