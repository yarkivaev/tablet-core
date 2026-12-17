package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// The edge has remote write but no central log agent. Mirror the last timestamp
// per event type to the central JSON log without a new inbound port or secrets.
func relay(items []target) {
	allowed := map[string]bool{}
	for _, d := range items {
		allowed[d.Device] = true
	}
	seen := map[string]int64{}
	for {
		if !mirror(allowed, seen) {
			slog.Warn("tablet.relay.unavailable")
		}
		time.Sleep(30 * time.Second)
	}
}
func mirror(allowed map[string]bool, seen map[string]int64) bool {
	q := url.QueryEscape(`tablet_android_event_timestamp_milliseconds{edge_id="edge-2",service="tablet-monitor"}`)
	r, err := client.Get("http://prometheus-server.scada-monitor.svc.cluster.local/api/v1/query?query=" + q)
	if err != nil {
		return false
	}
	defer r.Body.Close()
	var response struct {
		Status string
		Data   struct {
			Result []struct {
				Metric struct{ Device, Action string }
				Value  []any
			}
		}
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&response) != nil || response.Status != "success" {
		return false
	}
	for _, row := range response.Data.Result {
		d, c := row.Metric.Device, row.Metric.Action
		if !allowed[d] || !slices.Contains(androidCodes, c) || len(row.Value) != 2 {
			continue
		}
		s, _ := row.Value[1].(string)
		ts, e := strconv.ParseInt(s, 10, 64)
		if e != nil || ts <= seen[d+"/"+c] || ts > time.Now().Add(time.Minute).UnixMilli() {
			continue
		}
		slog.Info("tablet.android", "device", d, "action", c, "occurred_ms", ts)
		seen[d+"/"+c] = ts
	}
	return true
}
