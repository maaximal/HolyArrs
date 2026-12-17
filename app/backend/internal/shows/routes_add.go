package shows

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediaservers"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
)

// ShowResult is a looked-up show (without its episodes) with what the
// Library knows of it.
type ShowResult struct {
	metadata.Show
	// Card is the picked wide card art and logo, as Explore's cards have.
	Card     *metadata.CardArt `json:"card,omitempty"`
	TitleID  int64             `json:"title_id,omitempty"` // set when already in the Library
	NeverAdd bool              `json:"never_add,omitempty"`
	Ask      any               `json:"ask,omitempty"` // the open ask for it, if any
	// OwnedOn names the media servers holding it in a library counted as owned.
	OwnedOn []string `json:"owned_on,omitempty"`
	// Hidden: hidden from browsing; managers still find it here to add it.
	Hidden bool `json:"hidden,omitempty"`
	// Copies are the request lines the Library show's copies answer (see
	// Copies on AddHandlers); set when it is in the Library.
	Copies []string `json:"copies,omitempty"`
}

// AddHandlers serves looking up and adding shows.
type AddHandlers struct {
	Store *database.Store
	Lib   *library.Service
	// Fail answers a show or library error.
	Fail func(w http.ResponseWriter, err error)
	// KidLimited answers a Kid who may not look up, reporting true when it did.
	KidLimited func(w http.ResponseWriter, r *http.Request) bool
	// KidShows drops the shows above the person's limit.
	KidShows func(r *http.Request, list []metadata.Show) []metadata.Show
	// OpenAsk is the person's view of the open ask for a show, nil when none.
	OpenAsk func(r *http.Request, ids map[string]string) (any, error)
	// Copies are the request lines a Library show's copies answer: "4k",
	// lines kept as their own copy, "main" for the plain copy (nil: none).
	Copies func(ctx context.Context, titleID int64) ([]string, error)
	// Defaults fills the add options left out of the body from the saved TV defaults.
	Defaults func(ctx context.Context, sent map[string]json.RawMessage, o *ShowAddOptions) error
	// Follow puts an added show on the adder's calendar; nil when asks are off.
	Follow func(r *http.Request, titleID int64) error
	// Added is the answer's title view for the added show; it also tells live pages.
	Added func(ctx context.Context, t mediafiles.Title) (any, error)
	// Hidden says whether the person's hides cover a show (hidden) and
	// whether they should not see it at all (drop); nil hides nothing.
	Hidden func(ctx context.Context, kind, tmdbID string, genres []string) (hidden, drop bool)
	// CardArt is the picked card art of search results by TMDB id; nil leaves it out.
	CardArt func(r *http.Request, kind string, backdrops map[string]string) map[string]metadata.CardArt
}

// Routes registers the lookup and add routes.
func (h *AddHandlers) Routes(m *http.ServeMux) {
	m.HandleFunc("GET /api/v1/shows/lookup", h.lookupShows)
	m.HandleFunc("POST /api/v1/shows", h.addShow)
}

// lookupShows finds shows to add by name, or by "tmdb:", "tvdb:",
// "tvmaze:" or "imdb:" id, in one details source (the default when none
// is named).
func (h *AddHandlers) lookupShows(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("term"))
	if term == "" || len(term) > 200 {
		webserver.Fail(w, http.StatusBadRequest, "send ?term=<name> or an id such as tmdb:1399, tvdb:121361, tvmaze:82 or imdb:tt0944947, and &source=tmdb, tvmaze or tvdb")
		return
	}
	source := q.Get("source")
	if source == "" {
		d, err := library.ReadShowDefaults(r.Context(), h.Store.Read())
		if err != nil {
			webserver.Internal(w, "api", err)
			return
		}
		source = d.Source
	}
	if !metadata.ValidShowSource(source) {
		h.Fail(w, metadata.ErrUnknownSource)
		return
	}
	if h.KidLimited(w, r) {
		return
	}
	var list []metadata.Show
	k, v, byID := mediafiles.IDTerm(term)
	if byID {
		sh, err := New(h.Lib).LookupShow(r.Context(), k+":"+v, source)
		if err != nil && (!errors.Is(err, metadata.ErrShowNotFound) || errors.Is(err, ErrTVDBIDNeedsKey)) {
			h.Fail(w, err)
			return
		}
		if err == nil {
			list = []metadata.Show{sh}
		}
	} else {
		p, err := Source(h.Lib, source)
		if err != nil {
			h.Fail(w, err)
			return
		}
		ctx := metadata.SearchContext(r.Context(), r)
		if list, err = p.SearchShows(ctx, term); err != nil {
			h.Fail(w, err)
			return
		}
		list = WithYear(ctx, p.SearchShows, term, list)
	}
	fillTMDBIDs(r.Context(), h.finderFor(source), list)
	out := []ShowResult{}
	for _, sh := range h.KidShows(r, list) {
		// Send season sizes without sending the full episode catalogue.
		counts := make(map[int]int)
		for _, e := range sh.Episodes {
			counts[e.Season]++
		}
		sh.Seasons = slices.Clone(sh.Seasons)
		for i, s := range sh.Seasons {
			if s.EpisodeCount == 0 {
				sh.Seasons[i].EpisodeCount = counts[s.Number]
			}
		}
		sh.Episodes = nil
		v := ShowResult{Show: sh}
		if id := sh.IDs["tmdb"]; id != "" && h.Hidden != nil {
			hidden, drop := h.Hidden(r.Context(), "show", id, sh.Genres)
			if drop && !byID { // an id is a link: it still finds the show
				continue
			}
			v.Hidden = hidden
		}
		if mediafiles.BatchLookup(r.Context()) {
			out = append(out, v)
			continue
		}
		var err error
		if v.TitleID, err = library.ShowByIDs(r.Context(), h.Store.Read(), sh.IDs); err != nil {
			webserver.Internal(w, "api", err)
			return
		}
		if v.OwnedOn, err = mediaservers.OwnedOn(r.Context(), h.Store.Read(), "show", sh.IDs); err != nil {
			webserver.Internal(w, "api", err)
			return
		}
		if v.NeverAdd, err = library.ShowOnNeverAdd(r.Context(), h.Store.Read(), sh.IDs); err != nil {
			webserver.Internal(w, "api", err)
			return
		}
		if v.Ask, err = h.OpenAsk(r, sh.IDs); err != nil {
			webserver.Internal(w, "api", err)
			return
		}
		if v.TitleID != 0 && h.Copies != nil {
			if v.Copies, err = h.Copies(r.Context(), v.TitleID); err != nil {
				webserver.Internal(w, "api", err)
				return
			}
		}
		out = append(out, v)
	}
	if !mediafiles.BatchLookup(r.Context()) && h.CardArt != nil {
		ids := map[string]string{}
		for _, v := range out {
			if id := v.IDs["tmdb"]; id != "" {
				ids[id] = v.Backdrop
			}
		}
		picks := h.CardArt(r, "show", ids)
		for i := range out {
			if p, ok := picks[out[i].IDs["tmdb"]]; ok {
				out[i].Card = &p
			}
		}
	}
	res := LookupResults{Shows: out, Source: source}
	if source == "tmdb" {
		res.Attribution = metadata.Attribution
	}
	webserver.WriteJSON(w, http.StatusOK, res)
}

// Source is the named show details source.
func Source(lib *library.Service, name string) (metadata.ShowProvider, error) {
	if lib.Shows == nil {
		return nil, library.ErrNoShowSources
	}
	return lib.Shows.Get(name)
}

const addShowHelp = `send {"id": "tmdb:<number>"} (or tvdb:, tvmaze:, imdb:) with optional library_folder_id, pick_rules_id, keep_up_to_date, seasons (all, future, latest, none), new_seasons (all, none), episode_order (aired, daily, absolute), details_source (tmdb, tvmaze, tvdb), search_on_add, season_numbers ([1, 2]: keep only these seasons up to date; 0 is Specials), more_versions ([{"label": "4K", "pick_rules_id": <id>, "library_folder_id": <id>}]), tags (["anime"])`

func (h *AddHandlers) addShow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
		ShowAddOptions
		Follow *bool `json:"follow"` // put it on the adder's calendar (default true)
		// SeasonList, when sent, keeps exactly these seasons up to date (the owner's season picker).
		SeasonList *[]int `json:"season_numbers"`
	}
	sent, ok := webserver.DecodeKeys(w, r, &body, addShowHelp)
	if !ok {
		return
	}
	if err := h.Defaults(r.Context(), sent, &body.ShowAddOptions); err != nil {
		webserver.Internal(w, "api", err)
		return
	}
	if body.SeasonList != nil {
		body.SeasonNumbers = []int{}
		for _, n := range *body.SeasonList {
			if n < 0 {
				webserver.Fail(w, http.StatusBadRequest, addShowHelp)
				return
			}
			body.SeasonNumbers = append(body.SeasonNumbers, n)
		}
	}
	if strings.TrimSpace(body.ID) == "" {
		webserver.Fail(w, http.StatusBadRequest, addShowHelp)
		return
	}
	id, jobID, err := New(h.Lib).AddShow(r.Context(), strings.TrimSpace(body.ID), body.ShowAddOptions, actor(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	if (body.Follow == nil || *body.Follow) && h.Follow != nil {
		if err := h.Follow(r, id); err != nil {
			log.Printf("api: follow on add: %v", err)
		}
	}
	var t mediafiles.Title
	if err := mediafiles.LoadTitle(r.Context(), h.Store.Read(), id, &t); err != nil {
		webserver.Internal(w, "api", err)
		return
	}
	v, err := h.Added(r.Context(), t)
	if err != nil {
		webserver.Internal(w, "api", err)
		return
	}
	webserver.WriteJSON(w, http.StatusCreated, map[string]any{"title": v, "job_id": jobID})
}

type LookupResults struct {
	Shows       []ShowResult `json:"shows"`
	Source      string       `json:"source"`
	Attribution string       `json:"attribution,omitempty"`
}
