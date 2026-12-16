package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRuntimeForm(t *testing.T) {
	db := testDB(t)
	s := &registry{db: db, now: time.Now, admin: secret(32)}
	t.Cleanup(func() { db.Exec("DELETE FROM tablet_forms WHERE app='fact'") })
	call := func(method, path, key, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, expected %d", method, path, w.Code, status)
		}
		return w.Body.String()
	}
	var d struct{ Token, Code string }
	if err := json.Unmarshal([]byte(call("POST", "/v1/enroll", "", "{}", 201)), &d); err != nil {
		t.Fatal(err)
	}
	path := "/v1/admin/devices/form-test"
	formPath := "/v1/admin/forms/fact"
	schema := `{"revision":0,"servers":["https://new.example/fact"],"fields":[{"label":"Mode","key":"mode","type":"select","choices":["one","two"],"required":true,"default":"one"}]}`
	call("PUT", formPath, d.Token, schema, 401)
	call("PUT", formPath, s.admin, strings.Replace(schema, "https://", "http://", 1), 400)
	call("PUT", formPath, s.admin, schema, 200)
	call("PUT", formPath, s.admin, schema, 409)
	payload := `{"code":"` + d.Code + `","app":"fact","profile":"place","options":{"interval":8,"server":"https://new.example/fact","values":{"mode":"two"}}}`
	call("PUT", path, s.admin, strings.Replace(payload, "two", "three", 1), 400)
	call("PUT", path, s.admin, strings.Replace(payload, "mode", "other", 1), 400)
	call("PUT", path, s.admin, payload, 204)
	before := call("GET", "/v1/me", d.Token, "", 200)
	if !strings.Contains(before, `"mode":"two"`) {
		t.Fatal(before)
	}
	call("PUT", formPath, s.admin, `{"revision":1,"fields":[],"servers":[]}`, 200)
	if call("GET", "/v1/me", d.Token, "", 200) != before {
		t.Fatal("form updates must not change an existing assignment")
	}
	call("DELETE", path, s.admin, "", 204)
}

func TestDestinations(t *testing.T) {
	for _, server := range []string{"http://10.1.2.3:30100", "https://host.example:9443"} {
		if !validDestination("scada", server) {
			t.Fatal(server)
		}
	}
	for _, server := range []string{"http://example.org", "http://127.0.0.1", "https://host.example#fragment", "https://user@host.example", "https://host.example:99999", "https://host.example?x=1"} {
		if validDestination("scada", server) {
			t.Fatal(server)
		}
	}
}
