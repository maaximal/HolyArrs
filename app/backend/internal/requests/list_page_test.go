package requests

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
)

// The list reads on from ?offset=, so a long one can be read page by page
// with nothing missed or repeated.
func TestAskListPagesWithOffset(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for _, tmdb := range []string{"693134", "900002", "900003", "900005"} {
		if _, err := r.svc.Ask(ctx, r.ana, tmdb); err != nil {
			t.Fatal(err)
		}
	}
	page := func(q string, as ...webserver.Caller) []View {
		rec, req := httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/asks?"+q, nil)
		for _, c := range as {
			req = req.WithContext(webserver.ContextWith(req.Context(), c))
		}
		askRoutes(r).ServeHTTP(rec, req)
		var got struct {
			Asks  []View `json:"asks"`
			Total int    `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Total != 4 {
			t.Fatalf("%s: total %d", q, got.Total)
		}
		return got.Asks
	}
	seen := map[int64]bool{}
	for _, q := range []string{"limit=3", "limit=3&offset=3"} {
		for _, v := range page(q) {
			if seen[v.ID] {
				t.Fatalf("%s repeats %d", q, v.ID)
			}
			seen[v.ID] = true
		}
	}
	if len(seen) != 4 {
		t.Fatalf("read %d of 4", len(seen))
	}
	if n := len(page("offset=9")); n != 0 {
		t.Fatalf("past the end gave %d", n)
	}
	if n := len(page("offset=-2")); n != 4 {
		t.Fatalf("a bad offset gave %d", n)
	}
	// A plugin holding requests.read reads everyone's asks, not none.
	if n := len(page("", webserver.Caller{Via: "plugin", PluginID: "relay", Scopes: []string{"requests.read"}})); n != 4 {
		t.Fatalf("a plugin read %d of 4", n)
	}
}

// ?kind= takes several kinds, so a list can leave music out and still
// count right.
func TestAskListTakesSeveralKinds(t *testing.T) {
	r := newRig(t)
	if _, err := r.svc.Ask(context.Background(), r.ana, "693134"); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{"kind=movie,show": 1, "kind=show,artist": 0, "kind=movie": 1} {
		rec := httptest.NewRecorder()
		askRoutes(r).ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/asks?"+q, nil))
		var got struct {
			Total int `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Total != want {
			t.Errorf("%s: total %d (%v), want %d", q, got.Total, err, want)
		}
	}
	rec := httptest.NewRecorder()
	askRoutes(r).ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/asks?kind=movie,album", nil))
	if rec.Code != 400 {
		t.Errorf("an unknown kind in the list: %d", rec.Code)
	}
}
