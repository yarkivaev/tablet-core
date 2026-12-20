package main

import (
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type reportStats struct {
	Events, Pending, LoadMs, Phase, Journal string
	Errors                                  int
}

// Counts, kind, failure class, attempts, status and creation time only.
var journalPattern = regexp.MustCompile(`^[0-9]{1,8}/[0-9]{1,8}/(respond|retag)/(legacy|conflict|refused|network|retry|unconfirmed)/[0-9]{1,8}/(0|[45][0-9]{2})/[0-9]{13}$`)

var codes = []string{"start", "form", "input", "save", "cancel", "api_error", "js_error", "flutter_error", "webview_error", "stall", "android_error", "registry_error", "opened"}

func number(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 86400000 {
		return -1
	}
	return n
}
func (r *reportStats) valid() bool {
	if r == nil {
		return true
	}
	if r.Journal != "" && !journalPattern.MatchString(r.Journal) {
		return false
	}
	if len(r.Events) > 768 || r.Errors < 0 || r.Errors > 100000 || !slices.Contains([]string{"", "form", "dirty", "sending", "idle", "unknown"}, r.Phase) {
		return false
	}
	for _, v := range []string{r.Pending, r.LoadMs} {
		if v != "" && number(v) < 0 {
			return false
		}
	}
	if r.Events != "" {
		events := strings.Split(r.Events, ",")
		if len(events) > 128 {
			return false
		}
		for _, e := range events {
			if !slices.Contains(codes, e) {
				return false
			}
		}
	}
	return true
}

type activity struct {
	Last   reportStats
	Counts map[string]int64
	Screen string
	Ready  bool
}
type observations struct {
	sync.Mutex
	Rows map[string]*activity
}

func (o *observations) record(c configuration, screen, action string, ready bool, r *reportStats) {
	o.Lock()
	defer o.Unlock()
	if o.Rows == nil {
		o.Rows = make(map[string]*activity)
	}
	a := o.Rows[c.Device]
	if a == nil {
		a = &activity{Counts: map[string]int64{}}
		o.Rows[c.Device] = a
	}
	if a.Screen != screen || a.Ready != ready {
		slog.Info("tablet.state", "device", c.Device, "app", c.App, "screen", screen, "ready", ready)
		a.Screen = screen
		a.Ready = ready
	}
	inc := func(code string, n int) {
		if n <= 0 || !slices.Contains(codes, code) {
			return
		}
		a.Counts[code] += int64(n)
		slog.Info("tablet.action", "device", c.Device, "app", c.App, "screen", screen, "action", code, "count", n)
	}
	inc(action, 1)
	if r != nil && r.Journal != "" && r.Journal != a.Last.Journal {
		slog.Info("tablet.recovery", "device", c.Device, "journal", r.Journal)
	}
	a.Last = reportStats{}
	if r != nil {
		a.Last = *r
		inc("registry_error", r.Errors)
		for _, event := range strings.Split(r.Events, ",") {
			inc(event, 1)
		}
	}
}
func (o *observations) write(w io.Writer, d installation) {
	fmt.Fprintf(w, "tablet_info{device=%q,app=%q,profile=%q,apk=%q,build=%q} 1\n", d.Device, d.App, d.Profile, d.APK, d.Build)
	fmt.Fprintf(w, "tablet_config_applied{device=%q} %d\n", d.Device, bit(d.Applied == d.Revision))
	if d.Last != nil {
		fmt.Fprintf(w, "tablet_last_seen_seconds{device=%q} %d\n", d.Device, d.Last.Unix())
	}
	if d.Confirmed != nil {
		fmt.Fprintf(w, "tablet_confirmed_seconds{device=%q} %d\n", d.Device, d.Confirmed.Unix())
	}
	if d.Outcome != "" {
		fmt.Fprintf(w, "tablet_refresh{device=%q,outcome=%q} 1\n", d.Device, d.Outcome)
	}
	if d.Online {
		fmt.Fprintf(w, "tablet_ready{device=%q} %d\n", d.Device, bit(d.Ready))
	}
	o.Lock()
	defer o.Unlock()
	a := o.Rows[d.Device]
	if a == nil {
		return
	}
	for _, code := range codes {
		fmt.Fprintf(w, "tablet_events_total{device=%q,action=%q} %d\n", d.Device, code, a.Counts[code])
	}
	if !d.Online {
		return
	}
	r := a.Last
	if v := number(r.Pending); v >= 0 {
		fmt.Fprintf(w, "tablet_pending_writes{device=%q} %d\n", d.Device, v)
	}
	if v := number(r.LoadMs); v >= 0 {
		fmt.Fprintf(w, "tablet_load_seconds{device=%q} %.3f\n", d.Device, float64(v)/1000)
	}
	if r.Phase != "" {
		fmt.Fprintf(w, "tablet_phase{device=%q,phase=%q} 1\n", d.Device, r.Phase)
	}
}
