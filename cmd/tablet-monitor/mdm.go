package main

import (
	"bytes"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

var androidCodes = []string{"boot", "connectivityChange", "lowBattery", "kioskCrashLoop", "appUninstalled"}

type observation struct {
	latest           map[string]int64
	totals           map[string]int64
	event            int64
	ap               string
	boot             int64
	changes, reboots int
}
type monitor struct {
	token    string
	previous map[string]observation
}

func (m *monitor) fetch(path string, body []byte, dst any) bool {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, _ := http.NewRequest(method, "http://mdmesh-server:8080/rest/"+path, bytes.NewReader(body))
	if body == nil {
		req.Header.Set("Authorization", "Bearer "+m.token)
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		m.token = ""
	}
	return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(dst) == nil
}
func (m *monitor) read(ref, suffix string, dst any) bool {
	if m.token == "" {
		// MDMesh v0.4's login representation. Use only the read-only monitor account.
		raw, _ := json.Marshal(map[string]string{"login": os.Getenv("MDM_LOGIN"), "password": fmt.Sprintf("%X", md5.Sum([]byte(os.Getenv("MDM_PASSWORD"))))})
		var auth struct {
			Token string `json:"id_token"`
		}
		if !m.fetch("public/jwt/login", raw, &auth) || auth.Token == "" {
			return false
		}
		m.token = auth.Token
	}
	row := struct {
		Status string
		Data   any
	}{Data: dst}
	return m.fetch("private/agent/v1/devices/"+ref+"/"+suffix, nil, &row) && row.Status == "OK" && row.Data != nil
}

type dynamic struct {
	BatteryPct, BatteryTempC, WifiRssi, WifiLinkSpeedMbps, FreeRamBytes, FreeStorageBytes, UptimeMs *float64
	ScreenOn, KioskActive                                                                           *bool
	WifiBssid, ChargingSource                                                                       string
	LastBootAt                                                                                      int64
}

func (m *monitor) collect(items []target) string {
	var out strings.Builder
	for _, d := range items {
		if d.Ref == "" {
			continue
		}
		var state struct{ UpdatedAt int64 }
		var t struct{ Dynamic *dynamic }
		emit := func(name string, val any) { fmt.Fprintf(&out, "tablet_%s{device=%q} %v\n", name, d.Device, val) }
		if !m.read(d.Ref, "state", &state) || state.UpdatedAt <= 0 || !m.read(d.Ref, "telemetry", &t) || t.Dynamic == nil {
			emit("mdm_up", 0)
			continue
		}
		emit("mdm_up", 1)
		emit("mdm_last_seen_seconds", state.UpdatedAt/1000)
		x := t.Dynamic
		for key, v := range map[string]*float64{"battery_percent": x.BatteryPct, "temperature_celsius": x.BatteryTempC, "wifi_rssi_dbm": x.WifiRssi, "wifi_link_mbps": x.WifiLinkSpeedMbps, "free_ram_bytes": x.FreeRamBytes, "free_storage_bytes": x.FreeStorageBytes} {
			if v != nil {
				emit(key, *v)
			}
		}
		if x.UptimeMs != nil {
			emit("uptime_seconds", *x.UptimeMs/1000)
		}
		if x.LastBootAt > 0 {
			emit("boot_seconds", x.LastBootAt/1000)
		}
		if x.ChargingSource != "" {
			emit("power_connected", bit(x.ChargingSource != "none"))
		}
		if x.ScreenOn != nil {
			emit("display_on", bit(*x.ScreenOn))
		}
		if x.KioskActive != nil {
			emit("kiosk_active", bit(*x.KioskActive))
		}
		a := m.previous[d.Device]
		if x.WifiBssid != "" && x.WifiBssid != "02:00:00:00:00:00" {
			if a.ap != "" && a.ap != x.WifiBssid {
				a.changes++
			}
			a.ap = x.WifiBssid
		}
		if x.LastBootAt > 0 {
			if a.boot > 0 && x.LastBootAt-a.boot > 60000 {
				a.reboots++
			}
			a.boot = x.LastBootAt
		}
		var events []struct {
			Ts   int64
			Type string
		}
		if m.read(d.Ref, "events", &events) {
			emit("mdm_events_up", 1)
			if a.event == 0 {
				a.latest = map[string]int64{}
				a.totals = map[string]int64{}
				a.event = time.Now().Add(-time.Hour).UnixMilli()
			}
			last := a.event
			for _, e := range events {
				if e.Ts <= a.event || e.Ts > time.Now().Add(time.Minute).UnixMilli() || !slices.Contains(androidCodes, e.Type) {
					continue
				}
				slog.Info("tablet.android", "device", d.Device, "action", e.Type, "occurred_ms", e.Ts)
				a.latest[e.Type] = max(a.latest[e.Type], e.Ts)
				a.totals[e.Type]++
				last = max(last, e.Ts)
			}
			a.event = last
			for _, code := range androidCodes {
				fmt.Fprintf(&out, "tablet_android_events_total{device=%q,action=%q} %d\n", d.Device, code, a.totals[code])
				if a.latest[code] > 0 {
					fmt.Fprintf(&out, "tablet_android_event_timestamp_milliseconds{device=%q,action=%q} %d\n", d.Device, code, a.latest[code])
				}
			}
		} else {
			emit("mdm_events_up", 0)
		}
		m.previous[d.Device] = a
		emit("ap_changes_total", a.changes)
		emit("reboots_total", a.reboots)
	}
	return out.String()
}
func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
