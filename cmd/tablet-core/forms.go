package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Default  any      `json:"default,omitempty"`
	Choices  []string `json:"choices,omitempty"`
}

type form struct {
	Revision int      `json:"revision"`
	Servers  []string `json:"servers"`
	Fields   []field  `json:"fields"`
}

var fieldKey = regexp.MustCompile(`^[a-z][A-Za-z0-9_]{0,39}$`)
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

func validDestination(app, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 256 || u.User != nil || !hostName.MatchString(u.Hostname()) || strings.Contains(u.Hostname(), "..") {
		return false
	}
	host := u.Hostname()
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port || n == 443 && u.Scheme == "https" {
			return false
		}
		host += ":" + port
	}
	if app == "fact" {
		return raw == "https://"+host+"/fact"
	}
	if raw == "https://"+host {
		return true
	}
	addr, err := netip.ParseAddr(u.Hostname())
	return err == nil && addr.IsPrivate() && raw == "http://"+host
}

func (f field) accepts(v any) bool {
	if v == nil || v == "" {
		return !f.Required
	}
	switch f.Type {
	case "text":
		value, ok := v.(string)
		return ok && len(value) <= 512 && (!f.Required || strings.TrimSpace(value) != "")
	case "number":
		n, ok := v.(float64)
		return ok && !math.IsInf(n, 0) && !math.IsNaN(n)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "select":
		value, ok := v.(string)
		return ok && slices.Contains(f.Choices, value)
	}
	return false
}

func (form form) valid(app string) bool {
	if form.Revision < 0 || len(form.Fields) > 24 || len(form.Servers) > 32 {
		return false
	}
	for i, server := range form.Servers {
		if !validDestination(app, server) || slices.Contains(form.Servers[:i], server) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, f := range form.Fields {
		if !fieldKey.MatchString(f.Key) || seen[f.Key] || f.Key == "constructor" || f.Key == "prototype" ||
			strings.TrimSpace(f.Label) == "" || len(f.Label) > 160 || !slices.Contains([]string{"text", "number", "boolean", "select"}, f.Type) ||
			(f.Type == "select") != (len(f.Choices) > 0) || len(f.Choices) > 40 || f.Default != nil && !f.accepts(f.Default) {
			return false
		}
		for i, v := range f.Choices {
			if strings.TrimSpace(v) == "" || len(v) > 128 || slices.Contains(f.Choices[:i], v) {
				return false
			}
		}
		seen[f.Key] = true
	}
	return true
}

func (form form) accepts(values map[string]any) bool {
	count := 0
	for _, f := range form.Fields {
		v, ok := values[f.Key]
		if ok {
			count++
		}
		if !f.accepts(v) {
			return false
		}
	}
	return count == len(values)
}

func (s *registry) form(r *http.Request, app string) (form, error) {
	f := form{Servers: []string{}, Fields: []field{}}
	var data []byte
	err := s.db.QueryRowContext(r.Context(), "SELECT definition FROM tablet_forms WHERE app=$1", app).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	err = json.Unmarshal(data, &f)
	return f, err
}

func (s *registry) saveForm(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(w, r) {
		return
	}
	app := r.PathValue("app")
	var f form
	if !decode(w, r, &f) {
		return
	}
	if (app != "scada" && app != "fact") || !f.valid(app) {
		http.Error(w, "invalid form", 400)
		return
	}
	previous := f.Revision
	f.Revision++
	data, _ := json.Marshal(f)
	var result sql.Result
	var err error
	if previous == 0 {
		result, err = s.db.ExecContext(r.Context(), "INSERT INTO tablet_forms(app,definition) VALUES($1,$2) ON CONFLICT DO NOTHING", app, string(data))
	} else {
		result, err = s.db.ExecContext(r.Context(), `UPDATE tablet_forms SET definition=$2 WHERE app=$1 AND (definition->>'revision')::int=$3`, app, string(data), previous)
	}
	if err != nil {
		storageError(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "form changed", 409)
		return
	}
	reply(w, 200, f)
}
