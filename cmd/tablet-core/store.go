package main

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/lib/pq"
)

const schema = `CREATE TABLE IF NOT EXISTS tablet_installations (
 token_hash bytea PRIMARY KEY,
 code_hash bytea UNIQUE,
 expires timestamptz NOT NULL,
 device text UNIQUE,
 profile text,
 revision integer NOT NULL DEFAULT 0,
 last_seen timestamptz,
 screen text NOT NULL DEFAULT '',
 responsive boolean NOT NULL DEFAULT false,
 CHECK ((device IS NULL AND code_hash IS NOT NULL AND profile IS NULL)
 OR (device IS NOT NULL AND code_hash IS NULL AND profile IS NOT NULL))
);
ALTER TABLE tablet_installations
 ADD COLUMN IF NOT EXISTS proof_key text DEFAULT (gen_random_uuid()::text || gen_random_uuid()::text),
 ADD COLUMN IF NOT EXISTS request_id text DEFAULT gen_random_uuid()::text,
 ADD COLUMN IF NOT EXISTS requested timestamptz NOT NULL DEFAULT now(),
 ADD COLUMN IF NOT EXISTS hardware jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS peer text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS app text NOT NULL DEFAULT 'fact',
 ADD COLUMN IF NOT EXISTS options jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN IF NOT EXISTS applied integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS command text NOT NULL DEFAULT gen_random_uuid()::text,
 ADD COLUMN IF NOT EXISTS outcome text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS apk text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS build text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS ready boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS confirmed timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS pending_request_id ON tablet_installations (request_id) WHERE device IS NULL;
CREATE TABLE IF NOT EXISTS tablet_used_proofs (mac text PRIMARY KEY, expires timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS tablet_forms (app text PRIMARY KEY, definition jsonb NOT NULL)`

func openDB(dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func hash(value string) []byte {
	digest := sha256.Sum256([]byte(value))
	return digest[:]
}

func storageError(w http.ResponseWriter, err error) {
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		http.Error(w, "already assigned", 409)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "not found", 404)
		return
	}
	log.Printf("registry: %v", err)
	http.Error(w, "registry unavailable", 503)
}

type installation struct {
	PendingWrites string `json:"pendingWrites,omitempty"`
	Journal       string `json:"journal,omitempty"`
	configuration
	Cursor     string     `json:"cursor"`
	Outcome    string     `json:"outcome"`
	APK        string     `json:"apk"`
	Build      string     `json:"build"`
	Ready      bool       `json:"ready"`
	Confirmed  *time.Time `json:"confirmed"`
	Last       *time.Time `json:"last"`
	Screen     string     `json:"screen"`
	Responsive bool       `json:"responsive"`
	Online     bool       `json:"online"`
}

func (s *registry) snapshot(r *http.Request) ([]installation, error) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT device,profile,revision,app,options,applied,last_seen,screen,responsive,command,outcome,apk,build,ready,confirmed
 FROM tablet_installations WHERE device IS NOT NULL ORDER BY device`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []installation{}
	for rows.Next() {
		var d installation
		if err := rows.Scan(&d.Device, &d.Profile, &d.Revision, &d.App, &d.Options, &d.Applied, &d.Last, &d.Screen, &d.Responsive, &d.Cursor, &d.Outcome, &d.APK, &d.Build, &d.Ready, &d.Confirmed); err != nil {
			return nil, err
		}
		d.defaultServer()
		d.Online = d.Last != nil && s.now().Sub(*d.Last) < 90*time.Second
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *registry) list(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	devices, err := s.snapshot(r)
	if err != nil {
		storageError(w, err)
		return
	}
	s.observations.Lock()
	for i := range devices {
		d := &devices[i]
		if a := s.observations.Rows[d.Device]; d.Online && a != nil {
			d.PendingWrites = a.Last.Pending
			d.Journal = a.Last.Journal
		}
	}
	s.observations.Unlock()
	pending, err := s.requests(r)
	if err != nil {
		storageError(w, err)
		return
	}
	forms := map[string]form{}
	for _, app := range []string{"fact", "scada"} {
		f, err := s.form(r, app)
		if err != nil {
			storageError(w, err)
			return
		}
		forms[app] = f
	}
	reply(w, 200, map[string]any{"forms": forms, "devices": devices, "origins": hmiOrigins(), "servers": map[string][]string{"scada": hmiOrigins(), "fact": factServers()}, "pending": len(pending), "requests": pending})
}
