package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReviewEnrollment(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	s := &registry{db: testDB(t), admin: secret(32), now: func() time.Time { return now }}
	handler := s.routes()
	call := func(method, path, key, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("X-Forwarded-For", "1.2.3.4")
		r.Header.Set("X-Tablet-App", "scada")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d want %d", method, path, w.Code, status)
		}
		return w.Body.String()
	}
	const root = "/v1/admin/devices"
	const dest = root + "/tablet-12"
	call("POST", "/v1/enroll", "", `{"localIp":"text"}`, 400)
	call("POST", "/v1/enroll", "", `{"model":"<script>"}`, 400)
	for _, mode := range []string{"approve", "reject", "expire"} {
		var cred struct{ Token, Code string }
		if err := json.Unmarshal([]byte(call("POST", "/v1/enroll", "", `{"localIp":"10.0.180.12","model":"M 1","android":"13","width":1920,"height":1200,"apk":"1.1.1"}`, 201)), &cred); err != nil {
			t.Fatal(err)
		}
		call("GET", root, cred.Token, "", 401)
		data := call("GET", root, s.admin, "", 200)
		var snapshot struct{ Requests []enrollment }
		if err := json.Unmarshal([]byte(data), &snapshot); err != nil {
			t.Fatal(err)
		}
		var id string
		for _, e := range snapshot.Requests {
			if e.Info.Model == "M 1" && e.Info.LocalIP == "10.0.180.12" && e.Peer == "192.0.2.1" {
				id = e.ID
			}
		}
		if id == "" || strings.Contains(data, cred.Token) || strings.Contains(data, cred.Code) {
			t.Fatal("missing request or credentials leaked")
		}
		body := `{"app":"scada","profile":"cm7","request":"` + id + `"}`
		reject := "/v1/admin/requests/" + id
		call("PUT", dest, s.admin, body, 404)
		call("GET", "/v1/me", cred.Token, "", 202)
		call("PUT", dest, cred.Token, body, 401)
		call("DELETE", reject, cred.Token, "", 401)
		call("PUT", dest, s.admin, strings.Replace(body, "scada", "fact", 1), 404)
		switch mode {
		case "approve":
			now = now.Add(time.Minute)
			call("PUT", dest, s.admin, body, 404)
			call("GET", "/v1/me", cred.Token, "", 202)
			call("PUT", dest, s.admin, body, 204)
			call("GET", "/v1/me", cred.Token, "", 200)
			call("DELETE", reject, s.admin, "", 404)
			call("DELETE", dest, s.admin, "", 204)
		case "reject":
			call("DELETE", reject, s.admin, "", 204)
			call("GET", "/v1/me", cred.Token, "", 401)
		case "expire":
			now = now.Add(5 * time.Minute)
			call("GET", "/v1/me", cred.Token, "", 410)
		}
		call("PUT", dest, s.admin, body, 404)
		if strings.Contains(call("GET", root, s.admin, "", 200), id) {
			t.Fatal("request still present")
		}
	}
}
