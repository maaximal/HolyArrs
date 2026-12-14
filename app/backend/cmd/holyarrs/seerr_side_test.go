package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// pageInfo, like num, reads a missing field as zero, so a bad answer fails
// the test instead of panicking it.
func pageInfo(out map[string]any) map[string]any {
	m, _ := out["pageInfo"].(map[string]any)
	return m
}

// The Seerr side through the whole app: the switch, its own key (no other
// key), and a request that becomes a real ask. Its key stays a compat key:
// it reaches nothing outside /seerr/.
func TestSeerrSideEndToEnd(t *testing.T) {
	r := newAskRig(t)
	app := func(key, method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, r.srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("X-Api-Key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, out
	}
	keyOf := func(b []byte) string {
		var x struct {
			Key string `json:"key"`
		}
		_ = json.Unmarshal(b, &x)
		return x.Key
	}

	if st, _ := app("whatever", "GET", "/seerr/api/v1/status", ""); st != 404 {
		t.Fatalf("switch off: %d", st)
	}
	r.owner.call("PUT", "/api/v1/settings/old-app-api", `{"enabled":true}`, 200)
	key := keyOf(r.owner.call("POST", "/api/v1/settings/old-app-api/keys/seerr", "", 201))
	sonarr := keyOf(r.owner.call("POST", "/api/v1/settings/old-app-api/keys/sonarr", "", 201))
	hak := keyOf(r.owner.call("POST", "/api/v1/auth/keys", `{"label":"phone","scopes":["read","write"]}`, 201))
	for name, k := range map[string]string{"no key": "", "a personal API key": hak, "the Sonarr key": sonarr} {
		if st, _ := app(k, "GET", "/seerr/api/v1/search?query=x", ""); st != 401 {
			t.Errorf("%s: %d", name, st)
		}
	}
	// Apps test the address with these before they send a key, as Seerr allows.
	for _, p := range []string{"/seerr/api/v1/status", "/seerr/api/v1/settings/public"} {
		if st, _ := app("", "GET", p, ""); st != 200 {
			t.Errorf("%s without a key: %d, want 200", p, st)
		}
	}
	if st, _ := app(key, "GET", "/api/v1/asks", ""); st != 401 {
		t.Errorf("the Seerr key outside /seerr/: %d", st)
	}

	if st, out := app(key, "GET", "/seerr/api/v1/search?query=paper%20harbour", ""); st != 200 || num(out["totalResults"]) < 1 {
		t.Fatalf("search: %d %v", st, out)
	}
	st, out := app(key, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900002}`)
	if st != 201 || out["type"] != "movie" {
		t.Fatalf("request: %d %v", st, out)
	}
	var asks struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(r.owner.call("GET", "/api/v1/asks", "", 200), &asks)
	if asks.Total != 1 {
		t.Fatalf("asks after the request: %d", asks.Total)
	}
	if st, out := app(key, "GET", "/seerr/api/v1/request", ""); st != 200 || num(pageInfo(out)["results"]) != 1 {
		t.Fatalf("request list: %d %v", st, out)
	}
}
