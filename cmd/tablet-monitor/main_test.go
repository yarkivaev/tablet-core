package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestTargets(t *testing.T) {
	for _, bad := range []string{`[]`, `[{"device":"tablet-1","ip":"127.0.0.1"}]`, `[{"device":"bad","ip":"8.8.8.8"}]`, `[{"device":"bad","ip":"10.0.0.1","ref":"../"}]`} {
		if _, e := inventory(bad); e == nil {
			t.Fatal(bad)
		}
	}
	if _, e := inventory(`[{"device":"fact-1","ip":"10.0.0.1"}]`); e != nil {
		t.Fatal(e)
	}
	s := series{seen: map[int]bool{}}
	s.add(1, 1)
	s.add(1, 2)
	s.add(2, 3)
	if s.sum != 4 || s.duplicates != 1 || s.received != 2 || s.max != 3 {
		t.Fatal(s)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestMDM(t *testing.T) {
	old := client.Transport
	defer func() { client.Transport = old }()
	ap := "private1"
	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body := `{"status":"OK","data":{"updatedAt":1234567}}`
		if strings.HasSuffix(r.URL.Path, "telemetry") {
			body = `{"status":"OK","data":{"dynamic":{"wifiBssid":"` + ap + `","batteryPct":2,"chargingSource":"none"}}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	m := monitor{token: "demo", previous: map[string]observation{}}
	items := []target{{Device: "demo", Ref: "id"}}
	m.collect(items)
	ap = "private2"
	s := m.collect(items)
	if strings.Contains(s, "private") || !strings.Contains(s, `tablet_ap_changes_total{device="demo"} 1`) || !strings.Contains(s, `tablet_power_connected{device="demo"} 0`) {
		t.Fatal(s)
	}
}

func TestRelay(t *testing.T) {
	old := client.Transport
	defer func() { client.Transport = old }()
	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body := `{"status":"success","data":{"result":[{"metric":{"device":"tablet-1","action":"boot"},"value":[1,"1000"]},{"metric":{"device":"tablet-1","action":"private"},"value":[1,"1000"]}]}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	seen := map[string]int64{}
	if !mirror(map[string]bool{"tablet-1": true}, seen) || len(seen) != 1 || seen["tablet-1/boot"] != 1000 {
		t.Fatal(seen)
	}
}
