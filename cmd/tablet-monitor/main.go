// Fixed inventory only. No HTTP query, DNS name or device-supplied address selects a target.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type target struct{ Device, IP, Ref string }

var deviceRE = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")
var refRE = regexp.MustCompile("^[0-9a-f-]{36}$")

func inventory(raw string) ([]target, error) {
	var items []target
	if err := json.Unmarshal([]byte(raw), &items); err != nil || len(items) == 0 || len(items) > 128 {
		return nil, fmt.Errorf("invalid inventory")
	}
	used := map[string]bool{}
	for _, d := range items {
		ip, e := netip.ParseAddr(d.IP)
		if e != nil || !ip.Is4() || !ip.IsPrivate() || !deviceRE.MatchString(d.Device) || used[d.Device] || used[d.IP] || d.Ref != "" && (!refRE.MatchString(d.Ref) || used[d.Ref]) {
			return nil, fmt.Errorf("invalid or duplicate tablet target")
		}
		used[d.Device] = true
		used[d.IP] = true
		used[d.Ref] = true
	}
	return items, nil
}

type series struct {
	sent, received, duplicates int
	sum, max                   float64
	seen                       map[int]bool
}

func (s *series) add(seq int, seconds float64) {
	if s.seen[seq] {
		s.duplicates++
		return
	}
	s.seen[seq] = true
	s.received++
	s.sum += seconds
	s.max = max(s.max, seconds)
}
func probe(d target, site string) string {
	labels := fmt.Sprintf("device=%q,source=%q", d.Device, site)
	fail := fmt.Sprintf("tablet_probe_up{%s} 0\n", labels)
	conn, err := icmp.ListenPacket("udp4", "0.0.0.0")
	if err != nil {
		return fail
	}
	defer conn.Close()
	addr := &net.UDPAddr{IP: net.ParseIP(d.IP)}
	nonce := make([]byte, 16)
	rand.Read(nonce)
	var sent [5]time.Time
	s := series{seen: map[int]bool{}}
	start := time.Now()
	var buf [256]byte
	for i := range sent {
		packet := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{Seq: i, Data: nonce}}
		b, err := packet.Marshal(nil)
		if err != nil {
			return fail
		}
		sent[i] = time.Now()
		if _, err = conn.WriteTo(b, addr); err == nil {
			s.sent++
		}
		deadline := start.Add(time.Duration(i+1) * time.Second)
		if i == len(sent)-1 {
			deadline = deadline.Add(4 * time.Second)
		}
		conn.SetReadDeadline(deadline)
		for time.Now().Before(deadline) {
			n, peer, err := conn.ReadFrom(buf[:])
			if err != nil {
				if e, ok := err.(net.Error); ok && e.Timeout() {
					break
				}
				continue
			}
			from, ok := peer.(*net.UDPAddr)
			if !ok || !from.IP.Equal(addr.IP) {
				continue
			}
			reply, e := icmp.ParseMessage(1, buf[:n])
			if e != nil || reply.Type != ipv4.ICMPTypeEchoReply {
				continue
			}
			echo, ok := reply.Body.(*icmp.Echo)
			if !ok || echo.Seq < 0 || echo.Seq > i || !bytes.Equal(echo.Data, nonce) {
				continue
			}
			s.add(echo.Seq, time.Since(sent[echo.Seq]).Seconds())
		}
	}
	if s.sent == 0 {
		return fail
	}
	var out strings.Builder
	fmt.Fprintf(&out, "tablet_probe_up{%s} 1\ntablet_ping_loss_ratio{%s} %g\ntablet_ping_duplicates{%s} %d\n", labels, labels, 1-float64(s.received)/float64(len(sent)), labels, s.duplicates)
	if s.received > 0 {
		fmt.Fprintf(&out, "tablet_ping_seconds{%s} %g\ntablet_ping_max_seconds{%s} %g\n", labels, s.sum/float64(s.received), labels, s.max)
	}
	return out.String()
}

var client = &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func registry() string {
	req, _ := http.NewRequest("GET", "http://tablet-core:8787/tablets/metrics", nil)
	req.Host = "scada.svsokol.ru"
	req.Header.Set("Authorization", "Bearer "+os.Getenv("TABLET_METRICS_TOKEN"))
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if b, e := io.ReadAll(io.LimitReader(resp.Body, 4194304)); e == nil && resp.StatusCode == 200 && len(b) < 4194304 {
			return "tablet_registry_up 1\n" + string(b)
		}
	}
	return "tablet_registry_up 0\n"
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	items, err := inventory(os.Getenv("TARGETS"))
	if err != nil {
		log.Fatal(err)
	}
	site := os.Getenv("SOURCE")
	if !deviceRE.MatchString(site) {
		log.Fatal("source")
	}
	var latest atomic.Value
	latest.Store("")
	go func() {
		for {
			var wg sync.WaitGroup
			results := make([]string, len(items))
			for i, d := range items {
				wg.Add(1)
				go func() { defer wg.Done(); results[i] = probe(d, site) }()
			}
			wg.Wait()
			latest.Store(strings.Join(results, ""))
			time.Sleep(6 * time.Second)
		}
	}()
	if os.Getenv("TABLET_METRICS_TOKEN") != "" {
		go relay(items)
	}
	var hardware atomic.Value
	hardware.Store("")
	if os.Getenv("MDM_LOGIN") != "" {
		go func() {
			m := monitor{previous: map[string]observation{}}
			for {
				hardware.Store(m.collect(items))
				time.Sleep(time.Minute)
			}
		}()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		if os.Getenv("TABLET_METRICS_TOKEN") != "" {
			io.WriteString(w, registry())
		}
		fmt.Fprint(w, latest.Load(), hardware.Load())
	})
	srv := http.Server{Addr: ":9118", Handler: mux, ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 9 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
