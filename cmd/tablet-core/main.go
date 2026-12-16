// Command tablet-core is a loopback-only reference implementation.
package main

import (
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type configuration struct {
	Device   string `json:"device"`
	Profile  string `json:"profile"`
	Revision int    `json:"revision"`
}
type registry struct {
	admin string
	proxy *forwardAuth
	db    *sql.DB
	now   func() time.Time
}

//go:embed web/*
var assets embed.FS
var home = template.Must(template.ParseFS(assets, "web/index.html"))

func secret(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

var profile = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$")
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
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		user := ""
		if s.proxy != nil {
			if !s.authorized(w, r) {
				return
			}
			user = single(r, "Remote-User")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := home.Execute(w, user); err != nil {
			log.Print(err)
		}
	})
	files := http.FileServer(http.FS(assets))
	for _, file := range []string{"app.js", "style.css", "icon.svg"} {
		mux.Handle("GET /web/"+file, files)
	}
	mux.HandleFunc("GET /v1/admin/devices", s.list)
	mux.HandleFunc("POST /v1/enroll", s.enroll)
	mux.HandleFunc("PUT /v1/admin/devices/{id}", s.assign)
	mux.HandleFunc("DELETE /v1/admin/devices/{id}", s.revoke)
	mux.HandleFunc("GET /v1/me", s.report)
	mux.HandleFunc("POST /v1/heartbeat", s.report)
	mux.HandleFunc("GET /metrics", s.metrics)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
			http.Error(w, "foreign origin", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *registry) enroll(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	token, code := secret(32), secret(6)
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		storageError(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec("LOCK TABLE tablet_installations IN SHARE ROW EXCLUSIVE MODE"); err == nil {
		_, err = tx.Exec("DELETE FROM tablet_installations WHERE device IS NULL AND expires <= $1", now)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	result, err := tx.Exec(`INSERT INTO tablet_installations(token_hash,code_hash,expires)
 SELECT $1,$2,$3 WHERE (SELECT count(*) FROM tablet_installations WHERE device IS NULL)<256`, hash(token), hash(code), now.Add(5*time.Minute))
	if err != nil {
		storageError(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		http.Error(w, "too many pending devices", 429)
		return
	}
	if err = tx.Commit(); err != nil {
		storageError(w, err)
		return
	}
	reply(w, 201, map[string]string{"token": token, "code": code})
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
	if !name.MatchString(id) || !profile.MatchString(body.Profile) {
		http.Error(w, "invalid device or profile", 400)
		return
	}
	var result sql.Result
	var err error
	if body.Code != "" {
		result, err = s.db.ExecContext(r.Context(), `UPDATE tablet_installations SET device=$1,profile=$2,revision=1,code_hash=NULL
 WHERE code_hash=$3 AND expires>$4 AND device IS NULL`, id, body.Profile, hash(strings.ToLower(body.Code)), s.now())
	} else {
		result, err = s.db.ExecContext(r.Context(), `UPDATE tablet_installations SET profile=$2, revision=revision+(profile<>$2)::int WHERE device=$1`, id, body.Profile)
	}
	changed(w, result, err)
}
func changed(w http.ResponseWriter, result sql.Result, err error) {
	if err != nil {
		storageError(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		storageError(w, sql.ErrNoRows)
		return
	}
	w.WriteHeader(204)
}
func (s *registry) revoke(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	result, err := s.db.ExecContext(r.Context(), "DELETE FROM tablet_installations WHERE device=$1", r.PathValue("id"))
	changed(w, result, err)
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
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	var cfg configuration
	var expires time.Time
	var row *sql.Row
	if sample.Responsive == nil {
		row = s.db.QueryRowContext(r.Context(), `SELECT coalesce(device,''),coalesce(profile,''),revision,expires FROM tablet_installations WHERE token_hash=$1`, hash(token))
	} else {
		row = s.db.QueryRowContext(r.Context(), `UPDATE tablet_installations SET last_seen=$2,screen=$3,responsive=$4 WHERE token_hash=$1
 RETURNING coalesce(device,''),coalesce(profile,''),revision,expires`, hash(token), s.now().UTC().Truncate(time.Microsecond), sample.Screen, *sample.Responsive)
	}
	err := row.Scan(&cfg.Device, &cfg.Profile, &cfg.Revision, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "unauthorized", 401)
		return
	}
	if err != nil {
		storageError(w, err)
		return
	}
	if cfg.Device == "" {
		if !s.now().Before(expires) {
			http.Error(w, "expired", 410)
			return
		}
		w.WriteHeader(202)
		return
	}
	if sample.Action != "" {
		slog.Info("tablet.action", "device", cfg.Device, "screen", sample.Screen, "action", sample.Action)
	}
	reply(w, 200, cfg)
}
func (s *registry) metrics(w http.ResponseWriter, r *http.Request) {
	token := s.admin
	if s.proxy != nil {
		token = s.proxy.metrics
	}
	if !bearer(w, r, token) {
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	snapshot, err := s.snapshot(r)
	if err != nil {
		storageError(w, err)
		return
	}
	for _, d := range snapshot {
		online := d.Online
		fmt.Fprintf(w, "tablet_online{device=%q} %d\n", d.Device, bit(online))
		if online {
			fmt.Fprintf(w, "tablet_screen_active{device=%q,screen=%q} 1\n", d.Device, d.Screen)
			fmt.Fprintf(w, "tablet_ui_responsive{device=%q} %d\n", d.Device, bit(d.Responsive))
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
	s := &registry{now: time.Now}
	if err := s.configureAuth(); err != nil {
		log.Fatal(err)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	dsn := os.Getenv("TABLET_DATABASE_URL")
	if dsn == "" {
		log.Fatal("set TABLET_DATABASE_URL")
	}
	db, err := openDB(dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	s.db = db
	server := http.Server{Addr: "127.0.0.1:8787", Handler: s.routes(), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(server.ListenAndServe())
}
