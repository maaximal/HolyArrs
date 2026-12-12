package health

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/logs"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
)

// route: GET /api/v1/settings/ui
// route: PUT /api/v1/settings/ui
// The old trailer tool's update switch is gone from the answer. An older
// page that still sends it is answered as usual and the switch is ignored:
// nothing is stored for it and the other fields still save.
func TestUISettingsOldUpdateSwitchIgnored(t *testing.T) {
	t.Parallel()
	st, err := database.Open(t.TempDir(), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := http.NewServeMux()
	(&UIHandlers{Store: st, Actor: func(*http.Request) domain.Actor { return domain.System }}).Routes(m)
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	do := func(t *testing.T, method, url, body string, want int) []byte {
		t.Helper()
		req, _ := http.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, url, resp.StatusCode, want, b)
		}
		return b
	}
	path := srv.URL + "/api/v1/settings/ui"
	if b := string(do(t, "GET", path, "", 200)); strings.Contains(b, "keep_ytdlp_updated") {
		t.Fatalf("old switch answered %s", b)
	}
	for _, body := range []string{`{"keep_ytdlp_updated":false,"autoplay_trailers":false}`, `{"keep_ytdlp_updated":"yes"}`} {
		b := do(t, "PUT", path, body, 200)
		var got map[string]any
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if _, ok := got["keep_ytdlp_updated"]; ok {
			t.Fatalf("old switch answered after PUT %s", b)
		}
		if got["autoplay_trailers"] != false {
			t.Fatalf("other fields not saved beside it %s", b)
		}
	}
	var n int
	if err := st.Read().QueryRow("SELECT COUNT(*) FROM settings WHERE grp = 'this_app' AND key = 'ytdlp_auto_update'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("old switch stored: %d %v", n, err)
	}
}

func TestDiscreetSigninSetting(t *testing.T) {
	t.Parallel()
	st, err := database.Open(t.TempDir(), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &UIHandlers{Store: st, Actor: func(*http.Request) domain.Actor { return domain.System }}
	if DiscreetSigninOn(t.Context(), st) {
		t.Fatal("discreet sign-in should be opt-in")
	}
	for _, step := range []struct {
		body string
		want bool
	}{
		{`{"discreet_signin":true}`, true},
		{`{"signin_library_art":true}`, true},
		{`{"discreet_signin":false}`, false},
	} {
		w := httptest.NewRecorder()
		h.put(w, httptest.NewRequest("PUT", "/api/v1/settings/ui", strings.NewReader(step.body)))
		var got UISettings
		if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || got.DiscreetSignin != step.want {
			t.Fatalf("PUT %s returned %d %s, want discreet_signin=%t", step.body, w.Code, w.Body, step.want)
		}
		if DiscreetSigninOn(t.Context(), st) != step.want {
			t.Fatalf("PUT %s did not persist discreet_signin=%t", step.body, step.want)
		}
	}
	if !SigninLibraryArtOn(t.Context(), st) {
		t.Fatal("discreet sign-in changed the stored artwork preference")
	}
}

// route: PUT /api/v1/settings/ui
// The log level saves for the owner as one of error, warn, info or verbose,
// answers back as that word and is put in force; anything else is refused
// with nothing saved, and a non-owner is refused too. A page that never
// sends it keeps info.
func TestUISettingsLogLevel(t *testing.T) {
	st, err := database.Open(t.TempDir(), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(); logs.SetLevel("info") })
	if got := UISettingsOf(t.Context(), st).LogLevel; got != "info" {
		t.Fatalf("default %q", got)
	}
	h := &UIHandlers{Store: st, Actor: func(*http.Request) domain.Actor { return domain.System }}
	put := func(role, body string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/api/v1/settings/ui", strings.NewReader(body))
		r = r.WithContext(webserver.ContextWith(r.Context(), webserver.Caller{UserID: 1, Role: role}))
		m := http.NewServeMux()
		h.Routes(m)
		m.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, _ := put(webserver.RoleOwner, `{"autoplay_trailers":false}`); code != 200 || logs.CurrentLevel() != "info" {
		t.Fatalf("a page that does not send it: %d, level %s", code, logs.CurrentLevel())
	}
	for _, want := range []string{"verbose", "error", "warn", "info"} {
		code, body := put(webserver.RoleOwner, `{"log_level":"`+want+`"}`)
		if code != 200 || !strings.Contains(body, `"log_level":"`+want+`"`) || logs.CurrentLevel() != want {
			t.Fatalf("%s: %d %s, in force %s", want, code, body, logs.CurrentLevel())
		}
	}
	put(webserver.RoleOwner, `{"log_level":"error"}`)
	for _, bad := range []string{`{"log_level":"loud"}`, `{"log_level":""}`} {
		if code, _ := put(webserver.RoleOwner, bad); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if code, _ := put("user", `{"log_level":"verbose"}`); code != http.StatusForbidden {
		t.Fatalf("non-owner: %d", code)
	}
	if got := UISettingsOf(t.Context(), st).LogLevel; got != "error" || logs.CurrentLevel() != "error" {
		t.Fatalf("refused changes altered it: %q / %s", got, logs.CurrentLevel())
	}
}

// route: PUT /api/v1/settings/ui
// "Skip the fade on long pages" is on until turned off, and saves both ways.
func TestSkipLongPageFadeSetting(t *testing.T) {
	t.Parallel()
	st, err := database.Open(t.TempDir(), database.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &UIHandlers{Store: st, Actor: func(*http.Request) domain.Actor { return domain.System }}
	if !UISettingsOf(t.Context(), st).SkipLongPageFade {
		t.Fatal("skipping the fade on long pages should be on by default")
	}
	for _, step := range []struct {
		body string
		want bool
	}{
		{`{"skip_long_page_fade":false}`, false},
		{`{"autoplay_trailers":false}`, false},
		{`{"skip_long_page_fade":true}`, true},
	} {
		w := httptest.NewRecorder()
		h.put(w, httptest.NewRequest("PUT", "/api/v1/settings/ui", strings.NewReader(step.body)))
		var got UISettings
		if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil || got.SkipLongPageFade != step.want {
			t.Fatalf("PUT %s returned %d %s, want skip_long_page_fade=%t", step.body, w.Code, w.Body, step.want)
		}
	}
}
