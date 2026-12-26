package server

import (
	"github.com/ArmornetIO/ota/policy"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPolicyRoutes(t *testing.T) {
	h := newPolicyHarness(t, policy.Settings{})
	h.release("1.0.0", 1000, stable)
	h.ingest()
	do := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer admin")
		rec := httptest.NewRecorder()
		h.s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if c := do("PUT", "/v1/admin/policies/group:g?program=app", `{"track":"pin","version":"1.0.0"}`); c != http.StatusOK {
		t.Fatalf("put: %d", c)
	}
	if c := do("PUT", "/v1/admin/policies/group:g?program=app", `{"track":"pin","version":"3.0.0"}`); c != http.StatusConflict {
		t.Fatalf("unsigned pin: %d", c)
	}
	if c := do("POST", "/v1/admin/policies/group:g/approve?program=app", `{"version":"1.0.0"}`); c != http.StatusNoContent {
		t.Fatalf("approve: %d", c)
	}
	if c := do("GET", "/v1/admin/policies/group:g?program=app", ""); c != http.StatusOK {
		t.Fatalf("get: %d", c)
	}
	if c := do("GET", "/v1/admin/policy-changes?program=app&scope=group:g", ""); c != http.StatusOK {
		t.Fatalf("changes: %d", c)
	}
	if c := do("DELETE", "/v1/admin/policies/group:g?program=app", ""); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	if c := do("GET", "/v1/admin/policies/group:g?program=app", ""); c != http.StatusNotFound {
		t.Fatalf("get after delete: %d", c)
	}
}
