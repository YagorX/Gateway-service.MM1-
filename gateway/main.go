package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	port        = flag.Int("port", 8090, "gateway listen port")
	mode        = flag.String("mode", "rr", "routing mode: rr, mm1 or mm1plus")
	backendsCSV = flag.String("backends", "http://localhost:8081,http://localhost:8082,http://localhost:8083", "comma-separated backend URLs")
	shareAlpha  = flag.Float64("share-alpha", 0.12, "traffic share penalty coefficient for mm1plus")
	activeBeta  = flag.Float64("active-beta", 0.03, "active request penalty coefficient for mm1plus")
)

var (
	backendList  []Backend
	backendStats map[string]*backendMetrics
	rrCounter    uint64
)

var (
	gatewayRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "gateway_requests_total",
			Help: "Total number of requests handled by gateway",
		},
		[]string{"algorithm", "backend", "request_type"},
	)

	gatewayErrorsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "gateway_errors_total",
			Help: "Total number of gateway/backend errors",
		},
		[]string{"algorithm", "backend", "request_type"},
	)

	gatewayRequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "gateway_request_duration_seconds",
			Help:    "Gateway request duration in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"algorithm", "backend", "request_type"},
	)

	gatewayLambdaEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_lambda_estimated",
			Help: "Estimated lambda for backend in requests per second",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayMuEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_mu_estimated",
			Help: "Estimated mu for backend in requests per second",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayRhoEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_rho_estimated",
			Help: "Estimated utilization rho for backend",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayDeltaEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_delta_estimated",
			Help: "Estimated stability margin mu-lambda for backend",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayWEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_w_estimated",
			Help: "Estimated W for backend in seconds",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayWqEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_wq_estimated",
			Help: "Estimated Wq for backend in seconds",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayStableBackend = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_stable",
			Help: "Whether backend is currently stable according to lambda < mu",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayScoreEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_score_estimated",
			Help: "Estimated backend score used by gateway routing",
		},
		[]string{"algorithm", "backend", "request_type"},
	)

	gatewayTrafficShareEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_traffic_share_estimated",
			Help: "Estimated traffic share for backend over the recent window",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayActivePenaltyEstimated = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_backend_active_penalty_estimated",
			Help: "Estimated active-request penalty term for backend",
		},
		[]string{"algorithm", "backend"},
	)

	gatewayActiveRequests = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "gateway_active_requests",
			Help: "Current number of in-flight requests handled by gateway",
		},
		[]string{"algorithm"},
	)
)

func main() {
	flag.Parse()

	backendList = parseBackends(*backendsCSV)
	backendStats = make(map[string]*backendMetrics, len(backendList))
	for _, backend := range backendList {
		backendStats[backend.URL] = newBackendMetrics()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/work", handleWork)
	mux.HandleFunc("/stats", handleStats)
	mux.Handle("/metrics", promhttp.Handler())

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("gateway listening on %s mode=%s backends=%d shareAlpha=%.3f activeBeta=%.3f",
		addr, *mode, len(backendList), *shareAlpha, *activeBeta)

	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Fatal(server.ListenAndServe())
}
