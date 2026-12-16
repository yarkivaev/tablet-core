package main

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"regexp"
	"time"
)

// Device-reported hints, never credentials or proof of identity.
type hardware struct {
	Brand   string `json:"brand,omitempty"`
	Model   string `json:"model,omitempty"`
	Android string `json:"android,omitempty"`
	APK     string `json:"apk,omitempty"`
	LocalIP string `json:"localIp,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
}

func (h *hardware) Scan(value any) error { return json.Unmarshal(value.([]byte), h) }

var label = regexp.MustCompile(`^[\pL\pN ._()+/-]{0,80}$`)

func (h hardware) valid() bool {
	ip, err := netip.ParseAddr(h.LocalIP)
	return (h.LocalIP == "" || err == nil && ip.Zone() == "" && ip.IsGlobalUnicast()) &&
		label.MatchString(h.Brand) && label.MatchString(h.Model) && version.MatchString(h.Android) && version.MatchString(h.APK) &&
		h.Width >= 0 && h.Width <= 16384 && h.Height >= 0 && h.Height <= 16384
}

type enrollment struct {
	Active  bool       `json:"active"`
	ID      string     `json:"id"`
	App     string     `json:"app"`
	Peer    string     `json:"peer"`
	Info    hardware   `json:"info"`
	Created time.Time  `json:"created"`
	Expires time.Time  `json:"expires"`
	Last    *time.Time `json:"last"`
}

func (s *registry) requests(r *http.Request) ([]enrollment, error) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT request_id,app,peer,hardware,requested,expires,last_seen
 FROM tablet_installations WHERE device IS NULL AND expires>$1 ORDER BY requested,request_id`, s.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []enrollment{}
	for rows.Next() {
		var e enrollment
		if err = rows.Scan(&e.ID, &e.App, &e.Peer, &e.Info, &e.Created, &e.Expires, &e.Last); err != nil {
			return nil, err
		}
		e.Active = e.Last != nil && s.now().Sub(*e.Last) < 45*time.Second
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *registry) reject(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	result, err := s.db.ExecContext(r.Context(), `DELETE FROM tablet_installations WHERE request_id=$1 AND device IS NULL AND expires>$2`, r.PathValue("request"), s.now())
	changed(w, result, err)
}
