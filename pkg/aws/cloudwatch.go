package aws

// CloudWatch Metrics emulates the 2010-08-01 Query API. Metric identities
// and datapoints are durable and workspace-local; statistics are calculated
// deterministically from the retained datapoints at read time.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const cloudWatchXMLNS = "http://monitoring.amazonaws.com/doc/2010-08-01/"

type cloudWatchService struct{ svc }

func newCloudWatch(d gateway.Deps) gateway.Service { return &cloudWatchService{svc{deps: d}} }
func (s *cloudWatchService) Provider() string      { return "aws" }
func (s *cloudWatchService) Name() string          { return "cloudwatch" }
func (s *cloudWatchService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/cloudwatch/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_cloudwatch_metrics (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  datapoints TEXT NOT NULL DEFAULT '[]', created_at TEXT, updated_at TEXT,
  PRIMARY KEY (workspace,name)
);
`}}
}
func (s *cloudWatchService) RegisterHTTP(mux *http.ServeMux) { mux.HandleFunc("POST /", s.serve) }

type cloudWatchPoint struct {
	Timestamp string  `json:"timestamp"`
	Value     float64 `json:"value"`
	Unit      string  `json:"unit"`
}

func (s *cloudWatchService) serve(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err != nil {
		queryError(w, http.StatusBadRequest, "InvalidParameterValue", err.Error())
		return
	}
	switch form.Get("Action") {
	case "PutMetricData":
		s.putMetricData(w, form)
	case "ListMetrics":
		s.listMetrics(w, form)
	case "GetMetricStatistics":
		s.getMetricStatistics(w, form)
	case "GetMetricData":
		s.getMetricData(w, form)
	default:
		queryError(w, http.StatusBadRequest, "InvalidAction", "unsupported CloudWatch operation: "+form.Get("Action"))
	}
}

func metricDimensions(form url.Values, prefix string) map[string]string {
	dimensions := map[string]string{}
	root := prefix
	if root != "" {
		root += "."
	}
	for i := 1; ; i++ {
		name := form.Get(fmt.Sprintf("%sDimensions.member.%d.Name", root, i))
		if name == "" {
			break
		}
		dimensions[name] = form.Get(fmt.Sprintf("%sDimensions.member.%d.Value", root, i))
	}
	return dimensions
}

func metricKey(namespace, name string, dimensions map[string]string) string {
	keys := make([]string, 0, len(dimensions))
	for key := range dimensions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var canonical strings.Builder
	canonical.WriteString(namespace)
	canonical.WriteByte('\x1f')
	canonical.WriteString(name)
	for _, key := range keys {
		canonical.WriteByte('\x1f')
		canonical.WriteString(key)
		canonical.WriteByte('=')
		canonical.WriteString(dimensions[key])
	}
	sum := sha256.Sum256([]byte(canonical.String()))
	return hex.EncodeToString(sum[:16])
}

func cloudWatchMetricName(namespace, name string, dimensions map[string]string) string {
	display := strings.Trim(namespace, "/") + "/" + name
	if len(dimensions) == 0 {
		return display
	}
	return display + "#" + metricKey(namespace, name, dimensions)[:8]
}

func parseCloudWatchTime(value string, fallback time.Time) time.Time {
	if value == "" {
		return fallback
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed
	}
	return fallback
}

func metricValue(form url.Values, prefix string) (float64, bool) {
	if raw := form.Get(prefix + ".Value"); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		return value, err == nil
	}
	sum, sumErr := strconv.ParseFloat(form.Get(prefix+".StatisticValues.Sum"), 64)
	count, countErr := strconv.ParseFloat(form.Get(prefix+".StatisticValues.SampleCount"), 64)
	if sumErr == nil && countErr == nil && count > 0 {
		return sum / count, true
	}
	return 0, false
}

func (s *cloudWatchService) loadMetric(ctx context.Context, key string) (map[string]any, []cloudWatchPoint, bool) {
	var attributes, datapoints string
	err := s.store().DB().QueryRow(s.store().Rebind(`SELECT attributes,datapoints FROM aws_cloudwatch_metrics WHERE workspace=? AND name=?`), workspacectx.From(ctx), key).Scan(&attributes, &datapoints)
	if err != nil {
		return nil, nil, false
	}
	metadata := map[string]any{}
	points := []cloudWatchPoint{}
	unmarshalJSON(attributes, &metadata)
	unmarshalJSON(datapoints, &points)
	return metadata, points, true
}

func (s *cloudWatchService) saveMetric(ctx context.Context, key string, metadata map[string]any, points []cloudWatchPoint) error {
	attributes, _ := marshalJSON(metadata)
	datapoints, _ := marshalJSON(points)
	return s.putPrimary(ctx, "aws_cloudwatch_metrics", key, s.region(), attributes, []string{"datapoints"}, []any{datapoints})
}

func (s *cloudWatchService) putMetricData(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	namespace := form.Get("Namespace")
	if namespace == "" {
		queryError(w, http.StatusBadRequest, "MissingParameter", "Namespace is required")
		return
	}
	created := 0
	for i := 1; ; i++ {
		prefix := fmt.Sprintf("MetricData.member.%d", i)
		name := form.Get(prefix + ".MetricName")
		if name == "" {
			break
		}
		value, ok := metricValue(form, prefix)
		if !ok {
			queryError(w, http.StatusBadRequest, "InvalidParameterValue", "metric Value or StatisticValues is required")
			return
		}
		dimensions := metricDimensions(form, prefix)
		key := metricKey(namespace, name, dimensions)
		metadata, points, exists := s.loadMetric(ctx, key)
		if !exists {
			metadata = map[string]any{"Namespace": namespace, "MetricName": name, "Dimensions": dimensions}
		}
		unit := form.Get(prefix + ".Unit")
		if unit == "" {
			unit = "None"
		}
		at := parseCloudWatchTime(form.Get(prefix+".Timestamp"), s.store().Now(ctx))
		points = append(points, cloudWatchPoint{Timestamp: at.Format(time.RFC3339Nano), Value: value, Unit: unit})
		if len(points) > 10000 {
			points = points[len(points)-10000:]
		}
		if err := s.saveMetric(ctx, key, metadata, points); err != nil {
			queryError(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
			return
		}
		displayName := cloudWatchMetricName(namespace, name, dimensions)
		s.register(ctx, "cloudwatch", "metric", displayName, s.region(), metadata)
		created++
	}
	if created == 0 {
		queryError(w, http.StatusBadRequest, "MissingParameter", "MetricData is required")
		return
	}
	queryResponse(w, "PutMetricData", cloudWatchXMLNS, "")
}

func cloudWatchDimensionsXML(raw any) string {
	dimensions, _ := raw.(map[string]any)
	if dimensions == nil {
		if typed, ok := raw.(map[string]string); ok {
			dimensions = map[string]any{}
			for key, value := range typed {
				dimensions[key] = value
			}
		}
	}
	keys := make([]string, 0, len(dimensions))
	for key := range dimensions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&out, `<member><Name>%s</Name><Value>%s</Value></member>`, xmlEsc(key), xmlEsc(fmt.Sprint(dimensions[key])))
	}
	return out.String()
}

func (s *cloudWatchService) listMetrics(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	rows, err := s.listPrimary(ctx, "aws_cloudwatch_metrics")
	if err != nil {
		queryError(w, http.StatusInternalServerError, "InternalServiceError", err.Error())
		return
	}
	var items strings.Builder
	for _, row := range rows {
		metadata := map[string]any{}
		unmarshalJSON(row.Attributes, &metadata)
		if namespace := form.Get("Namespace"); namespace != "" && str(metadata["Namespace"]) != namespace {
			continue
		}
		if name := form.Get("MetricName"); name != "" && str(metadata["MetricName"]) != name {
			continue
		}
		fmt.Fprintf(&items, `<member><Namespace>%s</Namespace><MetricName>%s</MetricName><Dimensions>%s</Dimensions></member>`,
			xmlEsc(str(metadata["Namespace"])), xmlEsc(str(metadata["MetricName"])), cloudWatchDimensionsXML(metadata["Dimensions"]))
	}
	queryResponse(w, "ListMetrics", cloudWatchXMLNS, `<ListMetricsResult><Metrics>`+items.String()+`</Metrics></ListMetricsResult>`)
}

func requestedStatistics(form url.Values) []string {
	statistics := []string{}
	for i := 1; ; i++ {
		value := form.Get(fmt.Sprintf("Statistics.member.%d", i))
		if value == "" {
			break
		}
		statistics = append(statistics, value)
	}
	if len(statistics) == 0 {
		statistics = []string{"Average"}
	}
	return statistics
}

func metricPointXML(point cloudWatchPoint, statistics []string) string {
	var out strings.Builder
	out.WriteString(`<member><Timestamp>` + xmlEsc(point.Timestamp) + `</Timestamp>`)
	for _, statistic := range statistics {
		switch statistic {
		case "Average", "Sum", "Minimum", "Maximum":
			fmt.Fprintf(&out, `<%s>%g</%s>`, statistic, point.Value, statistic)
		case "SampleCount":
			out.WriteString(`<SampleCount>1</SampleCount>`)
		}
	}
	out.WriteString(`<Unit>` + xmlEsc(point.Unit) + `</Unit></member>`)
	return out.String()
}

func (s *cloudWatchService) matchingMetric(ctx context.Context, namespace, name string, dimensions map[string]string) ([]cloudWatchPoint, bool) {
	_, points, ok := s.loadMetric(ctx, metricKey(namespace, name, dimensions))
	return points, ok
}

func filterMetricPoints(points []cloudWatchPoint, start, end time.Time) []cloudWatchPoint {
	filtered := []cloudWatchPoint{}
	for _, point := range points {
		at := parseCloudWatchTime(point.Timestamp, time.Time{})
		if !start.IsZero() && at.Before(start) {
			continue
		}
		if !end.IsZero() && at.After(end) {
			continue
		}
		filtered = append(filtered, point)
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].Timestamp < filtered[j].Timestamp })
	return filtered
}

func (s *cloudWatchService) getMetricStatistics(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	points, ok := s.matchingMetric(ctx, form.Get("Namespace"), form.Get("MetricName"), metricDimensions(form, ""))
	if !ok {
		points = []cloudWatchPoint{}
	}
	start := parseCloudWatchTime(form.Get("StartTime"), time.Time{})
	end := parseCloudWatchTime(form.Get("EndTime"), time.Time{})
	statistics := requestedStatistics(form)
	var items strings.Builder
	for _, point := range filterMetricPoints(points, start, end) {
		items.WriteString(metricPointXML(point, statistics))
	}
	inner := `<GetMetricStatisticsResult><Label>` + xmlEsc(form.Get("MetricName")) + `</Label><Datapoints>` + items.String() + `</Datapoints></GetMetricStatisticsResult>`
	queryResponse(w, "GetMetricStatistics", cloudWatchXMLNS, inner)
}

func (s *cloudWatchService) getMetricData(w http.ResponseWriter, form url.Values) {
	ctx := formContext(form)
	start := parseCloudWatchTime(form.Get("StartTime"), time.Time{})
	end := parseCloudWatchTime(form.Get("EndTime"), time.Time{})
	var results strings.Builder
	for i := 1; ; i++ {
		prefix := fmt.Sprintf("MetricDataQueries.member.%d", i)
		id := form.Get(prefix + ".Id")
		if id == "" {
			break
		}
		metricPrefix := prefix + ".MetricStat.Metric"
		points, _ := s.matchingMetric(ctx, form.Get(metricPrefix+".Namespace"), form.Get(metricPrefix+".MetricName"), metricDimensions(form, metricPrefix))
		points = filterMetricPoints(points, start, end)
		var timestamps, values strings.Builder
		for _, point := range points {
			timestamps.WriteString(`<member>` + xmlEsc(point.Timestamp) + `</member>`)
			fmt.Fprintf(&values, `<member>%g</member>`, point.Value)
		}
		fmt.Fprintf(&results, `<member><Id>%s</Id><Label>%s</Label><StatusCode>Complete</StatusCode><Timestamps>%s</Timestamps><Values>%s</Values></member>`,
			xmlEsc(id), xmlEsc(form.Get(prefix+".Label")), timestamps.String(), values.String())
	}
	queryResponse(w, "GetMetricData", cloudWatchXMLNS, `<GetMetricDataResult><MetricDataResults>`+results.String()+`</MetricDataResults></GetMetricDataResult>`)
}
