package main

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
)

type forwardAuth struct {
	origin, group, secret, metrics string
}

func (s *registry) configureAuth() error {
	switch os.Getenv("AUTH_MODE") {
	case "token", "":
		s.admin = os.Getenv("TABLET_ADMIN_TOKEN")
		if len(s.admin) < 32 {
			return errors.New("set TABLET_ADMIN_TOKEN to a random secret of at least 32 characters")
		}
	case "forward_auth":
		p := &forwardAuth{origin: os.Getenv("TABLET_PUBLIC_ORIGIN"), group: strings.TrimSpace(os.Getenv("ADMIN_GROUP")), secret: os.Getenv("TABLET_PROXY_SECRET"), metrics: os.Getenv("TABLET_METRICS_TOKEN")}
		u, err := url.Parse(p.origin)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || p.origin != "https://"+u.Host {
			return errors.New("TABLET_PUBLIC_ORIGIN must be an HTTPS origin without a path")
		}
		if len(p.secret) < 32 || strings.TrimSpace(p.secret) != p.secret || p.group == "" || strings.ContainsAny(p.group, ",\r\n") {
			return errors.New("forward_auth requires a single ADMIN_GROUP and a random TABLET_PROXY_SECRET of at least 32 characters")
		}
		if p.metrics != "" && (len(p.metrics) < 32 || p.metrics == p.secret) {
			return errors.New("use a separate random TABLET_METRICS_TOKEN of at least 32 characters")
		}
		s.proxy = p
	default:
		return errors.New("unknown AUTH_MODE")
	}
	return nil
}

// Never combine duplicated identity or trust headers.
func single(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func matches(value, expected string) bool {
	return expected != "" && subtle.ConstantTimeCompare([]byte(value), []byte(expected)) == 1
}
func bearer(w http.ResponseWriter, r *http.Request, token string) bool {
	if token != "" && matches(single(r, "Authorization"), "Bearer "+token) {
		return true
	}
	http.Error(w, "unauthorized", 401)
	return false
}

func (s *registry) authorized(w http.ResponseWriter, r *http.Request) bool {
	p := s.proxy
	if p == nil {
		return bearer(w, r, s.admin)
	}
	// The server binds to loopback. Local clients, including emulators, are untrusted.
	if !matches(single(r, "X-Tablet-Proxy-Secret"), p.secret) || "https://"+r.Host != p.origin {
		http.Error(w, "trusted proxy required", 403)
		return false
	}
	user := single(r, "Remote-User")
	if user == "" || strings.Contains(user, ",") {
		http.Error(w, "authentication required", 401)
		return false
	}
	if r.Method != "GET" && r.Method != "HEAD" && (single(r, "Origin") != p.origin || single(r, "X-Tablet-Request") != "admin") {
		http.Error(w, "invalid request origin", 403)
		return false
	}
	for _, group := range strings.Split(single(r, "Remote-Groups"), ",") {
		if strings.TrimSpace(group) == p.group {
			return true
		}
	}
	http.Error(w, "Доступ к реестру планшетов запрещён. Обратитесь к администратору.", 403)
	return false
}
