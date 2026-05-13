package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type perTypeSummary struct {
	CompletedRequests   uint64  `json:"completed_requests"`
	SuccessfulResponses uint64  `json:"successful_responses"`
	ClientErrors        uint64  `json:"client_errors"`
	ServerErrors        uint64  `json:"server_errors"`
	NetworkErrors       uint64  `json:"network_errors"`
	AverageLatencyMs    float64 `json:"average_latency_ms"`
	P95LatencyMs        float64 `json:"p95_latency_ms"`
	P99LatencyMs        float64 `json:"p99_latency_ms"`
}

type loadSummary struct {
	Target                string                    `json:"target"`
	ConfiguredRPS         int                       `json:"configured_rps"`
	DurationSec           int                       `json:"duration_sec"`
	AttemptedRequests     uint64                    `json:"attempted_requests"`
	CompletedRequests     uint64                    `json:"completed_requests"`
	SuccessfulResponses   uint64                    `json:"successful_responses"`
	ClientErrors          uint64                    `json:"client_errors"`
	ServerErrors          uint64                    `json:"server_errors"`
	NetworkErrors         uint64                    `json:"network_errors"`
	AverageLatencyMs      float64                   `json:"average_latency_ms"`
	P95LatencyMs          float64                   `json:"p95_latency_ms"`
	P99LatencyMs          float64                   `json:"p99_latency_ms"`
	MinLatencyMs          float64                   `json:"min_latency_ms"`
	MaxLatencyMs          float64                   `json:"max_latency_ms"`
	AchievedRPS           float64                   `json:"achieved_rps"`
	ErrorRate             float64                   `json:"error_rate"`
	RequestMix            map[string]float64        `json:"request_mix"`
	ByType                map[string]perTypeSummary `json:"by_type"`
	SelectedBackendCounts map[string]uint64         `json:"selected_backend_counts"`
	CSVPath               string                    `json:"csv_path"`
}

func buildSummary(
	target string,
	configuredRPS int,
	durationSec int,
	attempted uint64,
	results []result,
	requestMix map[string]float64,
	csvPath string,
) loadSummary {
	latencies := make([]float64, 0, len(results))
	selectedBackendCounts := map[string]uint64{}
	byTypeResults := map[string][]result{}

	var completed uint64
	var successful uint64
	var clientErrors uint64
	var serverErrors uint64
	var networkErrors uint64

	for _, item := range results {
		completed++
		latencies = append(latencies, item.LatencyMs)
		byTypeResults[item.RequestType] = append(byTypeResults[item.RequestType], item)
		if item.SelectedBackend != "" {
			selectedBackendCounts[item.SelectedBackend]++
		}

		switch {
		case item.StatusCode == 0:
			networkErrors++
		case item.StatusCode >= 200 && item.StatusCode < 400:
			successful++
		case item.StatusCode >= 400 && item.StatusCode < 500:
			clientErrors++
		default:
			serverErrors++
		}
	}

	byType := make(map[string]perTypeSummary, len(byTypeResults))
	for kind, items := range byTypeResults {
		byType[kind] = buildPerTypeSummary(items)
	}

	achievedRPS := 0.0
	if durationSec > 0 {
		achievedRPS = float64(completed) / float64(durationSec)
	}

	errorRate := 0.0
	if completed > 0 {
		errorRate = float64(clientErrors+serverErrors+networkErrors) / float64(completed)
	}

	minLatency, maxLatency := minMax(latencies)

	return loadSummary{
		Target:                target,
		ConfiguredRPS:         configuredRPS,
		DurationSec:           durationSec,
		AttemptedRequests:     attempted,
		CompletedRequests:     completed,
		SuccessfulResponses:   successful,
		ClientErrors:          clientErrors,
		ServerErrors:          serverErrors,
		NetworkErrors:         networkErrors,
		AverageLatencyMs:      mean(latencies),
		P95LatencyMs:          percentile(latencies, 95),
		P99LatencyMs:          percentile(latencies, 99),
		MinLatencyMs:          minLatency,
		MaxLatencyMs:          maxLatency,
		AchievedRPS:           achievedRPS,
		ErrorRate:             errorRate,
		RequestMix:            requestMix,
		ByType:                byType,
		SelectedBackendCounts: selectedBackendCounts,
		CSVPath:               csvPath,
	}
}

func buildPerTypeSummary(results []result) perTypeSummary {
	latencies := make([]float64, 0, len(results))

	var completed uint64
	var successful uint64
	var clientErrors uint64
	var serverErrors uint64
	var networkErrors uint64

	for _, item := range results {
		completed++
		latencies = append(latencies, item.LatencyMs)

		switch {
		case item.StatusCode == 0:
			networkErrors++
		case item.StatusCode >= 200 && item.StatusCode < 400:
			successful++
		case item.StatusCode >= 400 && item.StatusCode < 500:
			clientErrors++
		default:
			serverErrors++
		}
	}

	return perTypeSummary{
		CompletedRequests:   completed,
		SuccessfulResponses: successful,
		ClientErrors:        clientErrors,
		ServerErrors:        serverErrors,
		NetworkErrors:       networkErrors,
		AverageLatencyMs:    mean(latencies),
		P95LatencyMs:        percentile(latencies, 95),
		P99LatencyMs:        percentile(latencies, 99),
	}
}

func writeSummary(path string, summary loadSummary) error {
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

func defaultSummaryPath(csvPath string) string {
	ext := filepath.Ext(csvPath)
	base := strings.TrimSuffix(csvPath, ext)
	if base == "" {
		return "summary.json"
	}
	return base + "_summary.json"
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}

	total := 0.0
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}

func minMax(values []float64) (float64, float64) {
	if len(values) == 0 {
		return 0, 0
	}

	minValue := math.Inf(1)
	maxValue := math.Inf(-1)
	for _, value := range values {
		if value < minValue {
			minValue = value
		}
		if value > maxValue {
			maxValue = value
		}
	}

	return minValue, maxValue
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}

	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)

	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}

	position := (p / 100) * float64(len(sorted)-1)
	lower := int(math.Floor(position))
	upper := int(math.Ceil(position))
	if lower == upper {
		return sorted[lower]
	}

	weight := position - float64(lower)
	return sorted[lower] + (sorted[upper]-sorted[lower])*weight
}
