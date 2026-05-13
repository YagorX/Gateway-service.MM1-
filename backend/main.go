package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type RequestKind string

const (
	RequestKindLight  RequestKind = "light"
	RequestKindMedium RequestKind = "medium"
	RequestKindHeavy  RequestKind = "heavy"
)

var requestKinds = []RequestKind{RequestKindLight, RequestKindMedium, RequestKindHeavy}

type profileConfig struct {
	Name         string
	BaseDelayMs  int
	DegradationK float64
	TypeWeights  map[RequestKind]float64
}

type perKindStats struct {
	RequestsTotal  uint64
	ErrorsTotal    uint64
	TotalServiceNs uint64
}

type Stats struct {
	Name                 string             `json:"name"`
	Profile              string             `json:"profile"`
	Port                 int                `json:"port"`
	BaseDelayMs          int                `json:"base_delay_ms"`
	JitterMs             int                `json:"jitter_ms"`
	ErrorRate            float64            `json:"error_rate"`
	DegradationK         float64            `json:"degradation_k"`
	DegradationFactor    float64            `json:"degradation_factor"`
	ActiveRequests       int64              `json:"active_requests"`
	RequestsTotal        uint64             `json:"requests_total"`
	ErrorsTotal          uint64             `json:"errors_total"`
	AvgServiceMs         float64            `json:"avg_service_ms"`
	EstimatedMuRPS       float64            `json:"estimated_mu_rps"`
	RequestTypeCounts    map[string]uint64  `json:"request_type_counts"`
	AvgServiceMsByType   map[string]float64 `json:"avg_service_ms_by_type"`
	EstimatedMuRPSByType map[string]float64 `json:"estimated_mu_rps_by_type"`
	RequestTypeWeights   map[string]float64 `json:"request_type_weights"`
}

var (
	name         = flag.String("name", "backend", "backend name")
	profile      = flag.String("profile", "", "backend profile: fast-sensitive, balanced, stable")
	port         = flag.Int("port", 8081, "listen port")
	delayMs      = flag.Int("delay", 100, "base delay in ms")
	jitterMs     = flag.Int("jitter", 15, "random jitter in ms")
	errorRate    = flag.Float64("error-rate", 0.0, "probability of 500 error, from 0 to 1")
	degradationK = flag.Float64("degradation", -1, "load degradation coefficient; negative means derive from profile")
)

var (
	activeRequests int64
	requestsTotal  uint64
	errorsTotal    uint64
	totalServiceNs uint64
)

var (
	backendRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "backend_requests_total",
			Help: "Total number of requests received by backend",
		},
		[]string{"backend", "request_type"},
	)

	backendErrorsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "backend_errors_total",
			Help: "Total number of backend errors",
		},
		[]string{"backend", "request_type"},
	)

	backendRequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "backend_request_duration_seconds",
			Help:    "Backend request duration in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"backend", "request_type"},
	)

	backendActiveRequests = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "backend_active_requests",
			Help: "Current number of in-flight backend requests",
		},
		[]string{"backend"},
	)

	backendMuEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "backend_mu_estimated",
			Help: "Estimated backend service rate mu in requests per second",
		},
		[]string{"backend", "request_type"},
	)

	backendDegradationFactor = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "backend_degradation_factor",
			Help: "Current multiplicative degradation factor for backend latency",
		},
		[]string{"backend"},
	)
)

func main() {
	flag.Parse()

	cfg := resolveProfile(*name, *profile, *delayMs, *degradationK)
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	var rngMu sync.Mutex

	typeStats := make(map[RequestKind]*perKindStats, len(requestKinds))
	for _, kind := range requestKinds {
		typeStats[kind] = &perKindStats{}
	}
	var typeStatsMu sync.Mutex

	mux := http.NewServeMux()

	mux.HandleFunc("/work", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		kind := requestKindFromRequest(r)
		weight := cfg.TypeWeights[kind]
		if weight == 0 {
			weight = 1
		}

		currentActive := atomic.AddInt64(&activeRequests, 1)
		atomic.AddUint64(&requestsTotal, 1)
		backendRequestsTotal.WithLabelValues(*name, string(kind)).Inc()
		backendActiveRequests.WithLabelValues(*name).Set(float64(currentActive))

		defer func() {
			remaining := atomic.AddInt64(&activeRequests, -1)
			backendActiveRequests.WithLabelValues(*name).Set(float64(remaining))
		}()

		concurrentLoad := math.Max(0, float64(currentActive-1))
		degradationFactor := 1 + cfg.DegradationK*concurrentLoad
		jitter := 0
		if *jitterMs > 0 {
			rngMu.Lock()
			jitter = rng.Intn(*jitterMs + 1)
			rngMu.Unlock()
		}

		delay := float64(cfg.BaseDelayMs) * weight * degradationFactor
		delay += float64(jitter)
		if delay < 0 {
			delay = 0
		}

		backendDegradationFactor.WithLabelValues(*name).Set(degradationFactor)
		time.Sleep(time.Duration(delay) * time.Millisecond)

		duration := time.Since(start)
		atomic.AddUint64(&totalServiceNs, uint64(duration.Nanoseconds()))
		backendRequestDuration.WithLabelValues(*name, string(kind)).Observe(duration.Seconds())

		if duration.Seconds() > 0 {
			backendMuEstimated.WithLabelValues(*name, string(kind)).Set(1.0 / duration.Seconds())
			backendMuEstimated.WithLabelValues(*name, "overall").Set(1.0 / duration.Seconds())
		}

		typeStatsMu.Lock()
		stats := typeStats[kind]
		stats.RequestsTotal++
		stats.TotalServiceNs += uint64(duration.Nanoseconds())
		typeStatsMu.Unlock()

		shouldFail := false
		if *errorRate > 0 {
			rngMu.Lock()
			shouldFail = rng.Float64() < *errorRate
			rngMu.Unlock()
		}

		if shouldFail {
			atomic.AddUint64(&errorsTotal, 1)
			backendErrorsTotal.WithLabelValues(*name, string(kind)).Inc()
			typeStatsMu.Lock()
			typeStats[kind].ErrorsTotal++
			typeStatsMu.Unlock()
			http.Error(w, "backend error", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Backend-Name", *name)
		w.Header().Set("X-Request-Type", string(kind))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"backend":           *name,
			"profile":           cfg.Name,
			"requestType":       kind,
			"delayMs":           math.Round(delay*100) / 100,
			"weight":            weight,
			"degradationFactor": degradationFactor,
			"activeRequests":    currentActive,
			"ok":                true,
		})
	})

	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		reqs := atomic.LoadUint64(&requestsTotal)
		errs := atomic.LoadUint64(&errorsTotal)
		totalNs := atomic.LoadUint64(&totalServiceNs)
		active := atomic.LoadInt64(&activeRequests)

		avgMs := 0.0
		mu := 0.0
		if reqs > 0 {
			avgMs = float64(totalNs) / float64(reqs) / 1e6
			if avgMs > 0 {
				mu = 1000.0 / avgMs
			}
		}

		requestTypeCounts := make(map[string]uint64, len(requestKinds))
		avgServiceMsByType := make(map[string]float64, len(requestKinds))
		estimatedMuByType := make(map[string]float64, len(requestKinds))

		typeStatsMu.Lock()
		for _, kind := range requestKinds {
			stats := typeStats[kind]
			requestTypeCounts[string(kind)] = stats.RequestsTotal

			if stats.RequestsTotal > 0 {
				avgByType := float64(stats.TotalServiceNs) / float64(stats.RequestsTotal) / 1e6
				avgServiceMsByType[string(kind)] = avgByType
				if avgByType > 0 {
					estimatedMuByType[string(kind)] = 1000.0 / avgByType
				}
			} else {
				avgServiceMsByType[string(kind)] = 0
				estimatedMuByType[string(kind)] = 0
			}
		}
		typeStatsMu.Unlock()

		weights := make(map[string]float64, len(requestKinds))
		for _, kind := range requestKinds {
			weights[string(kind)] = cfg.TypeWeights[kind]
		}

		resp := Stats{
			Name:                 *name,
			Profile:              cfg.Name,
			Port:                 *port,
			BaseDelayMs:          cfg.BaseDelayMs,
			JitterMs:             *jitterMs,
			ErrorRate:            *errorRate,
			DegradationK:         cfg.DegradationK,
			DegradationFactor:    1 + cfg.DegradationK*math.Max(0, float64(active)),
			ActiveRequests:       active,
			RequestsTotal:        reqs,
			ErrorsTotal:          errs,
			AvgServiceMs:         avgMs,
			EstimatedMuRPS:       mu,
			RequestTypeCounts:    requestTypeCounts,
			AvgServiceMsByType:   avgServiceMsByType,
			EstimatedMuRPSByType: estimatedMuByType,
			RequestTypeWeights:   weights,
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	mux.Handle("/metrics", promhttp.Handler())

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("[%s] listening on %s profile=%s baseDelay=%dms degradation=%.3f jitter=%dms errorRate=%.2f",
		*name, addr, cfg.Name, cfg.BaseDelayMs, cfg.DegradationK, *jitterMs, *errorRate)

	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Fatal(server.ListenAndServe())
}

func requestKindFromRequest(r *http.Request) RequestKind {
	raw := strings.TrimSpace(r.URL.Query().Get("kind"))
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("X-Request-Type"))
	}

	switch strings.ToLower(raw) {
	case string(RequestKindLight):
		return RequestKindLight
	case string(RequestKindHeavy):
		return RequestKindHeavy
	default:
		return RequestKindMedium
	}
}

func resolveProfile(name, explicitProfile string, delay int, degradation float64) profileConfig {
	profileName := explicitProfile
	if profileName == "" {
		profileName = inferProfileFromName(name)
	}

	cfg := defaultProfile(profileName)

	if delay != 100 {
		cfg.BaseDelayMs = delay
	}
	if degradation >= 0 {
		cfg.DegradationK = degradation
	}

	return cfg
}

func inferProfileFromName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "1"):
		return "fast-sensitive"
	case strings.Contains(lower, "3"):
		return "stable"
	default:
		return "balanced"
	}
}

func defaultProfile(name string) profileConfig {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "fast-sensitive":
		return profileConfig{
			Name:         "fast-sensitive",
			BaseDelayMs:  45,
			DegradationK: 0.28,
			TypeWeights: map[RequestKind]float64{
				RequestKindLight:  1.0,
				RequestKindMedium: 1.5,
				RequestKindHeavy:  2.5,
			},
		}
	case "stable":
		return profileConfig{
			Name:         "stable",
			BaseDelayMs:  115,
			DegradationK: 0.05,
			TypeWeights: map[RequestKind]float64{
				RequestKindLight:  1.5,
				RequestKindMedium: 1.7,
				RequestKindHeavy:  1.9,
			},
		}
	default:
		return profileConfig{
			Name:         "balanced",
			BaseDelayMs:  80,
			DegradationK: 0.12,
			TypeWeights: map[RequestKind]float64{
				RequestKindLight:  1.2,
				RequestKindMedium: 1.3,
				RequestKindHeavy:  1.8,
			},
		}
	}
}
