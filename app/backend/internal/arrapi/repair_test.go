package arrapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/jobs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

// The calls InfiniDysk makes when a file it holds loses articles: it finds
// itself among the download clients, finds the import by download id and
// the file's path, then marks the grab failed so a replacement is searched.
func TestRepairOfAnImportedFile(t *testing.T) {
	r := newPhoneRig(t)
	ctx := context.Background()
	title, items := r.show("Lab Show", "1", true, 2, func(int) string { return "" })
	s1, s2 := r.slotOf(items[0]), r.slotOf(items[1])
	rel := r.release(nil, "Lab.Show.S01.1080p.WEB-GRP", "chosen", true, []int64{s1, s2}, "", "")
	secret := r.exec(`INSERT INTO secrets (created_at, created_by, updated_at, updated_by, kind, value) VALUES (?, '{}', ?, '{}', 'downloader', 'x')`, pinStamp, pinStamp)
	dl := r.exec(`INSERT INTO downloaders (created_at, created_by, updated_at, updated_by, name, adapter, protocol, url, category_shows, secret_ref)
		VALUES (?, '{}', ?, '{}', 'InfiniDysk', 'sabnzbd', 'usenet', 'http://infinidysk:8080/sab/', 'tv', ?)`, pinStamp, pinStamp, secret)
	down := r.exec(`INSERT INTO downloads (created_at, created_by, updated_at, updated_by, downloader_id, slot_ids, external_id, progress, state, started_by)
		VALUES (?, '{}', ?, '{}', ?, ?, 'SABnzbd_nzo_abc', 1, 'cleaned', '{}')`, pinStamp, pinStamp, dl, fmt.Sprintf("[%d,%d]", s1, s2))

	add := func(kind string, data map[string]any) int64 {
		t.Helper()
		e := &domain.Event{Actor: domain.System, Kind: kind, TitleID: &title, SlotID: &s1, DownloadID: &down, Summary: kind, Data: data}
		if err := r.st.AddEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	grab := add("download_sent", map[string]any{"release_id": rel, "release": "Lab.Show.S01.1080p.WEB-GRP"})
	root := "/content/tv/Lab.Show.S01"
	add("import_done", map[string]any{"from": root, "paths": []map[string]string{
		{"from": root + "/e1.mkv", "to": "/tv/Lab Show/S01E01.mkv", "slots": fmt.Sprint(s1)},
		{"from": root + "/e2.mkv", "to": "/tv/Lab Show/S01E02.mkv", "slots": fmt.Sprint(s2)},
		{"from": root + "/sample.mkv", "to": "/tv/x", "slots": ""},
	}})

	// It finds itself as a SABnzbd client, its key masked.
	code, b := r.call("sonarr", "GET", "downloadclient", "")
	if code != 200 || !strings.Contains(string(b), `"implementation":"Sabnzbd"`) {
		t.Fatalf("downloadclient: %d %s", code, b)
	}
	for _, want := range []string{`{"name":"host","value":"infinidysk"}`, `{"name":"port","value":8080}`, `{"name":"urlBase","value":"/sab"}`,
		`{"name":"tvCategory","value":"tv"}`, `{"name":"apiKey","value":"********"}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("downloadclient: want %s in %s", want, b)
		}
	}
	if code, _ := r.call("sonarr", "GET", fmt.Sprintf("downloadclient/%d", dl), ""); code != 200 {
		t.Errorf("downloadclient/{id}: %d", code)
	}
	if code, _ := r.call("sonarr", "GET", "downloadclient/999", ""); code != 404 {
		t.Errorf("unknown downloadclient: %d, want 404", code)
	}

	// One import row per file, found by download id; the sample has none.
	code, b = r.call("sonarr", "GET", "history?downloadId=sabnzbd_nzo_abc&eventType=3&pageSize=1000", "")
	var page struct {
		Records []struct {
			EpisodeID, SeriesID int64
			DownloadID          string
			Data                map[string]string
		}
	}
	if err := json.Unmarshal(b, &page); code != 200 || err != nil {
		t.Fatalf("history: %d %s", code, b)
	}
	if len(page.Records) != 2 {
		t.Fatalf("history: %d rows, want 2: %s", len(page.Records), b)
	}
	got := map[string]int64{}
	for _, x := range page.Records {
		got[x.Data["droppedPath"]] = x.EpisodeID
	}
	if got[root+"/e1.mkv"] != items[0] || got[root+"/e2.mkv"] != items[1] {
		t.Errorf("rows by file = %v, want episodes %v", got, items)
	}
	if _, b := r.call("sonarr", "GET", "history?downloadId=other&eventType=3", ""); strings.Contains(string(b), "droppedPath") {
		t.Errorf("another download id must not match: %s", b)
	}

	// An older pack import kept no episode per file: no file row, so no
	// tool can be pointed at the wrong episode.
	old := r.exec(`INSERT INTO downloads (created_at, created_by, updated_at, updated_by, downloader_id, slot_ids, external_id, progress, state, started_by)
		VALUES (?, '{}', ?, '{}', ?, '[]', 'SABnzbd_nzo_old', 1, 'cleaned', '{}')`, pinStamp, pinStamp, dl)
	e := &domain.Event{Actor: domain.System, Kind: "import_done", TitleID: &title, SlotID: &s1, DownloadID: &old, Summary: "old", Data: map[string]any{
		"from": "/content/tv/Old", "slot_ids": []int64{s1, s2}, "paths": []map[string]string{{"from": "/content/tv/Old/e1.mkv", "to": "/tv/a.mkv"}}}}
	if err := r.st.AddEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, b := r.call("sonarr", "GET", "history?downloadId=SABnzbd_nzo_old&eventType=3", ""); strings.Contains(string(b), "e1.mkv") ||
		!strings.Contains(string(b), `"droppedPath":"/content/tv/Old"`) {
		t.Errorf("older pack import: %s", b)
	}

	// A partly done import lists only the files it placed.
	part := r.exec(`INSERT INTO downloads (created_at, created_by, updated_at, updated_by, downloader_id, slot_ids, external_id, progress, state, started_by)
		VALUES (?, '{}', ?, '{}', ?, '[]', 'SABnzbd_nzo_part', 1, 'cleaned', '{}')`, pinStamp, pinStamp, dl)
	pr := "/content/tv/Part"
	e = &domain.Event{Actor: domain.System, Kind: "import_partly_done", TitleID: &title, SlotID: &s1, DownloadID: &part, Summary: "part", Data: map[string]any{
		"from": pr, "slot_ids": []int64{s1, s2},
		"paths":  []map[string]string{{"from": pr + "/e1.mkv", "to": "/tv/1.mkv", "slots": fmt.Sprint(s1)}, {"from": pr + "/e2.mkv", "to": "/tv/2.mkv", "slots": fmt.Sprint(s2)}},
		"result": []map[string]string{{"source_file": pr + "/e1.mkv", "outcome": "placed"}, {"source_file": pr + "/e2.mkv", "outcome": "failed"}}}}
	if err := r.st.AddEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, b := r.call("sonarr", "GET", "history?downloadId=SABnzbd_nzo_part&eventType=3", ""); !strings.Contains(string(b), pr+"/e1.mkv") ||
		strings.Contains(string(b), pr+"/e2.mkv") {
		t.Errorf("partly done import: want e1 only: %s", b)
	}

	// Marking the grab failed turns its release down and searches both episodes.
	if code, b := r.call("sonarr", "POST", fmt.Sprintf("history/failed/%d", grab), "{}"); code != 200 {
		t.Fatalf("history/failed: %d %s", code, b)
	}
	var state string
	var searches int
	_ = r.st.Read().QueryRow("SELECT state FROM releases WHERE id = ?", rel).Scan(&state)
	_ = r.st.Read().QueryRow("SELECT count(*) FROM jobs WHERE kind = ?", jobs.KindSearchSlot).Scan(&searches)
	if state != "turned_down" || searches != 2 {
		t.Errorf("after history/failed: release %s, %d searches; want turned_down, 2", state, searches)
	}
	// The queued searches show as EpisodeSearch with their episodes, as
	// InfiniDysk waits for one; the Radarr side does not list them.
	if _, b := r.call("sonarr", "GET", "command", ""); !strings.Contains(string(b), `"name":"EpisodeSearch"`) ||
		!strings.Contains(string(b), fmt.Sprintf(`"episodeIds":[%d]`, items[0])) || !strings.Contains(string(b), `"status":"queued"`) {
		t.Errorf("command list: %s", b)
	}
	if _, b := r.call("radarr", "GET", "command", ""); strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("radarr command list: %s", b)
	}
	if code, _ := r.call("radarr", "POST", fmt.Sprintf("history/failed/%d", grab), "{}"); code != 404 {
		t.Errorf("a show's grab on the Radarr side: %d, want 404", code)
	}
	if code, _ := r.call("sonarr", "POST", "history/failed/99999", "{}"); code != 404 {
		t.Errorf("unknown grab: %d, want 404", code)
	}
}

// A grab whose download still runs fails the way the Downloads page fails it.
func TestFailingARunningGrab(t *testing.T) {
	r := newPhoneRig(t)
	ctx := context.Background()
	title, items := r.show("Lab Show", "1", true, 1, func(int) string { return "" })
	s1 := r.slotOf(items[0])
	rel := r.release(nil, "Lab.Show.S01E01.1080p.WEB-GRP", "chosen", true, []int64{s1}, "", "")
	dl := r.exec(`INSERT INTO downloaders (created_at, created_by, updated_at, updated_by, name, adapter, protocol, url)
		VALUES (?, '{}', ?, '{}', 'sab', 'sabnzbd', 'usenet', 'http://sab:8080')`, pinStamp, pinStamp)
	down := r.exec(`INSERT INTO downloads (created_at, created_by, updated_at, updated_by, downloader_id, slot_ids, external_id, progress, state, started_by)
		VALUES (?, '{}', ?, '{}', ?, ?, 'nzo_run', 0.5, 'downloading', '{}')`, pinStamp, pinStamp, dl, fmt.Sprintf("[%d]", s1))
	e := &domain.Event{Actor: domain.System, Kind: "download_sent", TitleID: &title, SlotID: &s1, DownloadID: &down, Summary: "sent",
		Data: map[string]any{"release_id": rel}}
	if err := r.st.AddEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	if code, b := r.call("sonarr", "POST", fmt.Sprintf("history/failed/%d", e.ID), "{}"); code != 200 {
		t.Fatalf("history/failed: %d %s", code, b)
	}
	var state string
	_ = r.st.Read().QueryRow("SELECT state FROM downloads WHERE id = ?", down).Scan(&state)
	if state != "failed" {
		t.Errorf("download state = %s, want failed", state)
	}
}

// The other calls of a repair: the episodes of a file, the Radarr side's
// clients, and a grab that names no episode.
func TestRepairEdges(t *testing.T) {
	r := newPhoneRig(t)
	ctx := context.Background()
	title, items := r.show("Lab Show", "1", true, 2, func(int) string { return "" })
	file := r.exec(`INSERT INTO files (created_at, created_by, updated_at, updated_by, version_id, relative_path, added_at, origin, placed_by)
		SELECT ?, '{}', ?, '{}', version_id, 'a.mkv', ?, 'imported', 'move' FROM slots WHERE item_id = ?`, pinStamp, pinStamp, pinStamp, items[1])
	r.exec("UPDATE slots SET state = 'in_library', file_id = ? WHERE item_id = ?", file, items[1])
	code, b := r.call("sonarr", "GET", fmt.Sprintf("episode?episodeFileId=%d", file), "")
	if code != 200 || !strings.Contains(string(b), fmt.Sprintf(`"id":%d`, items[1])) || strings.Contains(string(b), fmt.Sprintf(`"id":%d,`, items[0])) {
		t.Errorf("episode?episodeFileId: %d %s", code, b)
	}
	if _, b := r.call("sonarr", "GET", "episode?episodeFileId=99999", ""); strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("unknown file: %s", b)
	}

	r.exec(`INSERT INTO downloaders (created_at, created_by, updated_at, updated_by, name, adapter, protocol, url, category, category_movies, state)
		VALUES (?, '{}', ?, '{}', 'sab', 'sabnzbd', 'usenet', 'https://sab.example', 'all', 'films', 'disabled')`, pinStamp, pinStamp)
	plugin := r.exec(`INSERT INTO downloaders (created_at, created_by, updated_at, updated_by, name, adapter, protocol, url)
		VALUES (?, '{}', ?, '{}', 'plug', 'plugin-usenet', 'usenet', 'plugin://7')`, pinStamp, pinStamp)
	_, b = r.call("radarr", "GET", "downloadclient", "")
	for _, want := range []string{`{"name":"movieCategory","value":"films"}`, `"enable":false`, `{"name":"port","value":443}`, `{"name":"useSsl","value":true}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("radarr downloadclient: want %s in %s", want, b)
		}
	}
	if strings.Contains(string(b), "plug") {
		t.Errorf("a plugin Downloader is listed: %s", b)
	}
	if code, _ := r.call("radarr", "GET", fmt.Sprintf("downloadclient/%d", plugin), ""); code != 404 {
		t.Errorf("plugin downloadclient/{id}: %d, want 404", code)
	}

	// A grab that names no episode is refused before its release is turned down.
	rel := r.release(nil, "Lab.Show.1080p", "chosen", true, []int64{}, "", "")
	e := &domain.Event{Actor: domain.System, Kind: "download_sent", TitleID: &title, Summary: "sent", Data: map[string]any{"release_id": rel}}
	if err := r.st.AddEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	if code, b := r.call("sonarr", "POST", fmt.Sprintf("history/failed/%d", e.ID), "{}"); code != 409 {
		t.Errorf("grab with no episode: %d %s, want 409", code, b)
	}
	var state string
	if err := r.st.Read().QueryRow("SELECT state FROM releases WHERE id = ?", rel).Scan(&state); err != nil || state != "chosen" {
		t.Errorf("release state %q (%v), want chosen", state, err)
	}
}

// InfiniDysk confirms a client is itself by having the Arr test it with a
// marker in the URL base: the keyed call must arrive there, and only at the
// Downloader's own host and port.
func TestDownloadClientTestReachesTheDownloader(t *testing.T) {
	r := newPhoneRig(t)
	var hits []string
	sab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		hits = append(hits, q.URL.Path+"?"+q.URL.Query().Get("mode"))
		fmt.Fprint(w, `{"version":"4.5.0","queue":{"slots":[]}}`)
	}))
	defer sab.Close()
	u, _ := url.Parse(sab.URL)
	dl := r.exec(`INSERT INTO downloaders (created_at, created_by, updated_at, updated_by, name, adapter, protocol, url, allow_local_network)
		VALUES (?, '{}', ?, '{}', 'InfiniDysk', 'sabnzbd', 'usenet', ?, 1)`, pinStamp, pinStamp, sab.URL+"/sab")
	body := func(host string) string {
		return fmt.Sprintf(`{"id":%d,"implementation":"Sabnzbd","fields":[{"name":"host","value":%q},{"name":"port","value":%s},
			{"name":"useSsl","value":false},{"name":"urlBase","value":"/sab/mark123"},{"name":"apiKey","value":"********"}]}`, dl, host, u.Port())
	}
	if code, b := r.call("sonarr", "POST", "downloadclient/test", body(u.Hostname())); code != 200 {
		t.Fatalf("test: %d %s", code, b)
	}
	if !slices.Contains(hits, "/sab/mark123/api?queue") {
		t.Errorf("the keyed call did not reach the marked URL base: %v", hits)
	}
	hits = nil
	if code, _ := r.call("sonarr", "POST", "downloadclient/test", body("elsewhere.example")); code != 400 || len(hits) != 0 {
		t.Errorf("another host: %d, calls %v; want 400 and none", code, hits)
	}
	if code, _ := r.call("sonarr", "POST", "downloadclient/test", `{"id":999,"fields":[]}`); code != 400 {
		t.Errorf("unknown Downloader: %d, want 400", code)
	}
}
