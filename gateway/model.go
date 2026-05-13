package main

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

type RequestKind string

const (
	RequestKindLight  RequestKind = "light"
	RequestKindMedium RequestKind = "medium"
	RequestKindHeavy  RequestKind = "heavy"
)

const (
	estimationWindow = 5 * time.Second
	defaultServiceMs = 150.0
)

var (
	requestKinds      = []RequestKind{RequestKindLight, RequestKindMedium, RequestKindHeavy}
	defaultRequestMix = map[RequestKind]float64{
		RequestKindLight:  0.5,
		RequestKindMedium: 0.3,
		RequestKindHeavy:  0.2,
	}
)

type Backend struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type RequestTypeState struct {
	AssignedTotal          uint64  `json:"assigned_total"`
	BestCount              uint64  `json:"best_count"`
	WindowAssigned         uint64  `json:"window_assigned"`
	BackendShare           float64 `json:"backend_share"`
	EstimatedLambdaRPS     float64 `json:"estimated_lambda_rps"`
	EstimatedKindLambdaRPS float64 `json:"estimated_kind_lambda_rps"`
	AvgResponseMs          float64 `json:"avg_response_ms"`
	EstimatedMuRPS         float64 `json:"estimated_mu_rps"`
	EstimatedWSeconds      float64 `json:"estimated_w_seconds"`
	EstimatedWqSeconds     float64 `json:"estimated_wq_seconds"`
	Score                  float64 `json:"score"`
	Stable                 bool    `json:"stable"`
	UsingDefaultMu         bool    `json:"using_default_mu"`
}

type BackendState struct {
	Name                    string                      `json:"name"`
	URL                     string                      `json:"url"`
	SelectedCount           uint64                      `json:"selected_count"`
	BestCount               uint64                      `json:"best_count"`
	SelectionShare          float64                     `json:"selection_share"`
	WindowSelectedCount     uint64                      `json:"window_selected_count"`
	TrafficShare            float64                     `json:"traffic_share"`
	ActiveRequests          int64                       `json:"active_requests"`
	ResponsesTotal          uint64                      `json:"responses_total"`
	ErrorsTotal             uint64                      `json:"errors_total"`
	ErrorRate               float64                     `json:"error_rate"`
	AvgResponseMs           float64                     `json:"avg_response_ms"`
	EstimatedLambdaRPS      float64                     `json:"estimated_lambda_rps"`
	EstimatedMuRPS          float64                     `json:"estimated_mu_rps"`
	UtilizationRho          float64                     `json:"utilization_rho"`
	ProbabilityIdleP0       float64                     `json:"probability_idle_p0"`
	EstimatedL              float64                     `json:"estimated_l"`
	EstimatedLq             float64                     `json:"estimated_lq"`
	EstimatedWSeconds       float64                     `json:"estimated_w_seconds"`
	EstimatedWqSeconds      float64                     `json:"estimated_wq_seconds"`
	StabilityMargin         float64                     `json:"stability_margin"`
	Stable                  bool                        `json:"stable"`
	UsingDefaultMu          bool                        `json:"using_default_mu"`
	Score                   float64                     `json:"score"`
	SharePenalty            float64                     `json:"share_penalty"`
	ActivePenalty           float64                     `json:"active_penalty"`
	RequestTypeDistribution map[string]float64          `json:"request_type_distribution"`
	RequestTypes            map[string]RequestTypeState `json:"request_types"`
}

type GatewayState struct {
	Mode                  string             `json:"mode"`
	WindowSec             int                `json:"window_sec"`
	TotalRequests         uint64             `json:"total_requests"`
	TotalWindowRequests   uint64             `json:"total_window_requests"`
	RequestMix            map[string]float64 `json:"request_mix"`
	SelectionDistribution map[string]float64 `json:"selection_distribution"`
	Backends              []BackendState     `json:"backends"`
}

type requestEvent struct {
	At   time.Time
	Kind RequestKind
}

type typeMetrics struct {
	AssignedTotal   uint64
	BestChoiceTotal uint64
	ResponsesTotal  uint64
	ErrorsTotal     uint64
	TotalRespNs     uint64
}

type backendMetrics struct {
	mu                sync.Mutex
	recentAssignments []requestEvent
	assignedTotal     uint64
	bestChoiceTotal   uint64
	responsesTotal    uint64
	errorsTotal       uint64
	totalRespNs       uint64
	activeRequests    int64
	perType           map[RequestKind]*typeMetrics
}

type typeSnapshot struct {
	AssignedTotal   uint64
	BestChoiceTotal uint64
	WindowAssigned  uint64
	ResponsesTotal  uint64
	ErrorsTotal     uint64
	AvgResponseMs   float64
	MuRPS           float64
}

type backendSnapshot struct {
	AssignedTotal   uint64
	BestChoiceTotal uint64
	WindowAssigned  uint64
	ResponsesTotal  uint64
	ErrorsTotal     uint64
	ActiveRequests  int64
	AvgResponseMs   float64
	MuOverallRPS    float64
	TypeSnapshots   map[RequestKind]typeSnapshot
}

type backendEvaluation struct {
	LambdaRPS      float64
	KindLambdaRPS  float64
	MuRPS          float64
	Rho            float64
	P0             float64
	L              float64
	Lq             float64
	WSeconds       float64
	WqSeconds      float64
	Delta          float64
	Stable         bool
	UsingDefaultMu bool
	Score          float64
	SharePenalty   float64
	ActivePenalty  float64
}

func newBackendMetrics() *backendMetrics {
	metrics := &backendMetrics{
		perType: make(map[RequestKind]*typeMetrics, len(requestKinds)),
	}
	for _, kind := range requestKinds {
		metrics.perType[kind] = &typeMetrics{}
	}
	return metrics
}

func parseBackends(csv string) []Backend {
	parts := strings.Split(csv, ",")
	backends := make([]Backend, 0, len(parts))

	for index, part := range parts {
		url := strings.TrimSpace(part)
		if url == "" {
			continue
		}

		backends = append(backends, Backend{
			Name: "backend-" + strconv.Itoa(index+1),
			URL:  url,
		})
	}

	return backends
}

func requestKindFromString(raw string) RequestKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(RequestKindLight):
		return RequestKindLight
	case string(RequestKindHeavy):
		return RequestKindHeavy
	default:
		return RequestKindMedium
	}
}

func trimRecentAssignments(events []requestEvent, now time.Time) []requestEvent {
	if len(events) == 0 {
		return events
	}

	cutoff := now.Add(-estimationWindow)
	filtered := events[:0]
	for _, event := range events {
		if event.At.After(cutoff) {
			filtered = append(filtered, event)
		}
	}
	return filtered
}

func snapshotBackend(stats *backendMetrics, now time.Time) backendSnapshot {
	stats.mu.Lock()
	defer stats.mu.Unlock()

	stats.recentAssignments = trimRecentAssignments(stats.recentAssignments, now)

	snapshot := backendSnapshot{
		AssignedTotal:   stats.assignedTotal,
		BestChoiceTotal: stats.bestChoiceTotal,
		ResponsesTotal:  stats.responsesTotal,
		ErrorsTotal:     stats.errorsTotal,
		ActiveRequests:  stats.activeRequests,
		TypeSnapshots:   make(map[RequestKind]typeSnapshot, len(requestKinds)),
	}

	windowByKind := make(map[RequestKind]uint64, len(requestKinds))
	for _, event := range stats.recentAssignments {
		snapshot.WindowAssigned++
		windowByKind[event.Kind]++
	}

	if stats.responsesTotal > 0 {
		snapshot.AvgResponseMs = float64(stats.totalRespNs) / float64(stats.responsesTotal) / 1e6
		if snapshot.AvgResponseMs > 0 {
			snapshot.MuOverallRPS = 1000.0 / snapshot.AvgResponseMs
		}
	}

	for _, kind := range requestKinds {
		metrics := stats.perType[kind]
		typeSnap := typeSnapshot{
			AssignedTotal:   metrics.AssignedTotal,
			BestChoiceTotal: metrics.BestChoiceTotal,
			WindowAssigned:  windowByKind[kind],
			ResponsesTotal:  metrics.ResponsesTotal,
			ErrorsTotal:     metrics.ErrorsTotal,
		}

		if metrics.ResponsesTotal > 0 {
			typeSnap.AvgResponseMs = float64(metrics.TotalRespNs) / float64(metrics.ResponsesTotal) / 1e6
			if typeSnap.AvgResponseMs > 0 {
				typeSnap.MuRPS = 1000.0 / typeSnap.AvgResponseMs
			}
		}

		snapshot.TypeSnapshots[kind] = typeSnap
	}

	return snapshot
}

func evaluateSnapshot(snapshot backendSnapshot, kind RequestKind, trafficShare float64) backendEvaluation {
	lambda := float64(snapshot.WindowAssigned) / estimationWindow.Seconds()
	kindLambda := float64(snapshot.TypeSnapshots[kind].WindowAssigned) / estimationWindow.Seconds()

	mu := snapshot.TypeSnapshots[kind].MuRPS
	usingDefaultMu := false
	if mu == 0 {
		if snapshot.MuOverallRPS > 0 {
			mu = snapshot.MuOverallRPS
		} else {
			mu = 1000.0 / defaultServiceMs
			usingDefaultMu = true
		}
	}

	rho := 0.0
	if mu > 0 {
		rho = lambda / mu
	}

	delta := mu - lambda
	stable := delta > 0
	p0 := 0.0
	l := math.Inf(1)
	lq := math.Inf(1)
	w := math.Inf(1)
	wq := math.Inf(1)

	if stable {
		p0 = math.Max(0, 1-rho)
		if denominator := 1 - rho; denominator > 0 {
			l = rho / denominator
			lq = (rho * rho) / denominator
		}
		w = 1.0 / delta
		wq = rho / delta
	}

	sharePenalty := 0.0
	activePenalty := 0.0
	score := w

	if *mode == "rr" {
		score = 0
	} else if *mode == "mm1plus" {
		sharePenalty = (*shareAlpha) * trafficShare
		activePenalty = (*activeBeta) * math.Max(0, float64(snapshot.ActiveRequests))
		score = w + sharePenalty + activePenalty
	}

	if !stable {
		score = math.Inf(1)
	}

	return backendEvaluation{
		LambdaRPS:      lambda,
		KindLambdaRPS:  kindLambda,
		MuRPS:          mu,
		Rho:            rho,
		P0:             p0,
		L:              l,
		Lq:             lq,
		WSeconds:       w,
		WqSeconds:      wq,
		Delta:          delta,
		Stable:         stable,
		UsingDefaultMu: usingDefaultMu,
		Score:          score,
		SharePenalty:   sharePenalty,
		ActivePenalty:  activePenalty,
	}
}

func blendScoreByMix(scores map[RequestKind]backendEvaluation, mix map[RequestKind]float64) float64 {
	totalWeight := 0.0
	total := 0.0

	for _, kind := range requestKinds {
		weight := mix[kind]
		if weight <= 0 {
			continue
		}

		score := scores[kind].Score
		if math.IsInf(score, 0) || math.IsNaN(score) {
			score = 9999
		}

		total += score * weight
		totalWeight += weight
	}

	if totalWeight == 0 {
		return 0
	}

	return total / totalWeight
}
