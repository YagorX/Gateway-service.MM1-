package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

var (
	targetURL   = flag.String("url", "http://localhost:8090/work", "gateway URL")
	rps         = flag.Int("rps", 6, "requests per second")
	durationSec = flag.Int("duration", 20, "test duration in seconds")
	concurrency = flag.Int("concurrency", 20, "max concurrent workers")
	outFile     = flag.String("out", "results.csv", "output csv file")
	summaryFile = flag.String("summary", "", "output json summary file (default: derived from csv path)")
	mixSpec     = flag.String("mix", "light=50,medium=30,heavy=20", "weighted request mix")
)

type result struct {
	RequestType     string
	StatusCode      int
	LatencyMs       float64
	SelectedBackend string
}

func main() {
	flag.Parse()

	if *rps <= 0 {
		log.Fatal("rps must be greater than zero")
	}
	if *durationSec <= 0 {
		log.Fatal("duration must be greater than zero")
	}

	requestMix, err := parseRequestMix(*mixSpec)
	if err != nil {
		log.Fatal(err)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	// Размер буфера = rps*duration + запас. Иначе при долгих/нагруженных
	// прогонах горутины блокируются на отправке результата, а основная
	// рутина ждёт wg.Wait() — получается дедлок.
	bufferSize := (*rps)*(*durationSec) + 1024
	if bufferSize < 1024 {
		bufferSize = 1024
	}
	results := make(chan result, bufferSize)
	sem := make(chan struct{}, *concurrency)

	var sent uint64
	var wg sync.WaitGroup

	interval := time.Second / time.Duration(*rps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	stop := time.After(time.Duration(*durationSec) * time.Second)

loop:
	for {
		select {
		case <-stop:
			break loop
		case <-ticker.C:
			sem <- struct{}{}
			wg.Add(1)
			sequence := atomic.AddUint64(&sent, 1)

			go func(sequence uint64) {
				defer func() {
					<-sem
					wg.Done()
				}()

				kind := requestMix.pick(sequence)
				requestURL := withKind(*targetURL, kind)

				req, reqErr := http.NewRequest(http.MethodGet, requestURL, nil)
				if reqErr != nil {
					results <- result{RequestType: kind, StatusCode: 0}
					return
				}
				req.Header.Set("X-Request-Type", kind)

				start := time.Now()
				resp, err := client.Do(req)
				latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
				if err != nil {
					results <- result{RequestType: kind, StatusCode: 0, LatencyMs: latencyMs}
					return
				}

				selectedBackend := resp.Header.Get("X-Selected-Backend")
				_ = resp.Body.Close()
				results <- result{
					RequestType:     kind,
					StatusCode:      resp.StatusCode,
					LatencyMs:       latencyMs,
					SelectedBackend: selectedBackend,
				}
			}(sequence)
		}
	}

	wg.Wait()
	close(results)

	file, err := os.Create(*outFile)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	defer writer.Flush()
	_ = writer.Write([]string{"request_type", "status_code", "latency_ms", "selected_backend"})

	collected := make([]result, 0, 1024)
	for item := range results {
		collected = append(collected, item)
		_ = writer.Write([]string{
			item.RequestType,
			fmt.Sprintf("%d", item.StatusCode),
			fmt.Sprintf("%.3f", item.LatencyMs),
			item.SelectedBackend,
		})
	}

	summaryPath := *summaryFile
	if summaryPath == "" {
		summaryPath = defaultSummaryPath(*outFile)
	}

	summary := buildSummary(
		*targetURL,
		*rps,
		*durationSec,
		atomic.LoadUint64(&sent),
		collected,
		requestMix.toJSON(),
		*outFile,
	)

	if err := writeSummary(summaryPath, summary); err != nil {
		log.Fatal(err)
	}

	fmt.Println("=== Load test completed ===")
	fmt.Printf("Target: %s\n", summary.Target)
	fmt.Printf("Configured RPS: %d\n", summary.ConfiguredRPS)
	fmt.Printf("Duration: %d sec\n", summary.DurationSec)
	fmt.Printf("Attempted requests: %d\n", summary.AttemptedRequests)
	fmt.Printf("Completed requests: %d\n", summary.CompletedRequests)
	fmt.Printf("Successful responses (2xx/3xx): %d\n", summary.SuccessfulResponses)
	fmt.Printf("Client errors (4xx): %d\n", summary.ClientErrors)
	fmt.Printf("Server errors (5xx): %d\n", summary.ServerErrors)
	fmt.Printf("Network errors: %d\n", summary.NetworkErrors)
	fmt.Printf("Average latency: %.2f ms\n", summary.AverageLatencyMs)
	fmt.Printf("P95 latency: %.2f ms\n", summary.P95LatencyMs)
	fmt.Printf("P99 latency: %.2f ms\n", summary.P99LatencyMs)
	fmt.Printf("Achieved RPS: %.2f\n", summary.AchievedRPS)
	fmt.Printf("CSV saved to: %s\n", summary.CSVPath)
	fmt.Printf("Summary saved to: %s\n", summaryPath)
}

func withKind(rawURL, kind string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	query := parsed.Query()
	query.Set("kind", kind)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}
