// Command tablet-core is a loopback-only reference implementation.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"sync"
	"time"
)

type configuration struct {
	Device   string `json:"device"`
	Profile  string `json:"profile"`
	Revision int    `json:"revision"`
}
type installation struct {
	configuration
	code          string
	expires, last time.Time
	screen        string
	responsive    bool
}
type registry struct {
	sync.Mutex
	admin   string
	devices map[string]*installation
	now     func() time.Time
}

func secret(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

var name = regexp.MustCompile("^[a-z][a-z0-9_.-]{0,47}$")

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid JSON", 400)
		return false
	}
	return true
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (s *registry) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/enroll", s.enroll)
	mux.HandleFunc("PUT /v1/admin/devices/{id}", s.assign)
	mux.HandleFunc("DELETE /v1/admin/devices/{id}", s.revoke)
	mux.HandleFunc("GET /v1/me", s.report)
	mux.HandleFunc("POST /v1/heartbeat", s.report)
	mux.HandleFunc("GET /metrics", s.metrics)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" {
			http.Error(w, "native clients only", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *registry) enroll(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	now := s.now()
	for k, v := range s.devices {
		if v.Device == "" && !now.Before(v.expires) {
			delete(s.devices, k)
		}
	}
	if len(s.devices) >= 256 {
		s.Unlock()
		http.Error(w, "registry full", 429)
		return
	}
	token, code := secret(32), secret(6)
	s.devices["Bearer "+token] = &installation{code: code, expires: now.Add(5 * time.Minute)}
	s.Unlock()
	reply(w, 201, map[string]string{"token": token, "code": code})
}
func (s *registry) authorized(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") != "Bearer "+s.admin {
		http.Error(w, "unauthorized", 401)
		return false
	}
	return true
}
func (s *registry) assign(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	id := r.PathValue("id")
	var body struct{ Code, Profile string }
	if !decode(w, r, &body) {
		return
	}
	if !name.MatchString(id) || !name.MatchString(body.Profile) {
		http.Error(w, "invalid device or profile", 400)
		return
	}
	s.Lock()
	defer s.Unlock()
	var target *installation
	for _, v := range s.devices {
		if v.Device == id {
			if body.Code != "" {
				http.Error(w, "already assigned", 409)
				return
			}
			target = v
		} else if body.Code != "" && v.code == body.Code && s.now().Before(v.expires) {
			target = v
		}
	}
	if target == nil {
		http.NotFound(w, r)
		return
	}
	if target.Profile != body.Profile {
		target.configuration = configuration{id, body.Profile, target.Revision + 1}
		target.code = ""
	}
	w.WriteHeader(204)
}
func (s *registry) revoke(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	s.Lock()
	defer s.Unlock()
	for k, v := range s.devices {
		if v.Device == r.PathValue("id") {
			delete(s.devices, k)
			w.WriteHeader(204)
			return
		}
	}
	http.NotFound(w, r)
}
func (s *registry) report(w http.ResponseWriter, r *http.Request) {
	var sample struct {
		Screen, Action string
		Responsive     *bool
	}
	if r.Method == "POST" {
		if !decode(w, r, &sample) {
			return
		}
		if !name.MatchString(sample.Screen) || sample.Responsive == nil || sample.Action != "" && !name.MatchString(sample.Action) {
			http.Error(w, "invalid sample", 400)
			return
		}
	}
	s.Lock()
	key := r.Header.Get("Authorization")
	v := s.devices[key]
	if v == nil {
		s.Unlock()
		http.Error(w, "unauthorized", 401)
		return
	}
	if v.Device == "" {
		if !s.now().Before(v.expires) {
			delete(s.devices, key)
			s.Unlock()
			http.Error(w, "expired", 410)
			return
		}
		s.Unlock()
		w.WriteHeader(202)
		return
	}
	cfg := v.configuration
	if sample.Responsive != nil {
		v.last, v.screen, v.responsive = s.now(), sample.Screen, *sample.Responsive
	}
	s.Unlock()
	if sample.Action != "" {
		slog.Info("tablet.action", "device", cfg.Device, "screen", sample.Screen, "action", sample.Action)
	}
	reply(w, 200, cfg)
}
func (s *registry) metrics(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	s.Lock()
	now := s.now()
	snapshot := make([]installation, 0, len(s.devices))
	for _, d := range s.devices {
		if d.Device != "" {
			snapshot = append(snapshot, *d)
		}
	}
	s.Unlock()
	for _, d := range snapshot {
		online := !d.last.IsZero() && now.Sub(d.last) < 90*time.Second
		fmt.Fprintf(w, "tablet_online{device=%q} %d\n", d.Device, bit(online))
		if online {
			fmt.Fprintf(w, "tablet_screen_active{device=%q,screen=%q} 1\n", d.Device, d.screen)
			fmt.Fprintf(w, "tablet_ui_responsive{device=%q} %d\n", d.Device, bit(d.responsive))
		}
	}
}
func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
func main() {
	admin := os.Getenv("TABLET_ADMIN_TOKEN")
	if len(admin) < 32 {
		log.Fatal("set TABLET_ADMIN_TOKEN to a random secret of at least 32 characters")
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	s := &registry{admin: admin, devices: make(map[string]*installation), now: time.Now}
	server := http.Server{Addr: "127.0.0.1:8787", Handler: s.routes(), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(server.ListenAndServe())
}
