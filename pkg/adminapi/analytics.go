package adminapi

import (
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const maxAnalyticsRows = 100001

type requestAnalyticsSample struct {
	at                time.Time
	provider, service string
	status            int
	latency           int64
}

type requestAnalyticsTotals struct {
	Requests     int     `json:"requests"`
	Errors       int     `json:"errors"`
	ErrorRate    float64 `json:"error_rate"`
	AverageMs    float64 `json:"average_latency_ms"`
	P95Ms        int64   `json:"p95_latency_ms"`
	MaxMs        int64   `json:"max_latency_ms"`
	ActiveSeries int     `json:"active_services,omitempty"`
}

type requestAnalyticsPoint struct {
	Bucket    string  `json:"bucket"`
	Requests  int     `json:"requests"`
	Errors    int     `json:"errors"`
	AverageMs float64 `json:"average_latency_ms"`
}

type requestServiceAnalytics struct {
	Provider  string  `json:"provider"`
	Service   string  `json:"service"`
	Requests  int     `json:"requests"`
	Errors    int     `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
	AverageMs float64 `json:"average_latency_ms"`
	P95Ms     int64   `json:"p95_latency_ms"`
	MaxMs     int64   `json:"max_latency_ms"`
	latencies []int64
	totalMs   int64
}

// handleRequestAnalytics serves a bounded, workspace-local aggregation over
// the durable request inspector. It intentionally aggregates in Go: timestamp
// bucketing SQL differs substantially between SQLite and PostgreSQL, while
// this path is operator-facing and capped at 100k source rows.
func (d Deps) handleRequestAnalytics(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	window, err := analyticsWindow(r.URL.Query().Get("window"))
	if err != "" {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	bucket, err := analyticsBucket(r.URL.Query().Get("bucket"), window)
	if err != "" {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if window/bucket > 1000 {
		writeError(w, http.StatusBadRequest, "window contains more than 1000 buckets")
		return
	}
	now := d.Store.Now(r.Context()).UTC()
	since := now.Add(-window)
	samples, truncated, queryErr := d.analyticsSamples(r, since)
	if queryErr != nil {
		d.logErr("request analytics", queryErr)
		writeError(w, http.StatusInternalServerError, "request analytics failed")
		return
	}
	totals, services := summarizeAnalytics(samples)
	totals.ActiveSeries = len(services)
	series := analyticsSeries(samples, since, now, bucket)
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": now.Format(time.RFC3339), "since": since.Format(time.RFC3339),
		"window_seconds": int64(window.Seconds()), "bucket_seconds": int64(bucket.Seconds()),
		"truncated": truncated, "totals": totals, "series": series, "services": services,
	})
}

func analyticsWindow(value string) (time.Duration, string) {
	if strings.TrimSpace(value) == "" {
		return 24 * time.Hour, ""
	}
	window, err := time.ParseDuration(value)
	if err != nil || window < 15*time.Minute || window > 30*24*time.Hour {
		return 0, "window must be a duration between 15m and 720h"
	}
	return window, ""
}

func analyticsBucket(value string, window time.Duration) (time.Duration, string) {
	if strings.TrimSpace(value) == "" || value == "auto" {
		switch {
		case window <= 2*time.Hour:
			return 5 * time.Minute, ""
		case window <= 48*time.Hour:
			return time.Hour, ""
		default:
			return 24 * time.Hour, ""
		}
	}
	bucket, err := time.ParseDuration(value)
	if err != nil || bucket < time.Minute || bucket > 24*time.Hour {
		return 0, "bucket must be auto or a duration between 1m and 24h"
	}
	return bucket, ""
}

func (d Deps) analyticsSamples(r *http.Request, since time.Time) ([]requestAnalyticsSample, bool, error) {
	query := `SELECT ts,provider,service,status,latency_ms FROM api_requests
		WHERE workspace = ? AND ts >= ?`
	args := []any{workspacectx.From(r.Context()), since.Format(time.RFC3339Nano)}
	if provider := strings.TrimSpace(r.URL.Query().Get("provider")); provider != "" && provider != "all" {
		query += ` AND provider = ?`
		args = append(args, provider)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, maxAnalyticsRows)
	rows, err := d.Store.DB().QueryContext(r.Context(), d.Store.Rebind(query), args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	samples := make([]requestAnalyticsSample, 0)
	for rows.Next() {
		var rawTime string
		var sample requestAnalyticsSample
		if err := rows.Scan(&rawTime, &sample.provider, &sample.service, &sample.status, &sample.latency); err != nil {
			return nil, false, err
		}
		parsed, err := time.Parse(time.RFC3339Nano, rawTime)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, rawTime)
		}
		if err == nil {
			sample.at = parsed.UTC()
			samples = append(samples, sample)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	truncated := len(samples) >= maxAnalyticsRows
	if truncated {
		samples = samples[:maxAnalyticsRows-1]
	}
	return samples, truncated, nil
}

func summarizeAnalytics(samples []requestAnalyticsSample) (requestAnalyticsTotals, []requestServiceAnalytics) {
	totals := requestAnalyticsTotals{Requests: len(samples)}
	latencies := make([]int64, 0, len(samples))
	serviceMap := map[string]*requestServiceAnalytics{}
	var totalMs int64
	for _, sample := range samples {
		if sample.status >= 400 {
			totals.Errors++
		}
		if sample.latency > totals.MaxMs {
			totals.MaxMs = sample.latency
		}
		totalMs += sample.latency
		latencies = append(latencies, sample.latency)
		key := sample.provider + "\x00" + sample.service
		group := serviceMap[key]
		if group == nil {
			group = &requestServiceAnalytics{Provider: sample.provider, Service: sample.service}
			serviceMap[key] = group
		}
		group.Requests++
		group.totalMs += sample.latency
		group.latencies = append(group.latencies, sample.latency)
		if sample.status >= 400 {
			group.Errors++
		}
		if sample.latency > group.MaxMs {
			group.MaxMs = sample.latency
		}
	}
	if totals.Requests > 0 {
		totals.ErrorRate = roundedRatio(totals.Errors, totals.Requests)
		totals.AverageMs = roundedFloat(float64(totalMs) / float64(totals.Requests))
		totals.P95Ms = percentile95(latencies)
	}
	services := make([]requestServiceAnalytics, 0, len(serviceMap))
	for _, group := range serviceMap {
		group.ErrorRate = roundedRatio(group.Errors, group.Requests)
		group.AverageMs = roundedFloat(float64(group.totalMs) / float64(group.Requests))
		group.P95Ms = percentile95(group.latencies)
		services = append(services, *group)
	}
	sort.Slice(services, func(i, j int) bool {
		if services[i].Requests != services[j].Requests {
			return services[i].Requests > services[j].Requests
		}
		return services[i].Provider+"/"+services[i].Service < services[j].Provider+"/"+services[j].Service
	})
	return totals, services
}

func analyticsSeries(samples []requestAnalyticsSample, since, now time.Time, bucket time.Duration) []requestAnalyticsPoint {
	type accumulator struct {
		requests, errors int
		total            int64
	}
	values := map[time.Time]*accumulator{}
	start := since.Truncate(bucket)
	end := now.Truncate(bucket)
	for cursor := start; !cursor.After(end); cursor = cursor.Add(bucket) {
		values[cursor] = &accumulator{}
	}
	for _, sample := range samples {
		key := sample.at.Truncate(bucket)
		value := values[key]
		if value == nil {
			continue
		}
		value.requests++
		value.total += sample.latency
		if sample.status >= 400 {
			value.errors++
		}
	}
	series := make([]requestAnalyticsPoint, 0, len(values))
	for cursor := start; !cursor.After(end); cursor = cursor.Add(bucket) {
		value := values[cursor]
		average := 0.0
		if value.requests > 0 {
			average = roundedFloat(float64(value.total) / float64(value.requests))
		}
		series = append(series, requestAnalyticsPoint{Bucket: cursor.Format(time.RFC3339), Requests: value.requests, Errors: value.errors, AverageMs: average})
	}
	return series
}

func percentile95(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	copyOf := append([]int64(nil), values...)
	sort.Slice(copyOf, func(i, j int) bool { return copyOf[i] < copyOf[j] })
	index := int(math.Ceil(float64(len(copyOf))*0.95)) - 1
	return copyOf[index]
}

func roundedRatio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return roundedFloat(float64(numerator) / float64(denominator))
}

func roundedFloat(value float64) float64 { return math.Round(value*1000) / 1000 }
