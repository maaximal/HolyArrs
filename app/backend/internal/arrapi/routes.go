package arrapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/secrets"
	"github.com/HolyArrs/holyarrs/app/backend/internal/downloads"
	"github.com/HolyArrs/holyarrs/app/backend/internal/library"
	"github.com/HolyArrs/holyarrs/app/backend/internal/metadata"
	"github.com/HolyArrs/holyarrs/app/backend/internal/requests"
	"github.com/HolyArrs/holyarrs/app/backend/internal/sources"
)

// The versions each side reports. Seerr and Bazarr refuse a major version
// below 4, and Seerr then skips the language profiles. Prowlarr wants at
// least 4.0.4 on the Radarr side.
const (
	SonarrVersion = "4.0.99.0"
	RadarrVersion = "5.0.99.0"
	// LidarrVersion: Prowlarr wants at least 1.0.2 on the Lidarr side.
	LidarrVersion = "2.0.99.0"
)

// AppName is the instance name in the status answer.
const AppName = "HolyArrs"

// oldAppNames are the app names each side answers in its status, because
// Pulsarr refuses a server whose name is not the old app's.
var oldAppNames = map[string]string{"sonarr": "Sonarr", "radarr": "Radarr", "lidarr": "Lidarr"}

// bodyMax caps a request body. A show sent back with every season and
// picture stays far below it.
const bodyMax = 1 << 20

// Deps holds what the adapter reads and calls.
type Deps struct {
	Store    *database.Store
	Library  *library.Service
	Metadata metadata.Provider
	Queue    *jobs.Queue
	// DeleteFiles reports whether a delete from an app may take the files
	// too. It is a setting and off by default. Nil never takes files.
	DeleteFiles func(context.Context) bool
	// Picture sends one picture for the covers route. src is a stored
	// poster ("poster:<cache name>") or a wide picture's address, which is
	// fetched once into the artwork cache. When px > 0 the poster is at
	// most px pixels a side. The adapter never fetches anything itself, so
	// nil answers 404.
	Picture func(w http.ResponseWriter, r *http.Request, src string, px int)
	// Secrets keeps the keys of the Sources Prowlarr writes. Nil refuses
	// any key.
	Secrets *secrets.Vault
	// SourceSaved and SourceRemoved tell the rest of the app when Prowlarr
	// writes or removes a Source. Nil does nothing.
	SourceSaved   func(domain.Source)
	SourceRemoved func(id int64)
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Search sends a Release picked from a hand search and reads the
	// Turned down list, as the app's own screens do. Nil refuses a grab
	// and lists nothing turned down.
	Search *sources.Searcher
	// Downloads removes downloads as the Downloads page does. Nil, or nil
	// returned, refuses a removal.
	Downloads func() *downloads.Manager
	// Inner returns the route chain below sign-in, which the Seerr side
	// calls as the key's maker. Nil, or nil returned, answers 503.
	Inner      func() http.Handler
	Requests   *requests.Service
	RequestsOn func() bool
	KindOn     func(string) bool
	Options    func(*http.Request, string) (requests.RequestOptions, error)
	// SearchWait is how long a hand search waits for its results. Zero
	// means 90 seconds.
	SearchWait time.Duration
}

type handler struct {
	Deps
	side    string // sonarr, radarr or lidarr (seerr has its own handler)
	version string
}

func (h *handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Sonarr serves the Sonarr side. The outer mux hands it every request
// under /sonarr/.
func Sonarr(d Deps) http.Handler {
	h := &handler{Deps: d, side: "sonarr", version: SonarrVersion}
	mux := http.NewServeMux()
	h.common(mux)
	mux.HandleFunc("GET /languageprofile", h.languageProfiles)
	mux.HandleFunc("GET /series", h.listSeries)
	mux.HandleFunc("GET /series/lookup", h.lookupSeries)
	mux.HandleFunc("GET /series/{id}", h.getSeries)
	mux.HandleFunc("POST /series", h.addSeries)
	mux.HandleFunc("PUT /series", h.putSeries)
	mux.HandleFunc("PUT /series/{id}", h.putSeries)
	mux.HandleFunc("DELETE /series/{id}", h.deleteTitle)
	mux.HandleFunc("POST /series/import", h.importSeries)
	mux.HandleFunc("PUT /series/editor", h.putEditor)
	mux.HandleFunc("DELETE /series/editor", h.deleteEditor)
	mux.HandleFunc("POST /seasonpass", h.seasonPass)
	mux.HandleFunc("GET /episode", h.listEpisodes)
	mux.HandleFunc("GET /episodefile", h.episodeFiles)
	mux.HandleFunc("GET /episodefile/{id}", h.episodeFile)
	mux.HandleFunc("DELETE /episodefile/{id}", h.deleteEpisodeFile)
	mux.HandleFunc("PUT /episode/monitor", h.monitorEpisodes)
	mux.HandleFunc("GET /episode/{id}", h.getEpisode)
	mux.HandleFunc("PUT /episode/{id}", h.putEpisode)
	mux.HandleFunc("GET /history/series", h.titleHistory)
	mux.HandleFunc("GET /wanted/missing", h.missingEpisodes)
	mux.HandleFunc("GET /calendar", h.calendarEpisodes)
	mux.HandleFunc("GET /importlistexclusion/paged", h.neverAddPage)
	return h.serve(mux)
}

// Radarr serves the Radarr side, under /radarr/.
func Radarr(d Deps) http.Handler {
	h := &handler{Deps: d, side: "radarr", version: RadarrVersion}
	mux := http.NewServeMux()
	h.common(mux)
	mux.HandleFunc("GET /movie", h.listMovies)
	mux.HandleFunc("GET /movie/lookup", h.lookupMovies)
	mux.HandleFunc("GET /movie/lookup/tmdb", h.lookupMovieByID("tmdb"))
	mux.HandleFunc("GET /movie/lookup/imdb", h.lookupMovieByID("imdb"))
	mux.HandleFunc("GET /movie/{id}", h.getMovie)
	mux.HandleFunc("POST /movie", h.addMovie)
	mux.HandleFunc("PUT /movie", h.putMovie)
	mux.HandleFunc("PUT /movie/{id}", h.putMovie)
	mux.HandleFunc("DELETE /movie/{id}", h.deleteTitle)
	mux.HandleFunc("POST /movie/import", h.importMovies)
	mux.HandleFunc("PUT /movie/editor", h.putEditor)
	mux.HandleFunc("DELETE /movie/editor", h.deleteEditor)
	mux.HandleFunc("GET /exclusions/paged", h.neverAddPage)
	mux.HandleFunc("GET /wanted/missing", h.missingMovies)
	mux.HandleFunc("GET /history/movie", h.titleHistory)
	mux.HandleFunc("GET /moviefile", h.movieFiles)
	mux.HandleFunc("GET /moviefile/{id}", h.movieFile)
	mux.HandleFunc("DELETE /moviefile/{id}", h.deleteMovieFile)
	mux.HandleFunc("GET /calendar", h.calendarMovies)
	return h.serve(mux)
}

// Lidarr serves the v1 indexer routes for Prowlarr and the read-only
// Library and queue routes used by Homepage.
func Lidarr(d Deps) http.Handler {
	h := &handler{Deps: d, side: "lidarr", version: LidarrVersion}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /system/status", h.status)
	mux.HandleFunc("GET /artist", h.listArtists)
	mux.HandleFunc("GET /wanted/missing", h.missingAlbums)
	mux.HandleFunc("GET /queue/status", h.queueStatus)
	mux.HandleFunc("GET /indexer", h.listIndexers)
	mux.HandleFunc("GET /indexer/schema", h.indexerSchema)
	mux.HandleFunc("GET /indexer/{id}", h.getIndexer)
	mux.HandleFunc("POST /indexer", h.addIndexer)
	mux.HandleFunc("PUT /indexer/{id}", h.putIndexer)
	mux.HandleFunc("DELETE /indexer/{id}", h.deleteIndexer)
	mux.HandleFunc("POST /indexer/test", h.testIndexer)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })
	return h.serve(mux)
}

// common adds the routes both sides answer.
func (h *handler) common(mux *http.ServeMux) {
	mux.HandleFunc("GET /system/status", h.status)
	mux.HandleFunc("GET /health", h.systemHealth)
	mux.HandleFunc("GET /qualityprofile", h.qualityProfiles)
	mux.HandleFunc("GET /qualityprofile/schema", h.profileSchema)
	mux.HandleFunc("GET /qualityprofile/{id}", h.qualityProfile)
	mux.HandleFunc("POST /qualityprofile", h.addProfile)
	mux.HandleFunc("PUT /qualityprofile/{id}", h.putProfile)
	mux.HandleFunc("DELETE /qualityprofile/{id}", h.deleteProfile)
	mux.HandleFunc("GET /language", h.languages)
	mux.HandleFunc("GET /customformat", h.listFormats)
	mux.HandleFunc("GET /customformat/{id}", h.getFormat)
	mux.HandleFunc("POST /customformat", h.addFormat)
	mux.HandleFunc("PUT /customformat/{id}", h.putFormat)
	mux.HandleFunc("DELETE /customformat/{id}", h.deleteFormat)
	mux.HandleFunc("GET /rootfolder", h.rootFolders)
	mux.HandleFunc("GET /tag", h.listTags)
	mux.HandleFunc("POST /tag", h.addTag)
	mux.HandleFunc("PUT /tag", h.putTag)
	mux.HandleFunc("PUT /tag/{id}", h.putTag)
	mux.HandleFunc("DELETE /tag/{id}", h.removeTag)
	mux.HandleFunc("GET /tag/detail", h.tagDetail)
	mux.HandleFunc("GET /tag/{id}", h.getTag)
	mux.HandleFunc("GET /queue", h.queue)
	mux.HandleFunc("GET /history", h.history)
	mux.HandleFunc("GET /downloadclient", h.listDownloadClients)
	mux.HandleFunc("GET /downloadclient/{id}", h.getDownloadClient)
	mux.HandleFunc("GET /diskspace", h.diskSpace)
	mux.HandleFunc("GET /customfilter", h.customFilters)
	mux.HandleFunc("GET /queue/details", h.queueDetails)
	mux.HandleFunc("GET /queue/status", h.queueStatus)
	mux.HandleFunc("DELETE /queue/bulk", h.removeQueueBulk)
	mux.HandleFunc("DELETE /queue/{id}", h.removeQueue)
	mux.HandleFunc("GET /release", h.releases)
	mux.HandleFunc("POST /release", h.grab)
	mux.HandleFunc("GET /wanted/cutoff", h.cutoffUnmet)
	mux.HandleFunc("GET /blocklist", h.blocklist)
	mux.HandleFunc("DELETE /blocklist/bulk", h.unblockBulk)
	mux.HandleFunc("DELETE /blocklist/{id}", h.unblock)
	mux.HandleFunc("GET /system/task", h.systemTasks)
	mux.HandleFunc("GET /system/task/{id}", h.systemTask)
	mux.HandleFunc("GET /log", h.logPage)
	mux.HandleFunc("GET /update", h.updates)
	mux.HandleFunc("POST /command", h.command)
	mux.HandleFunc("GET /command", h.listCommands)
	mux.HandleFunc("GET /command/{id}", h.getCommand)
	mux.HandleFunc("GET /mediacover/{id}/{file}", h.cover)
	mux.HandleFunc("GET /indexer", h.listIndexers)
	mux.HandleFunc("GET /indexer/schema", h.indexerSchema)
	mux.HandleFunc("GET /indexer/{id}", h.getIndexer)
	mux.HandleFunc("POST /indexer", h.addIndexer)
	mux.HandleFunc("PUT /indexer/{id}", h.putIndexer)
	mux.HandleFunc("DELETE /indexer/{id}", h.deleteIndexer)
	mux.HandleFunc("POST /indexer/test", h.testIndexer)
	mux.HandleFunc("GET /notification", h.listHooks)
	mux.HandleFunc("POST /notification", h.addHook)
	mux.HandleFunc("PUT /notification", h.putHook)
	mux.HandleFunc("PUT /notification/{id}", h.putHook)
	mux.HandleFunc("DELETE /notification/{id}", h.deleteHook)
	mux.HandleFunc("POST /notification/test", h.testHook)
	mux.HandleFunc("GET /notification/schema", h.hookSchema)
	h.configRoutes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })
}

// serve strips the side and /api/v3 from the path and matches the rest in
// lower case, because the old apps match routes in any case and Seerr
// calls /qualityProfile. Covers are also answered right after the side
// (/sonarr/MediaCover/...), since Library answers point there and Bazarr
// fetches them. Every answer carries the version header.
func (h *handler) serve(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Application-Version", h.version)
		rest := strings.ToLower(strings.TrimPrefix(r.URL.Path, "/"+h.side))
		inner, ok := strings.CutPrefix(rest, "/api/"+h.apiVersion()+"/")
		if !ok && strings.HasPrefix(rest, "/mediacover/") {
			inner, ok = rest[1:], true
		}
		if !ok {
			switch rest {
			case "/ping": // phone apps such as Helmarr check the server is up here
				writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
			case "/api": // the API versions on offer
				writeJSON(w, http.StatusOK, map[string]any{"current": h.apiVersion(), "deprecated": []string{}})
			case "/system/status":
				// A page of the old app's own site: it sends the caller to
				// sign in. Helmarr asks for it while it works out the address.
				http.Redirect(w, r, "/login", http.StatusFound) // the URL base layer adds the base
			default:
				// The old apps answer anything else outside their API with a
				// bare 404. Bazarr's first probe (/api/system/status) then
				// falls back to /api/v3. A JSON body would be read as a version.
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		// Bazarr lists with "series/", which means "series".
		if len(inner) > 1 {
			inner = strings.TrimSuffix(inner, "/")
		}
		r2 := new(http.Request)
		*r2 = *r
		u := *r.URL
		u.Path, u.RawPath = "/"+inner, ""
		r2.URL = &u
		mux.ServeHTTP(w, r2)
	})
}

// apiVersion is the API path version: v1 on the Lidarr side, as Lidarr
// has it, v3 on the others.
func (h *handler) apiVersion() string {
	if h.side == "lidarr" {
		return "v1"
	}
	return "v3"
}

// base is this side's address prefix: the URL base, then /sonarr or
// /radarr. Seerr keeps it as the base path from the status answer.
// Location headers leave the URL base out, because the URL base layer
// adds it to every Location on the way out.
func (h *handler) base(ctx context.Context) string { return webserver.URLBaseFrom(ctx) + "/" + h.side }

func actor(r *http.Request) domain.Actor { return webserver.Actor(r.Context()) }

// utc is a time written the old apps' way: UTC, whole seconds, a Z.
type utc time.Time

// MarshalJSON writes the time in UTC with whole seconds and a Z.
func (t utc) MarshalJSON() ([]byte, error) {
	return []byte(`"` + time.Time(t).UTC().Format("2006-01-02T15:04:05Z") + `"`), nil
}

func utcPtr(t *time.Time) *utc {
	if t == nil {
		return nil
	}
	u := utc(*t)
	return &u
}

// zeroDate is the "never" date the old apps send for a title not added.
var zeroDate = utc(time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC))

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// message answers with an error message object.
func message(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"message": msg})
}

func notFound(w http.ResponseWriter) { message(w, http.StatusNotFound, "not found") }

// failure is one failed check of a body. A 400 answer lists them all.
type failure struct {
	PropertyName   string `json:"propertyName"`
	ErrorMessage   string `json:"errorMessage"`
	AttemptedValue any    `json:"attemptedValue"`
	Severity       string `json:"severity"`
	ErrorCode      string `json:"errorCode,omitempty"`
}

func refuse(w http.ResponseWriter, fs ...failure) {
	for i := range fs {
		fs[i].Severity = "error"
	}
	writeJSON(w, http.StatusBadRequest, fs)
}

// decode reads a JSON body into v. Key case does not matter. It returns
// false after sending a 400.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyMax)).Decode(v); err != nil {
		message(w, http.StatusBadRequest, "the body is not valid JSON for this route")
		return false
	}
	return true
}

// query reads a query value in any case of its name, so seriesId and
// seriesid are the same.
func query(r *http.Request, name string) string {
	for k, vs := range r.URL.Query() {
		if strings.EqualFold(k, name) && len(vs) > 0 {
			return vs[0]
		}
	}
	return ""
}

func queryBool(r *http.Request, name string) bool {
	b, _ := strconv.ParseBool(query(r, name))
	return b
}

// pathID reads {id}. It returns false after sending a 404.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		notFound(w)
		return 0, false
	}
	return id, true
}

// title reads a Title of kind. A removed title, one of another kind or a
// missing id gives database.ErrNotFound, so every route answers 404.
// Titles are only marked removed and their ids are never reused, which is
// what lets an app keep the id it was given.
func (h *handler) title(ctx context.Context, id int64, kind string) (mediafiles.Title, error) {
	var t mediafiles.Title
	if err := database.Get(ctx, h.Store.Read(), "titles", id, &t); err != nil {
		return t, err
	}
	if t.Kind != kind || t.State == "removed" {
		return t, database.ErrNotFound
	}
	return t, nil
}

// internalError answers an unexpected failure. The detail goes only to
// the log, so file paths and database text never reach the caller.
func internalError(w http.ResponseWriter, err error) {
	if errors.Is(err, database.ErrNotFound) {
		notFound(w)
		return
	}
	log.Printf("arrapi: %v", err)
	message(w, http.StatusInternalServerError, "something went wrong")
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func ptr[T any](v T) *T { return &v }
