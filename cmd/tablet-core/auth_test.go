package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestForwardAuth(t *testing.T) {
	const origin = "https://tablet.localhost:9443"
	proxy := &forwardAuth{origin: origin, group: "tablet-admins", secret: secret(32), metrics: secret(32)}
	s := &registry{proxy: proxy, admin: secret(32), db: testDB(t), now: time.Now}
	handler := s.routes()
	identity := http.Header{}
	identity.Set("Remote-User", "alice")
	identity.Set("Remote-Groups", "users, tablet-admins, other")
	identity.Set("X-Tablet-Proxy-Secret", proxy.secret)
	identity.Set("Origin", origin)
	identity.Set("X-Tablet-Request", "admin")
	call := func(method, path string, h http.Header, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, nil)
		r.Header = h
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, status)
		}
		return w.Body.String()
	}
	const list = "/v1/admin/devices"
	page := call("GET", "/", identity, 200)
	if strings.Contains(page, "Ключ администратора") || strings.Contains(page, proxy.secret) || !strings.Contains(page, "alice") {
		t.Fatal("unexpected SSO page")
	}
	call("GET", list, identity, 200)
	for _, test := range []struct {
		header, value string
		status        int
	}{
		{"Remote-User", "", 401}, {"Remote-Groups", "tablet-admins-other", 403},
		{"Remote-Groups", "", 403}, {"X-Tablet-Proxy-Secret", "", 403}, {"X-Tablet-Proxy-Secret", "forged", 403},
	} {
		h := identity.Clone()
		h.Set(test.header, test.value)
		h.Set("Authorization", "Bearer "+s.admin)
		h.Set("X-Forwarded-For", "127.0.0.1")
		call("GET", "/", h, test.status)
		call("GET", list, h, test.status)
		call("PUT", list+"/dummy", h, test.status)
		call("DELETE", list+"/dummy", h, test.status)
	}
	for _, key := range []string{"X-Tablet-Proxy-Secret", "Remote-User", "Remote-Groups", "Origin", "X-Tablet-Request"} {
		h := identity.Clone()
		h.Add(key, h.Get(key))
		status := 403
		if key == "Remote-User" {
			status = 401
		}
		call("DELETE", list+"/dummy", h, status)
	}
	for _, key := range []string{"Origin", "X-Tablet-Request"} {
		h := identity.Clone()
		h.Del(key)
		call("PUT", list+"/dummy", h, 403)
	}
	cross := identity.Clone()
	cross.Set("Origin", "https://elsewhere.invalid")
	call("DELETE", list+"/dummy", cross, 403)
	call("GET", "/metrics", identity, 401)
	scrape := http.Header{}
	scrape.Set("Authorization", "Bearer "+proxy.metrics)
	call("GET", "/metrics", scrape, 200)
	call("GET", list, scrape, 403)
	call("GET", "/v1/me", identity, 401)
	call("GET", "/web/index.html", http.Header{}, 404)
}
func TestForwardAuthConfiguration(t *testing.T) {
	t.Setenv("AUTH_MODE", "forward_auth")
	t.Setenv("TABLET_PUBLIC_ORIGIN", "https://example.org")
	t.Setenv("ADMIN_GROUP", "admins")
	t.Setenv("TABLET_PROXY_SECRET", secret(32))
	t.Setenv("TABLET_METRICS_TOKEN", "")
	if err := new(registry).configureAuth(); err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"TABLET_PUBLIC_ORIGIN", "ADMIN_GROUP", "TABLET_PROXY_SECRET", "AUTH_MODE"} {
		t.Run(setting, func(t *testing.T) {
			t.Setenv(setting, "")
			t.Setenv("TABLET_ADMIN_TOKEN", "")
			if err := new(registry).configureAuth(); err == nil {
				t.Fatal("missing setting silently accepted")
			}
		})
	}
}
