package arrapi

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"net/url"
	"path"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
	"github.com/HolyArrs/holyarrs/app/backend/internal/requests"
	"github.com/HolyArrs/holyarrs/app/backend/internal/shows"
)

const (
	mediaUnknown    = 1
	mediaPending    = 2
	mediaProcessing = 3
	mediaPartial    = 4
	mediaAvailable  = 5
)

func tmdbPath(u string) string {
	if !strings.HasPrefix(u, "https://image.tmdb.org/") {
		return ""
	}
	return "/" + path.Base(u)
}

func mediaState(copy requests.CopyStatus) int {
	a := copy.Ask
	switch {
	case copy.Partial:
		return mediaPartial
	case copy.Ready:
		return mediaAvailable
	case a != nil && a.State == "asked":
		return mediaPending
	case copy.Configured || a != nil && a.State == "approved":
		return mediaProcessing
	default:
		return mediaUnknown
	}
}

func (h *seerr) copies(ctx context.Context, keys []requests.CopyLookup) ([]requests.Copies, error) {
	if h.asks == nil {
		return make([]requests.Copies, len(keys)), nil
	}
	return h.asks.CopyStatuses(ctx, keys)
}

func (h *seerr) titles(ctx context.Context, movies []requests.MovieLookup, showsFound []shows.ShowResult) ([]seerrTitle, error) {
	keys := make([]requests.CopyLookup, 0, len(movies)+len(showsFound))
	out := make([]seerrTitle, 0, cap(keys))
	for _, m := range movies {
		keys = append(keys, requests.LookupIDs("movie", m.IDs))
		out = append(out, movieTitle(m))
	}
	for _, s := range showsFound {
		keys = append(keys, requests.LookupIDs("show", s.IDs))
		out = append(out, showTitle(s))
	}
	states, err := h.copies(ctx, keys)
	if err != nil {
		return nil, err
	}
	for i, c := range states {
		t := &out[i]
		if h.asks == nil && i < len(movies) {
			c.Plain.Ask = movies[i].Ask
			c.FourK.Ask = movies[i].Ask4K
		}

		st, st4 := mediaState(c.Plain), mediaState(c.FourK)
		if st != mediaUnknown || st4 != mediaUnknown {
			t.Media = &seerrMedia{ID: t.ID, TMDB: t.ID, Kind: t.Kind, Status: st, Status4K: st4, Requests: []seerrRequestView{}}
		}
	}
	return slices.DeleteFunc(out, func(t seerrTitle) bool { return t.ID <= 0 }), nil
}

func baseTitle(kind string, ids map[string]string, genres []string, poster, backdrop string) seerrTitle {
	id, _ := strconv.Atoi(ids["tmdb"])
	t := seerrTitle{ID: id, Kind: kind, Poster: tmdbPath(poster), Backdrop: tmdbPath(backdrop), GenreIDs: []int{}, Genres: []seerrGenre{}, External: seerrExternal{IMDb: ids["imdb"]}}
	for _, g := range genres {
		t.Genres = append(t.Genres, seerrGenre{Name: g})
	}
	return t
}

func yearDate(year int) string {
	if year <= 0 {
		return ""
	}
	return strconv.Itoa(year) + "-01-01"
}

func movieTitle(m requests.MovieLookup) seerrTitle {
	t := baseTitle("movie", m.IDs, m.Genres, m.Poster, m.Backdrop)
	t.Title, t.OriginalTitle, t.Runtime = m.Name, m.Name, &m.Runtime
	t.Language, t.Overview, t.Score, t.Votes = m.OriginalLanguage, m.Overview, m.Score, m.Votes
	t.ReleaseDate = yearDate(m.Year)
	if m.CinemaDate != nil {
		t.ReleaseDate = m.CinemaDate.Format("2006-01-02")
	}
	return t
}

func seasonsOf(list []metadata.Season) ([]seerrSeason, int) {
	out := make([]seerrSeason, 0, len(list))
	count := 0
	for _, s := range list {
		out = append(out, seerrSeason{ID: s.Number, Number: s.Number, Name: s.Name, Episodes: s.EpisodeCount})
		if s.Number > 0 {
			count++
		}
	}
	return out, count
}

func showTitle(s shows.ShowResult) seerrTitle {
	t := baseTitle("tv", s.IDs, s.Genres, s.Poster, s.Backdrop)
	t.Name, t.OriginalName, t.AirDate = s.Name, s.Name, yearDate(s.Year)
	t.Language, t.Overview, t.Score, t.Votes = s.OriginalLanguage, s.Overview, s.Score, s.Votes
	if n, err := strconv.Atoi(s.IDs["tvdb"]); err == nil {
		t.External.TVDB = &n
	}
	seasons, count := seasonsOf(s.Seasons)
	t.Seasons, t.SeasonCount = &seasons, &count
	return t
}

// HTTP servers recover handler panics on the serving goroutine only.
// Keep the same failure boundary for each concurrent lookup.
func (h *seerr) lookup(r *http.Request, target string) (reply *innerResponse) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("arrapi: lookup failed: %v\n%s", v, debug.Stack())
			reply = &innerResponse{code: http.StatusInternalServerError}
		}
	}()
	return h.call(r, http.MethodGet, target, nil)
}

func (h *seerr) search(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(mediafiles.WithBatchLookup(r.Context()))
	q := strings.TrimSpace(r.URL.Query().Get("query"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	out := seerrSearch{Page: max(page, 1), Pages: 1, Results: []seerrTitle{}}
	if q == "" || page > 1 {
		writeJSON(w, 200, out)
		return
	}
	var movies requests.MovieResults
	var tv shows.LookupResults
	var mr, sr *innerResponse
	var wg sync.WaitGroup
	// Both sources use the caller's context. A disabled part must not prevent
	// the other source from returning search results.
	wg.Go(func() { mr = h.lookup(r, "/api/v1/titles/lookup?term="+url.QueryEscape(q)) })
	wg.Go(func() { sr = h.lookup(r, "/api/v1/shows/lookup?source=tmdb&term="+url.QueryEscape(q)) })
	wg.Wait()
	movieOK, tvOK := decodeInner(mr, &movies), decodeInner(sr, &tv)
	if !movieOK && !tvOK {
		mr.failure(w)
		return
	}
	if !movieOK {
		movies.Movies = nil
	}
	if !tvOK {
		tv.Shows = nil
	}
	results, err := h.titles(r.Context(), movies.Movies, tv.Shows)
	if err != nil {
		webserver.Internal(w, "arrapi", err)
		return
	}
	out.Results = results
	slices.SortStableFunc(out.Results, func(a, b seerrTitle) int { return cmp.Compare(b.Votes, a.Votes) })
	out.Total = len(out.Results)
	writeJSON(w, 200, out)
}

func (h *seerr) movie(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(mediafiles.WithBatchLookup(r.Context()))
	id, ok := positiveID(w, r)
	var ms requests.MovieResults
	if !ok || !read(h, w, r, "/api/v1/titles/lookup?term=tmdb:"+id, &ms) {
		return
	}
	if len(ms.Movies) == 0 {
		notFound(w)
		return
	}
	t, err := h.titles(r.Context(), ms.Movies[:1], nil)
	if err != nil {
		webserver.Internal(w, "arrapi", err)
		return
	}
	if len(t) == 0 {
		notFound(w)
		return
	}
	writeJSON(w, 200, t[0])
}

func (h *seerr) tv(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(mediafiles.WithBatchLookup(r.Context()))
	id, ok := positiveID(w, r)
	var ss shows.LookupResults
	if !ok || !read(h, w, r, "/api/v1/shows/lookup?source=tmdb&term=tmdb:"+id, &ss) {
		return
	}
	if len(ss.Shows) == 0 {
		notFound(w)
		return
	}
	t, err := h.titles(r.Context(), nil, ss.Shows[:1])
	if err != nil {
		webserver.Internal(w, "arrapi", err)
		return
	}
	if len(t) == 0 {
		notFound(w)
		return
	}
	writeJSON(w, 200, t[0])
}
