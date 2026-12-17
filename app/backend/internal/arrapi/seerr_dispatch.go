package arrapi

import (
	"bytes"
	"encoding/json"
	"net/http"
)

// The normal HTTP gates still run. Native JSON handlers can hand their
// results straight to this writer without encoding the whole response.
type innerResponse struct {
	header http.Header
	code   int
	body   bytes.Buffer
	value  any
}

func (v *innerResponse) Header() http.Header { return v.header }
func (v *innerResponse) WriteHeader(code int) {
	if v.code == 0 {
		v.code = code
	}
}
func (v *innerResponse) Write(b []byte) (int, error) {
	v.WriteHeader(http.StatusOK)
	return v.body.Write(b)
}
func (v *innerResponse) AcceptJSON(code int, data any) bool {
	if code < 200 || code >= 300 {
		return false
	}
	v.WriteHeader(code)
	v.value = data
	return true
}

func (h *seerr) call(r *http.Request, method, target string, body any) *innerResponse {
	v := &innerResponse{header: make(http.Header)}
	var inner http.Handler
	if h.inner != nil {
		inner = h.inner()
	}
	if inner == nil {
		v.code = 503
		return v
	}
	var b bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&b).Encode(body); err != nil {
			v.code = 500
			return v
		}
	}
	req, err := http.NewRequestWithContext(r.Context(), method, target, &b)
	if err != nil {
		v.code = 500
		return v
	}
	req.RemoteAddr, req.Host, req.RequestURI = r.RemoteAddr, r.Host, target
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	inner.ServeHTTP(v, req)
	if v.code == 0 {
		v.code = 502
	}
	return v
}

func decodeInner[T any](v *innerResponse, dst *T) bool {
	if v.code/100 != 2 {
		return false
	}
	if v.value == nil {
		return json.Unmarshal(v.body.Bytes(), dst) == nil
	}
	value, ok := v.value.(T)
	if ok {
		*dst = value
	}
	return ok
}

func (v *innerResponse) failure(w http.ResponseWriter) {
	if v.code/100 == 2 {
		message(w, 502, "HolyArrs gave an answer this API cannot read")
		return
	}
	if ra := v.header.Get("Retry-After"); ra != "" {
		w.Header().Set("Retry-After", ra)
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(v.body.Bytes(), &e)
	if e.Error == "" {
		e.Error = http.StatusText(v.code)
	}
	message(w, v.code, e.Error)
}

func read[T any](h *seerr, w http.ResponseWriter, r *http.Request, target string, dst *T) bool {
	v := h.call(r, http.MethodGet, target, nil)
	if decodeInner(v, dst) {
		return true
	}
	v.failure(w)
	return false
}
