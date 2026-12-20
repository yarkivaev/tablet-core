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
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

var version = regexp.MustCompile(`^[a-zA-Z0-9_.+-]{0,96}$`)

type settings struct {
	Values      map[string]any `json:"values,omitempty"`
	Target      string         `json:"target,omitempty"`
	Interval    int            `json:"interval"`
	Server      string         `json:"server"`
	Orientation string         `json:"orientation"`
	Sleep       bool           `json:"sleep"`
	Kiosk       bool           `json:"kiosk"`
}

func (o *settings) Scan(value any) error { return json.Unmarshal(value.([]byte), o) }

type configuration struct {
	Reload   string   `json:"reload,omitempty"`
	App      string   `json:"app"`
	Options  settings `json:"options"`
	Applied  int      `json:"applied"`
	Device   string   `json:"device"`
	Profile  string   `json:"profile"`
	Revision int      `json:"revision"`
}
type registry struct {
	observations observations
	admin        string
	proxy        *forwardAuth
	db           *sql.DB
	now          func() time.Time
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
	limit := int64(4096)
	if strings.HasPrefix(r.URL.Path, "/v1/admin/") {
		limit = 65536
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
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
	mux.HandleFunc("PUT /v1/admin/forms/{app}", s.saveForm)
	mux.HandleFunc("GET /v1/admin/devices", s.list)
	mux.HandleFunc("POST /v1/admin/devices/{id}/reload", s.reload)
	mux.HandleFunc("DELETE /v1/admin/requests/{request}", s.reject)
	mux.HandleFunc("POST /v1/enroll", s.enroll)
	mux.HandleFunc("PUT /v1/admin/devices/{id}", s.assign)
	mux.HandleFunc("DELETE /v1/admin/devices/{id}", s.revoke)
	mux.HandleFunc("GET /v1/me", s.report)
	mux.HandleFunc("POST /v1/verify", s.verifyProof)
	mux.HandleFunc("POST /v1/heartbeat", s.report)
	mux.HandleFunc("GET /metrics", s.metrics)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Tablet-Telemetry", "1")
		w.Header().Set("X-Tablet-Journal", "1")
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
	app := r.Header.Get("X-Tablet-App")
	if app == "" {
		app = "fact"
	}
	if app != "fact" && app != "scada" {
		http.Error(w, "unknown client", 400)
		return
	}
	var info hardware
	if r.ContentLength != 0 && !decode(w, r, &info) {
		return
	}
	if !info.valid() {
		http.Error(w, "invalid device data", 400)
		return
	}
	metadata, _ := json.Marshal(info)
	peer := ""
	if addr, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		peer = addr.Addr().Unmap().String()
	}
	now := s.now().Truncate(time.Microsecond)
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
	result, err := tx.Exec(`INSERT INTO tablet_installations(token_hash,code_hash,expires,app,hardware,peer,requested)
 SELECT $1,$2,$3,$4,$5,$6,$7 WHERE (SELECT count(*) FROM tablet_installations WHERE device IS NULL)<256`, hash(token), hash(code), now.Add(5*time.Minute), app, string(metadata), peer, now)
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
func hmiOrigins() []string {
	if raw := os.Getenv("TABLET_HMI_ORIGINS"); raw != "" {
		return strings.Split(raw, ",")
	}
	return []string{}
}

// Only deployment-approved destinations may receive operator credentials.
func factServers() []string {
	servers := []string{}
	for _, raw := range strings.Split(os.Getenv("TABLET_FACT_SERVERS"), ",") {
		raw = strings.TrimSpace(raw)
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "/fact" && raw == "https://"+u.Host+"/fact" {
			servers = append(servers, raw)
		}
	}
	return servers
}

// Older installations have no explicit server. Preserve the original default.
func (c *configuration) defaultServer() {
	if c.App == "fact" && c.Options.Server == "" {
		if servers := factServers(); len(servers) > 0 {
			c.Options.Server = servers[0]
		}
	}
}

func (s *registry) assign(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	id := r.PathValue("id")
	var body struct {
		Code, Profile, App, Request string
		Options                     *settings
	}
	if !decode(w, r, &body) {
		return
	}
	if !name.MatchString(id) || !profile.MatchString(body.Profile) {
		http.Error(w, "invalid device or profile", 400)
		return
	}
	if body.App == "" {
		body.App = "fact"
	}
	if body.App != "fact" && body.App != "scada" || body.App == "scada" && !name.MatchString(body.Profile) {
		http.Error(w, "invalid application or machine", 400)
		return
	}
	definition, err := s.form(r, body.App)
	if err != nil {
		storageError(w, err)
		return
	}
	if body.Code != "" && body.Request != "" {
		http.Error(w, "choose one pairing method", 400)
		return
	}
	pairing := body.Code != "" || body.Request != ""
	if body.Options == nil && pairing && !definition.accepts(nil) {
		http.Error(w, "missing settings", 400)
		return
	}
	var options any
	if o := body.Options; o != nil {
		valid := definition.accepts(o.Values) && version.MatchString(o.Target) && o.Interval >= 3 && o.Interval <= 60
		if body.App == "scada" {
			valid = valid && (o.Orientation == "landscape" || o.Orientation == "portrait") && o.Server != "" && (slices.Contains(hmiOrigins(), o.Server) || slices.Contains(definition.Servers, o.Server))
		} else {
			valid = valid && (o.Server == "" || slices.Contains(factServers(), o.Server) || slices.Contains(definition.Servers, o.Server)) && o.Orientation == "" && !o.Kiosk && !o.Sleep
		}
		if !valid {
			http.Error(w, "invalid settings", 400)
			return
		}
		encoded, _ := json.Marshal(o)
		options = string(encoded)
	}
	var result sql.Result
	if pairing {
		result, err = s.db.ExecContext(r.Context(), `UPDATE tablet_installations SET device=$1,profile=$2,revision=1,code_hash=NULL,request_id=NULL,peer='',hardware='{}',last_seen=NULL,options=coalesce($6::jsonb,options)
 WHERE (($7='' AND code_hash=$3) OR ($7<>'' AND request_id=$7 AND last_seen>$4::timestamptz-interval '45 seconds')) AND expires>$4 AND device IS NULL AND app=$5`, id, body.Profile, hash(strings.ToLower(body.Code)), s.now(), body.App, options, body.Request)
	} else {
		result, err = s.db.ExecContext(r.Context(), `UPDATE tablet_installations SET profile=$2, options=coalesce($4::jsonb,options),revision=revision+(profile<>$2 OR options<>coalesce($4::jsonb,options))::int WHERE device=$1 AND app=$3`, id, body.Profile, body.App, options)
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

// Compare the last cursor seen by the administrator under the row lock.
// Replaying a request (even after revocation and re-enrolment) cannot queue it twice.
func (s *registry) reload(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	var body struct {
		Cursor   string
		Revision int
	}
	if !decode(w, r, &body) {
		return
	}
	result, err := s.db.ExecContext(r.Context(), `UPDATE tablet_installations
 SET command=gen_random_uuid()::text,outcome='queued'
 WHERE device=$1 AND command=$2 AND revision=$3 AND applied=revision
 AND apk<>'' AND outcome IN ('','done','error')`, r.PathValue("id"), body.Cursor, body.Revision)
	if err != nil {
		storageError(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "refresh registry", 409)
		return
	}
	w.WriteHeader(202)
}

func (s *registry) report(w http.ResponseWriter, r *http.Request) {
	var sample struct {
		Telemetry                    *reportStats
		Screen, Action               string
		APK, Build, Command, Outcome string
		Ready                        bool
		Applied                      int
		Responsive                   *bool
	}
	if r.Method == "POST" {
		if !decode(w, r, &sample) {
			return
		}
		if !sample.Telemetry.valid() || !version.MatchString(sample.APK) || !version.MatchString(sample.Build) ||
			sample.Ready && sample.Build == "" || len(sample.Command) > 48 ||
			!slices.Contains([]string{"", "form", "dirty", "sending", "unknown", "loading", "done", "error"}, sample.Outcome) ||
			sample.Outcome == "done" && !sample.Ready || sample.Applied < 0 || !name.MatchString(sample.Screen) || sample.Responsive == nil || sample.Action != "" && !name.MatchString(sample.Action) {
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
		row = s.db.QueryRowContext(r.Context(), `SELECT coalesce(device,''),coalesce(profile,''),revision,expires,app,options,applied,'' FROM tablet_installations WHERE token_hash=$1`, hash(token))
	} else {
		row = s.db.QueryRowContext(r.Context(), `UPDATE tablet_installations SET last_seen=$2,screen=$3,responsive=$4,applied=CASE WHEN $5 BETWEEN 0 AND revision THEN $5 ELSE applied END,
 apk=$6,build=$7,ready=$8,confirmed=CASE WHEN $8 THEN $2 ELSE confirmed END,
 outcome=CASE WHEN command=$9 AND outcome NOT IN ('','done','error') AND $10<>'' THEN $10 ELSE outcome END
 WHERE token_hash=$1
 RETURNING coalesce(device,''),coalesce(profile,''),revision,expires,app,options,applied,
 CASE WHEN outcome IN ('','done','error') THEN '' ELSE command END`, hash(token), s.now().UTC().Truncate(time.Microsecond), sample.Screen, *sample.Responsive, sample.Applied, sample.APK, sample.Build, sample.Ready, sample.Command, sample.Outcome)
	}
	err := row.Scan(&cfg.Device, &cfg.Profile, &cfg.Revision, &expires, &cfg.App, &cfg.Options, &cfg.Applied, &cfg.Reload)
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
		if _, err := s.db.ExecContext(r.Context(), "UPDATE tablet_installations SET last_seen=$2 WHERE token_hash=$1 AND device IS NULL", hash(token), s.now()); err != nil {
			storageError(w, err)
			return
		}
		w.WriteHeader(202)
		return
	}
	if sample.Responsive != nil {
		s.observations.record(cfg, sample.Screen, sample.Action, sample.Ready, sample.Telemetry)
	}
	if r.Header.Get("X-Tablet-Signing") == "v1" {
		var key string
		if err := s.db.QueryRowContext(r.Context(), "SELECT proof_key FROM tablet_installations WHERE token_hash=$1 AND device=$2 AND revision=$3", hash(token), cfg.Device, cfg.Revision).Scan(&key); err != nil {
			storageError(w, err)
			return
		}
		w.Header().Set("X-Tablet-Signing", key)
	}
	cfg.defaultServer()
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
		s.observations.write(w, d)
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
	for retry := 0; err != nil && retry < 20; retry++ {
		time.Sleep(time.Second)
		db, err = openDB(dsn)
	}
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	s.db = db
	server := http.Server{Addr: "127.0.0.1:8787", Handler: s.routes(), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	if verify := os.Getenv("AUTHELIA_VERIFY_URL"); verify != "" {
		if s.proxy == nil {
			log.Fatal("gateway requires forward_auth")
		}
		server.Handler = s.gateway(verify)
		server.Addr = ":8787"
	}
	log.Fatal(server.ListenAndServe())
}
