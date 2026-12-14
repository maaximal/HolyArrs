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

// The Seerr API through the whole app: its own admin switch, and each
// person's own API key, so a request becomes that person's ask.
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

	// The old-app API switch does not open it; only its own switch, for admins.
	r.owner.call("PUT", "/api/v1/settings/old-app-api", `{"enabled":true}`, 200)
	if st, _ := app("", "GET", "/seerr/api/v1/status", ""); st != 404 {
		t.Fatalf("switch off: %d", st)
	}
	r.ana.call("PUT", "/api/v1/settings/ui", `{"seerr_api":true}`, 403)
	r.owner.call("PUT", "/api/v1/settings/ui", `{"seerr_api":true}`, 200)

	// Apps test the address with these before they send a key, as Seerr allows.
	for _, p := range []string{"/seerr/api/v1/status", "/seerr/api/v1/settings/public"} {
		if st, _ := app("", "GET", p, ""); st != 200 {
			t.Errorf("%s without a key: %d, want 200", p, st)
		}
	}
	// An arr key is no API key. (No key at all is the local-network sign-in here.)
	sonarr := keyOf(r.owner.call("POST", "/api/v1/settings/old-app-api/keys/sonarr", "", 201))
	if st, _ := app(sonarr, "GET", "/seerr/api/v1/search?query=x", ""); st != 401 {
		t.Errorf("the Sonarr key: %d", st)
	}

	key := keyOf(r.ana.call("POST", "/api/v1/auth/keys", `{"label":"phone","scopes":["read","write"]}`, 201))
	if st, out := app(key, "GET", "/seerr/api/v1/search?query=paper%20harbour", ""); st != 200 || num(out["totalResults"]) < 1 {
		t.Fatalf("search: %d %v", st, out)
	}
	st, out := app(key, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900002}`)
	if st != 201 || out["type"] != "movie" {
		t.Fatalf("request: %d %v", st, out)
	}
	var asks struct {
		Total int `json:"total"`
		Asks  []struct {
			AskedBy struct {
				Name string `json:"name"`
			} `json:"asked_by"`
		} `json:"asks"`
	}
	_ = json.Unmarshal(r.owner.call("GET", "/api/v1/asks", "", 200), &asks)
	if asks.Total != 1 || len(asks.Asks) != 1 || asks.Asks[0].AskedBy.Name != "ana" {
		t.Fatalf("asks after the request: %+v", asks)
	}
	if st, out := app(key, "GET", "/seerr/api/v1/request", ""); st != 200 || num(pageInfo(out)["results"]) != 1 {
		t.Fatalf("request list: %d %v", st, out)
	}

	// A key that may only look can search but not ask.
	look := keyOf(r.ana.call("POST", "/api/v1/auth/keys", `{"label":"look","scopes":["read"]}`, 201))
	if st, _ := app(look, "GET", "/seerr/api/v1/search?query=paper%20harbour", ""); st != 200 {
		t.Errorf("search with a read key: %d", st)
	}
	if st, _ := app(look, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900003}`); st != 403 {
		t.Errorf("request with a read key: %d, want 403", st)
	}
}
