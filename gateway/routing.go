package main

import (
	"math"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

func handleWork(w http.ResponseWriter, r *http.Request) {
	kind := requestKindFromRequest(r)
	target := selectBackend(kind)
	if target == nil {
		http.Error(w, "no backend available", http.StatusServiceUnavailable)
		return
	}

	targetURL, err := url.Parse(target.URL)
	if err != nil {
		gatewayErrorsTotal.WithLabelValues(*mode, target.Name, string(kind)).Inc()
		http.Error(w, "bad backend url", http.StatusInternalServerError)
		return
	}

	stats := backendStats[target.URL]
	if *mode != "rr" {
		recordBestChoice(stats, kind)
	}
	recordStart(stats, kind)

	gatewayActiveRequests.WithLabelValues(*mode).Inc()
	defer gatewayActiveRequests.WithLabelValues(*mode).Dec()
	gatewayRequestsTotal.WithLabelValues(*mode, target.Name, string(kind)).Inc()

	start := time.Now()
	proxy := httputil.NewSingleHostReverseProxy(targetURL)

	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		req.URL.Path = "/work"
		query := req.URL.Query()
		query.Set("kind", string(kind))
		req.URL.RawQuery = query.Encode()
		req.Header.Set("X-Request-Type", string(kind))
	}

	proxy.ModifyResponse = func(resp *http.Response) error {
		duration := time.Since(start)
		recordResponse(stats, kind, duration, resp.StatusCode >= http.StatusInternalServerError)
		gatewayRequestDuration.WithLabelValues(*mode, target.Name, string(kind)).Observe(duration.Seconds())

		if resp.StatusCode >= http.StatusInternalServerError {
			gatewayErrorsTotal.WithLabelValues(*mode, target.Name, string(kind)).Inc()
		}

		resp.Header.Set("X-Selected-Backend", target.Name)
		resp.Header.Set("X-Gateway-Mode", *mode)
		resp.Header.Set("X-Request-Type", string(kind))
		return nil
	}

	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		duration := time.Since(start)
		recordResponse(stats, kind, duration, true)
		gatewayRequestDuration.WithLabelValues(*mode, target.Name, string(kind)).Observe(duration.Seconds())
		gatewayErrorsTotal.WithLabelValues(*mode, target.Name, string(kind)).Inc()
		http.Error(rw, "proxy error: "+proxyErr.Error(), http.StatusBadGateway)
	}

	proxy.ServeHTTP(w, r)
}

func selectBackend(kind RequestKind) *Backend {
	if len(backendList) == 0 {
		return nil
	}

	if *mode == "rr" {
		index := atomic.AddUint64(&rrCounter, 1)
		return &backendList[(index-1)%uint64(len(backendList))]
	}

	now := time.Now()
	snapshots := make(map[string]backendSnapshot, len(backendList))
	var totalWindowAssigned uint64

	for _, backend := range backendList {
		snapshot := snapshotBackend(backendStats[backend.URL], now)
		snapshots[backend.URL] = snapshot
		totalWindowAssigned += snapshot.WindowAssigned
	}

	var best *Backend
	bestScore := math.Inf(1)
	var fallback *Backend
	bestDelta := math.Inf(-1)

	for index := range backendList {
		backend := &backendList[index]
		snapshot := snapshots[backend.URL]

		trafficShare := 0.0
		if totalWindowAssigned > 0 {
			trafficShare = float64(snapshot.WindowAssigned) / float64(totalWindowAssigned)
		}

		eval := evaluateSnapshot(snapshot, kind, trafficShare)
		if eval.Stable && eval.Score < bestScore {
			bestScore = eval.Score
			best = backend
		}

		if eval.Delta > bestDelta {
			bestDelta = eval.Delta
			fallback = backend
		}
	}

	if best != nil {
		return best
	}
	if fallback != nil {
		return fallback
	}

	return &backendList[0]
}

func requestKindFromRequest(r *http.Request) RequestKind {
	raw := strings.TrimSpace(r.URL.Query().Get("kind"))
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("X-Request-Type"))
	}
	return requestKindFromString(raw)
}
