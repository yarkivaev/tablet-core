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
	s := &registry{admin: "admin", devices: map[string]*installation{}, now: func() time.Time { return now }}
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
