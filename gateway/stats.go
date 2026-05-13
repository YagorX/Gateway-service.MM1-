package main

import (
	"encoding/json"
	"math"
	"net/http"
	"time"
)

func handleStats(w http.ResponseWriter, r *http.Request) {
	state := buildGatewayState(time.Now())

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}

func buildGatewayState(now time.Time) GatewayState {
	snapshots := make(map[string]backendSnapshot, len(backendList))
	var totalAssigned uint64
	var totalWindowAssigned uint64
	totalByKind := make(map[RequestKind]uint64, len(requestKinds))

	for _, backend := range backendList {
		snapshot := snapshotBackend(backendStats[backend.URL], now)
		snapshots[backend.URL] = snapshot
		totalAssigned += snapshot.AssignedTotal
		totalWindowAssigned += snapshot.WindowAssigned
		for _, kind := range requestKinds {
			totalByKind[kind] += snapshot.TypeSnapshots[kind].AssignedTotal
		}
	}

	requestMix := buildKindMix(totalByKind)
	selectionDistribution := make(map[string]float64, len(backendList))
	states := make([]BackendState, 0, len(backendList))

	for _, backend := range backendList {
		snapshot := snapshots[backend.URL]
		state := buildBackendState(backend, snapshot, totalAssigned, totalWindowAssigned, requestMix)
		updatePrometheusState(state)
		selectionDistribution[backend.Name] = state.SelectionShare
		states = append(states, state)
	}

	return GatewayState{
		Mode:                  *mode,
		WindowSec:             int(estimationWindow / time.Second),
		TotalRequests:         totalAssigned,
		TotalWindowRequests:   totalWindowAssigned,
		RequestMix:            kindMixToJSON(requestMix),
		SelectionDistribution: selectionDistribution,
		Backends:              states,
	}
}

func buildBackendState(
	backend Backend,
	snapshot backendSnapshot,
	totalAssigned uint64,
	totalWindowAssigned uint64,
	requestMix map[RequestKind]float64,
) BackendState {
	selectionShare := 0.0
	if totalAssigned > 0 {
		selectionShare = float64(snapshot.AssignedTotal) / float64(totalAssigned)
	}

	trafficShare := 0.0
	if totalWindowAssigned > 0 {
		trafficShare = float64(snapshot.WindowAssigned) / float64(totalWindowAssigned)
	}

	requestTypes := make(map[string]RequestTypeState, len(requestKinds))
	typeDistribution := make(map[string]float64, len(requestKinds))
	evaluations := make(map[RequestKind]backendEvaluation, len(requestKinds))

	for _, kind := range requestKinds {
		eval := evaluateSnapshot(snapshot, kind, trafficShare)
		typeSnap := snapshot.TypeSnapshots[kind]
		evaluations[kind] = eval

		backendShare := 0.0
		if snapshot.AssignedTotal > 0 {
			backendShare = float64(typeSnap.AssignedTotal) / float64(snapshot.AssignedTotal)
		}
		typeDistribution[string(kind)] = backendShare

		requestTypes[string(kind)] = RequestTypeState{
			AssignedTotal:          typeSnap.AssignedTotal,
			BestCount:              typeSnap.BestChoiceTotal,
			WindowAssigned:         typeSnap.WindowAssigned,
			BackendShare:           backendShare,
			EstimatedLambdaRPS:     eval.LambdaRPS,
			EstimatedKindLambdaRPS: eval.KindLambdaRPS,
			AvgResponseMs:          typeSnap.AvgResponseMs,
			EstimatedMuRPS:         eval.MuRPS,
			EstimatedWSeconds:      cleanMetric(eval.WSeconds),
			EstimatedWqSeconds:     cleanMetric(eval.WqSeconds),
			Score:                  cleanMetric(eval.Score),
			Stable:                 eval.Stable,
			UsingDefaultMu:         eval.UsingDefaultMu,
		}
	}

	overallEval := evaluateOverall(snapshot, trafficShare)
	errorRate := 0.0
	if snapshot.ResponsesTotal > 0 {
		errorRate = float64(snapshot.ErrorsTotal) / float64(snapshot.ResponsesTotal)
	}

	return BackendState{
		Name:                    backend.Name,
		URL:                     backend.URL,
		SelectedCount:           snapshot.AssignedTotal,
		BestCount:               snapshot.BestChoiceTotal,
		SelectionShare:          selectionShare,
		WindowSelectedCount:     snapshot.WindowAssigned,
		TrafficShare:            trafficShare,
		ActiveRequests:          snapshot.ActiveRequests,
		ResponsesTotal:          snapshot.ResponsesTotal,
		ErrorsTotal:             snapshot.ErrorsTotal,
		ErrorRate:               errorRate,
		AvgResponseMs:           snapshot.AvgResponseMs,
		EstimatedLambdaRPS:      overallEval.LambdaRPS,
		EstimatedMuRPS:          overallEval.MuRPS,
		UtilizationRho:          overallEval.Rho,
		ProbabilityIdleP0:       cleanMetric(overallEval.P0),
		EstimatedL:              cleanMetric(overallEval.L),
		EstimatedLq:             cleanMetric(overallEval.Lq),
		EstimatedWSeconds:       cleanMetric(overallEval.WSeconds),
		EstimatedWqSeconds:      cleanMetric(overallEval.WqSeconds),
		StabilityMargin:         overallEval.Delta,
		Stable:                  overallEval.Stable,
		UsingDefaultMu:          overallEval.UsingDefaultMu,
		Score:                   cleanMetric(blendScoreByMix(evaluations, requestMix)),
		SharePenalty:            cleanMetric((*shareAlpha) * trafficShare),
		ActivePenalty:           cleanMetric((*activeBeta) * math.Max(0, float64(snapshot.ActiveRequests))),
		RequestTypeDistribution: typeDistribution,
		RequestTypes:            requestTypes,
	}
}

func evaluateOverall(snapshot backendSnapshot, trafficShare float64) backendEvaluation {
	lambda := float64(snapshot.WindowAssigned) / estimationWindow.Seconds()
	mu := snapshot.MuOverallRPS
	usingDefaultMu := false
	if mu == 0 {
		mu = 1000.0 / defaultServiceMs
		usingDefaultMu = true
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

	score := w
	if *mode == "rr" {
		score = 0
	} else if *mode == "mm1plus" {
		score = w + (*shareAlpha)*trafficShare + (*activeBeta)*math.Max(0, float64(snapshot.ActiveRequests))
	}

	if !stable {
		score = math.Inf(1)
	}

	return backendEvaluation{
		LambdaRPS:      lambda,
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
	}
}

func buildKindMix(counts map[RequestKind]uint64) map[RequestKind]float64 {
	var total uint64
	for _, kind := range requestKinds {
		total += counts[kind]
	}

	if total == 0 {
		mix := make(map[RequestKind]float64, len(defaultRequestMix))
		for kind, weight := range defaultRequestMix {
			mix[kind] = weight
		}
		return mix
	}

	mix := make(map[RequestKind]float64, len(requestKinds))
	for _, kind := range requestKinds {
		mix[kind] = float64(counts[kind]) / float64(total)
	}
	return mix
}

func kindMixToJSON(mix map[RequestKind]float64) map[string]float64 {
	out := make(map[string]float64, len(mix))
	for kind, weight := range mix {
		out[string(kind)] = weight
	}
	return out
}

func recordStart(stats *backendMetrics, kind RequestKind) {
	now := time.Now()

	stats.mu.Lock()
	defer stats.mu.Unlock()

	stats.assignedTotal++
	stats.activeRequests++
	stats.recentAssignments = append(stats.recentAssignments, requestEvent{At: now, Kind: kind})
	stats.recentAssignments = trimRecentAssignments(stats.recentAssignments, now)
	stats.perType[kind].AssignedTotal++
}

func recordBestChoice(stats *backendMetrics, kind RequestKind) {
	stats.mu.Lock()
	defer stats.mu.Unlock()

	stats.bestChoiceTotal++
	stats.perType[kind].BestChoiceTotal++
}

func recordResponse(stats *backendMetrics, kind RequestKind, d time.Duration, isError bool) {
	stats.mu.Lock()
	defer stats.mu.Unlock()

	stats.responsesTotal++
	stats.totalRespNs += uint64(d.Nanoseconds())
	stats.activeRequests--
	stats.perType[kind].ResponsesTotal++
	stats.perType[kind].TotalRespNs += uint64(d.Nanoseconds())

	if isError {
		stats.errorsTotal++
		stats.perType[kind].ErrorsTotal++
	}
}

func updatePrometheusState(state BackendState) {
	gatewayLambdaEstimated.WithLabelValues(*mode, state.Name).Set(state.EstimatedLambdaRPS)
	gatewayMuEstimated.WithLabelValues(*mode, state.Name).Set(state.EstimatedMuRPS)
	gatewayRhoEstimated.WithLabelValues(*mode, state.Name).Set(state.UtilizationRho)
	gatewayDeltaEstimated.WithLabelValues(*mode, state.Name).Set(state.StabilityMargin)
	gatewayStableBackend.WithLabelValues(*mode, state.Name).Set(boolToFloat(state.Stable))
	gatewayWEstimated.WithLabelValues(*mode, state.Name).Set(cleanMetric(state.EstimatedWSeconds))
	gatewayWqEstimated.WithLabelValues(*mode, state.Name).Set(cleanMetric(state.EstimatedWqSeconds))
	gatewayTrafficShareEstimated.WithLabelValues(*mode, state.Name).Set(state.TrafficShare)
	gatewayActivePenaltyEstimated.WithLabelValues(*mode, state.Name).Set(state.ActivePenalty)
	gatewayScoreEstimated.WithLabelValues(*mode, state.Name, "overall").Set(cleanMetric(state.Score))

	for kind, typeState := range state.RequestTypes {
		gatewayScoreEstimated.WithLabelValues(*mode, state.Name, kind).Set(cleanMetric(typeState.Score))
	}
}

func cleanMetric(value float64) float64 {
	if math.IsInf(value, 0) || math.IsNaN(value) {
		return 0
	}
	return value
}

func boolToFloat(value bool) float64 {
	if value {
		return 1
	}
	return 0
}
