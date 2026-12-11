package arrapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// Download clients are HolyArrs' Downloaders, shown the way the old apps
// list theirs. Usenet tools such as InfiniDysk read the list to find
// themselves among an Arr's SABnzbd clients. The list is read only.
// Plugin Downloaders have no address the old apps could show, so they are
// left out.

// addressOf splits a Downloader's address into its URL and port, with
// the scheme's own port when it names none.
func addressOf(d domain.Downloader) (*url.URL, int) {
	u, _ := url.Parse(d.URL)
	if u == nil {
		u = &url.URL{}
	}
	port, _ := strconv.Atoi(u.Port())
	if port == 0 {
		port = map[string]int{"https": 443, "http": 80}[u.Scheme]
	}
	return u, port
}

// clientNames maps a Downloader's adapter to the old apps' implementation.
var clientNames = map[string]string{"sabnzbd": "Sabnzbd", "nzbget": "Nzbget", "qbittorrent": "QBittorrent",
	"transmission": "Transmission", "deluge": "Deluge", "rtorrent": "RTorrent", "aria2": "Aria2"}

// listDownloadClients answers GET /downloadclient.
func (h *handler) listDownloadClients(w http.ResponseWriter, r *http.Request) {
	dls, err := database.Select[domain.Downloader](r.Context(), h.Store.Read(), "downloaders", "removed = 0 AND adapter NOT LIKE 'plugin%' ORDER BY id")
	if err != nil {
		internalError(w, err)
		return
	}
	out := []map[string]any{}
	for _, d := range dls {
		out = append(out, h.downloadClient(d))
	}
	writeJSON(w, http.StatusOK, out)
}

// getDownloadClient answers GET /downloadclient/{id}.
func (h *handler) getDownloadClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var d domain.Downloader
	err := database.Get(r.Context(), h.Store.Read(), "downloaders", id, &d)
	if errors.Is(err, database.ErrNotFound) || err == nil && (d.Removed || strings.HasPrefix(d.Adapter, "plugin")) {
		notFound(w)
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.downloadClient(d))
}

// downloadClient is one Downloader as the old apps answer a download
// client. The key is masked, as theirs is.
func (h *handler) downloadClient(d domain.Downloader) map[string]any {
	impl := clientNames[d.Adapter]
	u, port := addressOf(d)
	kind, catField := "show", "tvCategory"
	if h.side == "radarr" {
		kind, catField = "movie", "movieCategory"
	}
	field := func(name string, v any) map[string]any { return map[string]any{"name": name, "value": v} }
	fields := []map[string]any{field("host", u.Hostname()), field("port", port), field("useSsl", u.Scheme == "https"),
		field("urlBase", strings.TrimSuffix(u.Path, "/")), field(catField, d.CategoryFor(kind))}
	if d.Username != "" {
		fields = append(fields, field("username", d.Username))
	}
	if d.SecretRef != nil {
		key := "apiKey"
		if d.Protocol == "torrent" || d.Adapter == "nzbget" {
			key = "password"
		}
		fields = append(fields, field(key, "********"))
	}
	protocol := "usenet"
	if d.Protocol == "torrent" {
		protocol = "torrent"
	}
	return map[string]any{"id": d.ID, "name": d.Name, "enable": d.State != "disabled", "protocol": protocol, "priority": max(d.Priority, 1),
		"removeCompletedDownloads": d.AfterImport == "remove", "removeFailedDownloads": true, "implementation": impl,
		"implementationName": impl, "configContract": impl + "Settings", "fields": fields, "tags": []int64{}}
}

// testDownloadClient answers POST /downloadclient/test: HolyArrs checks
// the Downloader at the address sent, as its own Test does. InfiniDysk
// confirms a client is itself this way: it changes only the URL base and
// watches for the call. The Downloader's key goes only to its own host
// and port; the client itself is not changed.
func (h *handler) testDownloadClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		ID     int64 `json:"id"`
		Fields []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"fields"`
	}
	if !decode(w, r, &in) {
		return
	}
	var d domain.Downloader
	err := database.Get(ctx, h.Store.Read(), "downloaders", in.ID, &d)
	if errors.Is(err, database.ErrNotFound) || err == nil && (d.Removed || strings.HasPrefix(d.Adapter, "plugin")) {
		refuse(w, failure{PropertyName: "Id", ErrorMessage: "Only a Downloader HolyArrs has can be tested here; add Downloaders in HolyArrs", AttemptedValue: in.ID})
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	f := map[string]string{}
	for _, x := range in.Fields {
		if x.Value != nil {
			f[x.Name] = fmt.Sprint(x.Value)
		}
	}
	saved, port := addressOf(d)
	scheme := "http"
	if f["useSsl"] == "true" {
		scheme = "https"
	}
	if f["host"] != saved.Hostname() || f["port"] != strconv.Itoa(port) || scheme != saved.Scheme {
		refuse(w, failure{PropertyName: "Host", ErrorMessage: "HolyArrs tests a Downloader only at its own host and port", AttemptedValue: f["host"]})
		return
	}
	if h.Downloads == nil || h.Downloads() == nil {
		message(w, http.StatusServiceUnavailable, "Downloads are not running in HolyArrs right now.")
		return
	}
	d.URL = (&url.URL{Scheme: scheme, Host: saved.Host, Path: "/" + strings.Trim(f["urlBase"], "/")}).String()
	e, err := h.Downloads().EngineFor(ctx, d)
	if err == nil {
		_, err = e.Health(ctx)
	}
	if err != nil {
		refuse(w, failure{ErrorMessage: "Unable to connect to " + d.Name + ": " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
