package main

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLifecycle(t *testing.T) {
	now := time.Now().Truncate(time.Second).Add(999 * time.Nanosecond)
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
	call("POST", "/v1/heartbeat", token, `{"screen":"overview","responsive":true,"telemetry":{"events":"form,save","loadMs":"125","pending":"2","phase":"sending","journal":"2/1/retag/network/3/0/1797763000000","errors":3}}`, 200)
	call("POST", "/v1/heartbeat", token, `{"screen":"overview","responsive":true,"telemetry":{"events":"private_data"}}`, 400)
	call("POST", "/v1/heartbeat", token, `{"screen":"overview","responsive":true,"telemetry":{"journal":"operator input"}}`, 400)
	devices := call("GET", "/v1/admin/devices", "admin", "", 200)
	if !strings.Contains(devices, `"pendingWrites":"2"`) || !strings.Contains(devices, `"journal":"2/1/retag/network/3/0/1797763000000"`) {
		t.Fatal(devices)
	}
	metrics = call("GET", "/metrics", "admin", "", 200)
	for _, line := range []string{`tablet_events_total{device="display-1",action="save"} 1`, `tablet_load_seconds{device="display-1"} 0.125`, `tablet_pending_writes{device="display-1"} 2`} {
		if !strings.Contains(metrics, line) {
			t.Fatal(metrics)
		}
	}
	now = now.Add(90 * time.Second)
	if strings.Contains(call("GET", "/v1/admin/devices", "admin", "", 200), "pendingWrites") {
		t.Fatal("stale queue shown as live")
	}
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

func TestBothApps(t *testing.T) {
	t.Setenv("TABLET_HMI_ORIGINS", "https://hmi.test")
	t.Setenv("TABLET_FACT_SERVERS", "https://one.test/fact,https://two.test/fact,http://unsafe.test/fact,https://user@one.test/fact")
	if len(factServers()) != 2 {
		t.Fatal("invalid trusted destinations")
	}
	for _, app := range []string{"fact", "scada"} {
		t.Run(app, func(t *testing.T) {
			db := testDB(t)
			s := &registry{admin: secret(32), db: db, now: time.Now}
			call := func(method, path, token, body string, status int) string {
				t.Helper()
				r := httptest.NewRequest(method, path, strings.NewReader(body))
				r.Header.Set("Authorization", "Bearer "+token)
				r.Header.Set("X-Tablet-App", app)
				w := httptest.NewRecorder()
				s.routes().ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s %s: %d", app, path, w.Code)
				}
				return w.Body.String()
			}
			path := "/v1/admin/devices/" + app + "-demo"
			for attempt := 0; attempt < 2; attempt++ {
				var pair struct{ Token, Code string }
				if err := json.Unmarshal([]byte(call("POST", "/v1/enroll", "", "{}", 201)), &pair); err != nil {
					t.Fatal(err)
				}
				o := settings{Interval: 7}
				places := []string{"OTC-1", "RC-12"}
				if app == "scada" {
					places = []string{"cm7", "cm8"}
					o.Server = "https://hmi.test"
					o.Orientation = "portrait"
					o.Kiosk = true
					call("PUT", path, s.admin, `{"profile":"cm7","code":"`+pair.Code+`"}`, 404)
				}
				if app == "fact" {
					call("PUT", path, s.admin, `{"code":"`+pair.Code+`","profile":"RC-12","options":{"server":"https://one.test.evil/fact","interval":7}}`, 400)
				}
				for i, place := range places {
					if app == "fact" {
						o.Server = factServers()[i]
					}
					data, _ := json.Marshal(map[string]any{"app": app, "profile": place, "code": pair.Code, "options": o})
					call("PUT", path, s.admin, string(data), 204)
					pair.Code = ""
					s = &registry{admin: s.admin, db: db, now: time.Now}
					var cfg configuration
					if err := json.Unmarshal([]byte(call("GET", "/v1/me", pair.Token, "", 200)), &cfg); err != nil {
						t.Fatal(err)
					}
					if cfg.App != app || !reflect.DeepEqual(cfg.Options, o) || cfg.Revision != i+1 || cfg.Profile != place {
						t.Fatal(cfg)
					}
					heartbeat, _ := json.Marshal(map[string]any{"applied": cfg.Revision, "screen": "settings", "responsive": true})
					call("POST", "/v1/heartbeat", pair.Token, string(heartbeat), 200)
					if !strings.Contains(call("GET", "/v1/admin/devices", s.admin, "", 200), `"applied":`+strconv.Itoa(i+1)) {
						t.Fatal("revision not applied")
					}
					if !strings.Contains(call("GET", "/metrics", s.admin, "", 200), app+"-demo") {
						t.Fatal("missing device")
					}
				}
				call("DELETE", path, s.admin, "", 204)
				call("GET", "/v1/me", pair.Token, "", 401)
			}
		})
	}
}

func TestReload(t *testing.T) {
	s := &registry{admin: "admin", db: testDB(t), now: time.Now}
	call := func(path, key, body string, status int) map[string]any {
		t.Helper()
		method := "POST"
		if strings.HasSuffix(path, "/demo") {
			method = "PUT"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d: %s", path, w.Code, w.Body.String())
		}
		var result map[string]any
		if status == 200 || status == 201 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	d := call("/v1/enroll", "", "", 201)
	path := "/v1/admin/devices/demo"
	call(path, "admin", `{"code":"`+d["code"].(string)+`","profile":"test"}`, 204)
	beat := func(id, state string) any {
		return call("/v1/heartbeat", d["token"].(string), `{"screen":"login","responsive":true,"applied":1,"apk":"1.2","build":"a","ready":true,"command":"`+id+`","outcome":"`+state+`"}`, 200)["reload"]
	}
	beat("", "")
	row := func() installation {
		rows, err := s.snapshot(httptest.NewRequest("GET", "/", nil))
		if err != nil {
			t.Fatal(err)
		}
		return rows[0]
	}
	prev := `{"revision":1,"cursor":"` + row().Cursor + `"}`
	call(path+"/reload", d["token"].(string), prev, 401)
	call(path+"/reload", "admin", prev, 202)
	call(path+"/reload", "admin", prev, 409)
	id := beat("stale", "done").(string)
	if id == "" || beat(id, "form") != id || row().Outcome != "form" {
		t.Fatal("lost pending command")
	}
	if beat(id, "done") != nil || beat(id, "loading") != nil || row().Outcome != "done" || row().Confirmed == nil {
		t.Fatal("invalid completion")
	}
	call(path+"/reload", "admin", prev, 409)
}
