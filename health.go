package main

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type endpointHealth struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	Reachable bool   `json:"reachable"`
	LatencyMS int64  `json:"latency_ms"`
}

// Probe only a registered literal IP and fixed controller ports. No arbitrary
// hostnames, user-supplied URLs, credentials or application requests.
func controllerIP(value string) string {
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return ""
	}
	return ip.String()
}
func probeEndpoints(ctx context.Context, checks []endpointHealth) {
	var wg sync.WaitGroup
	for i := range checks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			start := time.Now()
			d := net.Dialer{Timeout: 1500 * time.Millisecond}
			c, e := d.DialContext(ctx, "tcp", checks[i].Address)
			checks[i].LatencyMS = time.Since(start).Milliseconds()
			if e == nil {
				checks[i].Reachable = true
				c.Close()
			}
		}(i)
	}
	wg.Wait()
}
func targetHealth(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("target")
	if !vmNamePattern.MatchString(id) || len(r.URL.Query()["target"]) != 1 {
		fail(w, 400, "Select a registered desktop target")
		return
	}
	if !lock(r.Context()) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	list, e := readVMs(ctx)
	if e != nil {
		<-gate
		fail(w, 502, "Target registry unavailable")
		return
	}
	v := findVM(list, id)
	if v == nil {
		<-gate
		fail(w, 404, "Registered target not found")
		return
	}
	checks := []endpointHealth{}
	ip := controllerIP(v.Address)
	if ip != "" {
		for i, name := range []string{"Computer controller", "Browser controller", "Terminal controller"} {
			checks = append(checks, endpointHealth{Name: name, Address: net.JoinHostPort(ip, strconv.Itoa(8000+i))})
		}
	}
	m, me := loadMapping(id)
	if me == nil {
		checks = append(checks, endpointHealth{Name: "Local VNC tunnel", Address: net.JoinHostPort("127.0.0.1", strconv.Itoa(m.Port))})
	}
	<-gate
	probeEndpoints(r.Context(), checks)
	writeJSON(w, 200, map[string]any{"target": v.ID, "os": v.OS, "registered_address": v.Address, "checks": checks, "viewer_configured": me == nil, "sampled_at": time.Now().UTC(), "note": "TCP reachability only. Does not verify controller TLS/authentication, interactive desktop, Chromium/CDP, or actual agent execution. Targets registered by hostname are not actively probed."})
}
