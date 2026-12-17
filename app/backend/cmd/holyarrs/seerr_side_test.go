package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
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
	t.Setenv("HOLYARRS_FLAGS", "seerr_api")
	r := newShowAskRig(t)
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
		if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Errorf("%s may be cached: %v", path, resp.Header.Values("Cache-Control"))
		}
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
	r.ana.call("PUT", "/api/v1/settings/old-app-api", `{"seerr_api":true}`, 403)
	r.owner.call("PUT", "/api/v1/settings/old-app-api", `{"seerr_api":true}`, 200)

	// Apps test the address with these before they send a key, as Seerr allows.
	for _, p := range []string{"/seerr/api/v1/status", "/seerr/api/v1/settings/public"} {
		if st, _ := app("", "GET", p, ""); st != 200 {
			t.Errorf("%s without a key: %d, want 200", p, st)
		}
	}
	if st, _ := app("", "GET", "/seerr/api/v1/auth/me", ""); st != 401 {
		t.Fatalf("missing key: %d", st)
	}
	if _, setup := app("", "GET", "/seerr/api/v1/settings/public", ""); setup["movie4kEnabled"] != true || setup["series4kEnabled"] != true {
		t.Errorf("default 4K rules: %v", setup)
	}
	// An arr key is not a personal key.
	sonarr := keyOf(r.owner.call("POST", "/api/v1/settings/old-app-api/keys/sonarr", "", 201))
	if st, _ := app(sonarr, "GET", "/seerr/api/v1/search?query=x", ""); st != 401 {
		t.Errorf("the Sonarr key: %d", st)
	}

	r.ana.call("PUT", "/api/v1/my/profile", `{"display_name":"Ana B."}`, 200)
	key := keyOf(r.ana.call("POST", "/api/v1/auth/keys", `{"label":"phone","scopes":["read","write"]}`, 201))
	if st, out := app(key, "GET", "/seerr/api/v1/search?query=paper%20harbour", ""); st != 200 || num(out["totalResults"]) < 1 {
		t.Fatalf("search: %d %v", st, out)
	}
	st, out := app(key, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900002}`)
	if st != 201 || out["type"] != "movie" {
		t.Fatalf("request: %d %v", st, out)
	}
	byAna, _ := out["requestedBy"].(map[string]any)
	if st, me := app(key, "GET", "/seerr/api/v1/auth/me", ""); st != 200 || me["displayName"] != "Ana B." || byAna["displayName"] != me["displayName"] || byAna["username"] != "ana" {
		t.Fatalf("caller display name: %v %v", me, byAna)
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

	for _, q := range []string{"filter=failed", "mediaType=tv", "requestedBy=9999"} {
		if st, out := app(key, "GET", "/seerr/api/v1/request?"+q, ""); st != 200 || num(pageInfo(out)["results"]) != 0 {
			t.Errorf("%s: %d %v", q, st, out)
		}
	}
	if st, out := app(key, "GET", "/seerr/api/v1/request?filter=unavailable", ""); st != 200 || num(pageInfo(out)["results"]) != 1 {
		t.Errorf("unavailable: %d %v", st, out)
	}
	bo := keyOf(r.bo.call("POST", "/api/v1/auth/keys", `{"label":"phone","scopes":["read","write"]}`, 201))
	if st, joined := app(bo, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900002}`); st != 200 || joined["id"] != out["id"] {
		t.Fatalf("join: %d %v", st, joined)
	}
	_, me := app(bo, "GET", "/seerr/api/v1/auth/me", "")
	by := num(me["id"])
	if st, list := app(bo, "GET", "/seerr/api/v1/request?requestedBy="+strconv.FormatInt(by, 10), ""); by <= 0 || st != 200 || num(pageInfo(list)["results"]) != 1 {
		t.Errorf("participant: %d %v", st, list)
	}
	st, uhd := app(key, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900002,"is4k":true}`)
	if st != 201 {
		t.Fatalf("4K request: %d %v", st, uhd)
	}
	for _, id := range []int64{num(out["id"]), num(uhd["id"])} {
		st, item := app(key, "GET", "/seerr/api/v1/request/"+strconv.FormatInt(id, 10), "")
		media, _ := item["media"].(map[string]any)
		if st != 200 || num(media["status"]) != 2 || num(media["status4k"]) != 2 {
			t.Errorf("both requests: %d %v", st, item)
		}
	}
	// A key that may only look can search but not ask.
	look := keyOf(r.ana.call("POST", "/api/v1/auth/keys", `{"label":"look","scopes":["read"]}`, 201))
	if st, out := app(look, "GET", "/seerr/api/v1/auth/me", ""); st != 200 || num(out["permissions"]) != 0 {
		t.Errorf("read only: %d %v", st, out)
	}
	if st, _ := app(look, "GET", "/seerr/api/v1/search?query=paper%20harbour", ""); st != 200 {
		t.Errorf("search with a read key: %d", st)
	}
	if st, _ := app(look, "POST", "/seerr/api/v1/request", `{"mediaType":"movie","mediaId":900003}`); st != 403 {
		t.Errorf("request with a read key: %d, want 403", st)
	}

	if st, out := app(key, "POST", "/seerr/api/v1/request", `{"mediaType":"tv","mediaId":100,"seasons":[1]}`); st != 201 {
		t.Fatalf("tv request %d %v", st, out)
	}
	st, out = app(key, "GET", "/seerr/api/v1/tv/100", "")
	media, _ := out["mediaInfo"].(map[string]any)
	if st != 200 || num(media["status"]) != 2 {
		t.Errorf("tv lookup %d %v", st, out)
	}
}
