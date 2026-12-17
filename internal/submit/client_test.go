package submit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A wrong submit path on some providers answers 301 to their homepage, which
// answers 200. Following that redirect used to turn a failed submit into
// a success. The redirect must be reported as an error, and the redirect
// target must never be requested.
func TestSubmitTransactionRedirectIsAnError(t *testing.T) {
	homepageHit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			homepageHit = true
			w.Write([]byte("<html>homepage</html>"))
			return
		}
		http.Redirect(w, r, "/", http.StatusMovedPermanently)
	}))
	defer srv.Close()

	body, err := SubmitTransaction(srv.URL+"/api/tx/submit", "84a0", nil)
	if err == nil {
		t.Fatalf("expected an error, got success with body %q", body)
	}
	if !strings.Contains(err.Error(), "redirected (301") {
		t.Errorf("error should name the redirect, got: %v", err)
	}
	if homepageHit {
		t.Error("redirect was followed: the redirect target was requested")
	}
}

// A provider that refuses the API key may answer 401 or 403 with an empty
// body. The error must still say what to check.
func TestSubmitTransactionAuthErrorNamesTheKeyHeader(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))

		_, err := SubmitTransaction(srv.URL+"/api/v0/tx/submit", "84a0", []string{"dmtr-api-key: wrong"})
		srv.Close()
		if err == nil {
			t.Fatalf("status %d: expected an error, got success", status)
		}
		if !strings.Contains(err.Error(), fmt.Sprintf("submit API error %d", status)) {
			t.Errorf("status %d: error should name the status, got: %v", status, err)
		}
		if !strings.Contains(err.Error(), "set-submit-header") {
			t.Errorf("status %d: error should point to the API key header, got: %v", status, err)
		}
	}
}

func TestSubmitTransactionSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/cbor" {
			t.Errorf("Content-Type = %q, want application/cbor", got)
		}
		if got := r.Header.Get("project_id"); got != "preprodABC" {
			t.Errorf("project_id = %q, want preprodABC", got)
		}
		w.Write([]byte(`"abc123"`))
	}))
	defer srv.Close()

	body, err := SubmitTransaction(srv.URL+"/api/v0/tx/submit", "84a0", []string{"project_id: preprodABC"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(body) != `"abc123"` {
		t.Errorf("body = %q, want \"abc123\"", body)
	}
}
