package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLifecycle(t *testing.T) {
	now := time.Now()
	s := &registry{admin: "admin", db: testDB(t), now: func() time.Time { return now }}
	handler := s.routes()
	call := func(method, path, key, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: expected %d, got %d", method, path, status, w.Code)
		}
		return w.Body.String()
	}
	enroll := func() (string, string) {
		var result struct{ Token, Code string }
		if err := json.Unmarshal([]byte(call("POST", "/v1/enroll", "", "", 201)), &result); err != nil {
			t.Fatal(err)
		}
		return result.Token, result.Code
	}
	token, code := enroll()
	path := "/v1/admin/devices/display-1"
	body := `{"code":"` + code + `","profile":"line-a"}`
	call("GET", "/v1/me", token, "", 202)
	call("PUT", path, token, body, 401)
	call("PUT", path, "admin", body, 204)
	call("PUT", path+"b", "admin", body, 404)
	call("PUT", path, "admin", `{"profile":"line-b"}`, 204)
	call("POST", "/v1/heartbeat", token, `{"screen":"private text","responsive":true}`, 400)
	config := call("POST", "/v1/heartbeat", token, `{"screen":"overview","responsive":true,"action":"opened"}`, 200)
	if !strings.Contains(config, `"revision":2`) {
		t.Fatal(config)
	}
	call("GET", "/metrics", token, "", 401)
	metrics := call("GET", "/metrics", "admin", "", 200)
	if !strings.Contains(metrics, `tablet_screen_active{device="display-1",screen="overview"} 1`) || strings.Contains(metrics, token) {
		t.Fatal("invalid metrics")
	}
	now = now.Add(90 * time.Second)
	metrics = call("GET", "/metrics", "admin", "", 200)
	if strings.Contains(metrics, "screen") || !strings.Contains(metrics, `tablet_online{device="display-1"} 0`) {
		t.Fatal(metrics)
	}
	call("DELETE", path, "admin", "", 204)
	call("GET", "/v1/me", token, "", 401)
	expired, _ := enroll()
	now = now.Add(5 * time.Minute)
	call("GET", "/v1/me", expired, "", 410)
}

func TestAdminPersistence(t *testing.T) {
	s := &registry{admin: secret(32), db: testDB(t), now: time.Now}
	req := func(method, path, key, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Origin", "http://"+r.Host)
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("expected %d, got %d", status, w.Code)
		}
		return w.Body.String()
	}
	var first, second struct{ Token, Code string }
	for _, d := range []*struct{ Token, Code string }{&first, &second} {
		if err := json.Unmarshal([]byte(req("POST", "/v1/enroll", "", "", 201)), d); err != nil {
			t.Fatal(err)
		}
	}
	list := "/v1/admin/devices"
	path := list + "/station-1"
	req("GET", list, first.Token, "", 401)
	req("PUT", path, s.admin, `{"profile":"OTC-1","code":"`+first.Code+`"}`, 204)
	req("PUT", path, s.admin, `{"profile":"RC-12","code":"`+second.Code+`"}`, 409)
	req("PUT", path, s.admin, `{"profile":"OTC-1"}`, 204)
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	s.db = testDB(t)
	cfg := req("GET", "/v1/me", first.Token, "", 200)
	if !strings.Contains(cfg, `"revision":1`) || !strings.Contains(cfg, "OTC-1") {
		t.Fatal(cfg)
	}
	rows := req("GET", list, s.admin, "", 200)
	if !strings.Contains(rows, "station-1") || strings.Contains(rows, second.Code) || strings.Contains(rows, first.Token) {
		t.Fatal("incorrect admin list")
	}
	req("DELETE", path, s.admin, "", 204)
}
