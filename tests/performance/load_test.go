package performance

// The load gate is intentionally external and opt-in. It can target one
// packaged Nimbus instance or a comma-separated set of load-balanced replicas
// without introducing benchmark-only code into the server binary.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderLoadAndReadinessRecovery(t *testing.T) {
	endpoints := loadEndpoints()
	if len(endpoints) == 0 {
		t.Skip("set NIMBUS_LOAD_ENDPOINTS (or NIMBUS_LOAD_ENDPOINT) to run the external load gate")
	}
	requests := envInt("NIMBUS_LOAD_REQUESTS", 2000)
	concurrency := envInt("NIMBUS_LOAD_CONCURRENCY", 32)
	maxP95 := time.Duration(envInt("NIMBUS_LOAD_MAX_P95_MS", 750)) * time.Millisecond
	token := strings.TrimSpace(os.Getenv("NIMBUS_LOAD_TOKEN"))
	workspace := strings.TrimSpace(os.Getenv("NIMBUS_LOAD_WORKSPACE"))
	if requests < 1 || concurrency < 1 || concurrency > 512 {
		t.Fatal("requests must be positive and concurrency must be between 1 and 512")
	}

	transport := &http.Transport{
		MaxIdleConns: concurrency * len(endpoints), MaxIdleConnsPerHost: concurrency,
		IdleConnTimeout: 30 * time.Second,
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)
	for _, endpoint := range endpoints {
		requireReady(t, client, endpoint, 2*time.Second)
	}

	jobs := make(chan int)
	latencies := make([]time.Duration, requests)
	var failures atomic.Int64
	var workers sync.WaitGroup
	started := time.Now()
	for worker := 0; worker < concurrency; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				endpoint := endpoints[index%len(endpoints)]
				region := []string{"us-east-1", "eu-west-1", "us-gov-west-1"}[index%3]
				request, err := http.NewRequest(http.MethodPost, endpoint+"/aws/", bytes.NewBufferString(`{}`))
				if err != nil {
					failures.Add(1)
					continue
				}
				request.Header.Set("Content-Type", "application/x-amz-json-1.0")
				request.Header.Set("X-Amz-Target", "DynamoDB_20120810.ListTables")
				request.Header.Set("X-Nimbus-Region", region)
				request.Header.Set("X-Nimbus-Partition", partitionFor(region))
				if token != "" {
					request.Header.Set("X-Nimbus-Token", token)
				}
				if workspace != "" {
					request.Header.Set("X-Nimbus-Workspace", workspace)
				}
				begin := time.Now()
				response, err := client.Do(request)
				latencies[index] = time.Since(begin)
				if err != nil {
					failures.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, response.Body)
				response.Body.Close()
				if response.StatusCode != http.StatusOK {
					failures.Add(1)
				}
			}
		}()
	}
	for index := 0; index < requests; index++ {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	elapsed := time.Since(started)

	if count := failures.Load(); count != 0 {
		t.Fatalf("%d/%d provider requests failed", count, requests)
	}
	sorted := append([]time.Duration(nil), latencies...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	p50, p95, p99 := percentile(sorted, 50), percentile(sorted, 95), percentile(sorted, 99)
	t.Logf("requests=%d concurrency=%d replicas=%d elapsed=%s throughput=%.1f req/s p50=%s p95=%s p99=%s",
		requests, concurrency, len(endpoints), elapsed.Round(time.Millisecond), float64(requests)/elapsed.Seconds(), p50, p95, p99)
	if p95 > maxP95 {
		t.Fatalf("p95 %s exceeds NIMBUS_LOAD_MAX_P95_MS threshold %s", p95, maxP95)
	}

	// A successful request burst is not enough: every advertised replica must
	// return to dependency-ready state promptly after its queues drain.
	for _, endpoint := range endpoints {
		requireReady(t, client, endpoint, 5*time.Second)
	}
}

func loadEndpoints() []string {
	raw := strings.TrimSpace(os.Getenv("NIMBUS_LOAD_ENDPOINTS"))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("NIMBUS_LOAD_ENDPOINT"))
	}
	if raw == "" {
		return nil
	}
	result := []string{}
	for _, endpoint := range strings.Split(raw, ",") {
		endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
		if endpoint != "" {
			result = append(result, endpoint)
		}
	}
	return result
}

func requireReady(t *testing.T, client *http.Client, endpoint string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/v1/ready", nil)
		response, err := client.Do(request)
		cancel()
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
			last = fmt.Sprintf("HTTP %d: %s", response.StatusCode, body)
		} else {
			last = err.Error()
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not become ready within %s: %s", endpoint, timeout, last)
}

func percentile(sorted []time.Duration, percent int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	index := (len(sorted)*percent + 99) / 100
	if index < 1 {
		index = 1
	}
	return sorted[index-1]
}

func envInt(name string, fallback int) int {
	if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && value > 0 {
		return value
	}
	return fallback
}

func partitionFor(region string) string {
	switch {
	case strings.HasPrefix(region, "us-gov-"):
		return "aws-us-gov"
	case strings.HasPrefix(region, "cn-"):
		return "aws-cn"
	default:
		return "aws"
	}
}
