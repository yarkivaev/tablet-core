package main

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

// gateway verifies browser sessions with Authelia. Only the listed device
// endpoints accept unauthenticated transport (me and heartbeat require a token).
func (s *registry) gateway(verify string) http.Handler {
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	next := http.StripPrefix("/tablets", s.routes())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/ready" {
			if s.db == nil || s.db.PingContext(r.Context()) != nil {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(204)
			return
		}
		p := s.proxy
		if p == nil || p.origin != "https://"+r.Host || !strings.HasPrefix(r.URL.Path, "/tablets/") || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		for _, name := range []string{"Remote-User", "Remote-Groups", "X-Tablet-Proxy-Secret"} {
			r.Header.Del(name)
		}
		switch r.URL.Path {
		case "/tablets/v1/enroll", "/tablets/v1/me", "/tablets/v1/heartbeat", "/tablets/v1/verify", "/tablets/metrics":
			next.ServeHTTP(w, r)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "GET", verify, nil)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		req.Header.Set("Cookie", r.Header.Get("Cookie"))
		req.Header.Set("X-Forwarded-Method", r.Method)
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-Host", r.Host)
		req.Header.Set("X-Forwarded-Uri", r.URL.Path)
		req.Header.Set("X-Original-URL", p.origin+r.URL.Path)
		resp, err := client.Do(req)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			if resp.StatusCode == 401 || resp.StatusCode == 302 {
				if r.Method == "GET" && r.URL.Path == "/tablets/" {
					http.Redirect(w, r, "/auth/?rd="+url.QueryEscape(p.origin+"/tablets/"), 302)
					return
				}
				w.WriteHeader(401)
				return
			}
			w.WriteHeader(403)
			return
		}
		for _, h := range []string{"Remote-User", "Remote-Groups"} {
			if len(resp.Header.Values(h)) == 1 {
				r.Header.Set(h, resp.Header.Get(h))
			}
		}
		r.Header.Set("X-Tablet-Proxy-Secret", p.secret)
		next.ServeHTTP(w, r)
	})
}
