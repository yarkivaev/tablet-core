package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayTrust(t *testing.T) {
	s := &registry{proxy: &forwardAuth{origin: "https://factory.test", group: "admins", secret: secret(32)}}
	verify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Remote-User") != "" || r.Header.Get("Authorization") != "" {
			t.Error("forwarded untrusted headers")
		}
		switch r.Header.Get("Cookie") {
		case "role=admin":
			w.Header().Set("Remote-Groups", "admins")
		case "role=viewer":
			w.Header().Set("Remote-Groups", "viewer")
		default:
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Remote-User", "operator")
	}))
	defer verify.Close()
	gateway := s.gateway(verify.URL)
	for _, tt := range []struct {
		cookie, path string
		status       int
	}{
		{"", "/", 302}, {"", "/v1/admin/devices", 401}, {"role=viewer", "/", 403}, {"role=admin", "/", 200}, {"", "/v1/me", 401}, {"", "/metrics", 401},
	} {
		r := httptest.NewRequest("GET", s.proxy.origin+"/tablets"+tt.path, nil)
		r.Header.Set("Cookie", tt.cookie)
		r.Header.Set("Remote-User", "spoof")
		r.Header.Set("Remote-Groups", "admins")
		r.Header.Set("X-Tablet-Proxy-Secret", s.proxy.secret)
		w := httptest.NewRecorder()
		gateway.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Errorf("%+v got %d", tt, w.Code)
		}
	}
}
