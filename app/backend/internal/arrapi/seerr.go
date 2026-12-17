package arrapi

// The Seerr API (/seerr/) answers request apps that speak the Seerr API.
// It is not an arr side: each person's app sends their own HolyArrs API
// key, so every request is theirs. It lives beside /sonarr/ and /radarr/
// because HolyArrs' own API already holds /api/v1/search and friends.

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/accounts"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
	"github.com/HolyArrs/holyarrs/app/backend/internal/requests"
)

// SeerrVersion is the Seerr version the Seerr side's status
// answers; apps check it is recent enough to speak the v1 API.
const SeerrVersion = "2.7.3"

// seerrPrefix is where the side lives: apps take
// http://host:6262/seerr as the server address and add /api/v1.
const seerrPrefix = "/seerr"

type seerr struct {
	store   *database.Store
	inner   func() http.Handler
	asks    *requests.Service
	options func(*http.Request, string) (requests.RequestOptions, error)
}

// Seerr serves request clients through the same gates as native requests.
func Seerr(d Deps) http.Handler {
	h := &seerr{store: d.Store, inner: d.Inner, asks: d.Requests, options: d.Options}
	in := http.NewServeMux()
	in.HandleFunc("GET /seerr/api/v1/status", status)
	in.HandleFunc("GET /seerr/api/v1/settings/public", d.publicSettings)
	in.HandleFunc("GET /seerr/api/v1/auth/me", h.me)
	in.HandleFunc("GET /seerr/api/v1/search", h.search)
	in.HandleFunc("GET /seerr/api/v1/movie/{id}", h.movie)
	in.HandleFunc("GET /seerr/api/v1/tv/{id}", h.tv)
	in.HandleFunc("GET /seerr/api/v1/request", h.listRequests)
	in.HandleFunc("GET /seerr/api/v1/request/{id}", h.getRequest)
	in.HandleFunc("POST /seerr/api/v1/request", h.makeRequest)
	in.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = strings.TrimSuffix(r.URL.Path, "/"), ""
		in.ServeHTTP(w, r2)
	})
}

func status(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"version": SeerrVersion, "commitTag": "holyarrs", "updateAvailable": false, "commitsBehind": 0, "restartRequired": false})
}

func (d Deps) publicSettings(w http.ResponseWriter, r *http.Request) {
	enabled := func(kind string) bool {
		return d.Requests != nil && (d.KindOn == nil || d.KindOn(kind)) && d.Requests.FourKEnabled(r.Context(), kind)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized": true, "applicationTitle": "HolyArrs", "applicationUrl": "", "hideAvailable": false,
		"localLogin": false, "movie4kEnabled": enabled("movie"), "series4kEnabled": enabled("show"), "region": "", "originalLanguage": "",
		"mediaServerType":        4, // not configured: HolyArrs is not the media server
		"partialRequestsEnabled": true, "cacheImages": false, "vapidPublic": "", "enablePushRegistration": false,
		"locale": "en", "emailEnabled": false,
	})
}

// Seerr uses separate bits for auto-approval of each media type and quality.
const (
	seerrRequest   = 32 | 262144 | 524288
	seerrRequest4K = 1024 | 2048 | 4096
	autoMovies     = 256
	autoShows      = 512
	autoMovies4K   = 65536
	autoShows4K    = 131072
)

func typeBits(movie, tv bool, both, movieOnly, tvOnly int) int {
	switch {
	case movie && tv:
		return both
	case movie:
		return movieOnly
	case tv:
		return tvOnly
	default:
		return 0
	}
}

func permissions(c webserver.Caller, movie, tv requests.RequestOptions) int {
	bits := 0
	if c.Has(webserver.PermApprove) {
		bits = 16384
	}
	if !accounts.CanSubmitRequests(c) {
		return bits
	}
	bits |= typeBits(movie.Standard != "", tv.Standard != "", seerrRequest, 262144, 524288)
	bits |= typeBits(movie.FourK, tv.FourK, seerrRequest4K, 2048, 4096)
	bits |= typeBits(movie.Auto, tv.Auto, 128|autoMovies|autoShows, autoMovies, autoShows)
	bits |= typeBits(movie.AutoFourK, tv.AutoFourK, 32768|autoMovies4K|autoShows4K, autoMovies4K, autoShows4K)
	return bits
}

func (h *seerr) caller(r *http.Request) seerrUser {
	c, _ := webserver.From(r.Context())
	name := c.Name
	if h.store != nil {
		name = accounts.CallerDisplayName(r.Context(), h.store.Read())
	}
	return seerrUser{ID: c.UserID, Username: c.Name, DisplayName: name, UserType: 2}
}

func (h *seerr) me(w http.ResponseWriter, r *http.Request) {
	c, ok := webserver.From(r.Context())
	if !ok {
		message(w, 401, "API key required")
		return
	}
	var movie, tv requests.RequestOptions
	if accounts.CanSubmitRequests(c) && h.options != nil {
		var err error
		movie, err = h.options(r, "movie")
		if err == nil {
			tv, err = h.options(r, "show")
		}
		if err != nil {
			webserver.Internal(w, "arrapi", err)
			return
		}
	}
	bits := permissions(c, movie, tv)
	me := h.caller(r)
	me.Permissions = &bits
	writeJSON(w, 200, me)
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
