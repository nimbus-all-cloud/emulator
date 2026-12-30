package conformance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"
)

const (
	Suite           = "nimbus-conformance"
	Version         = "v1"
	Methodology     = "Score = passed / (passed + failed) * 100. Skipped operations are excluded; zero scored operations produce 0."
	maxBodySize     = 2 << 20
	timestampLayout = "2006-01-02T15:04:05.000000000Z"
)

var identifierPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

type Report struct {
	Suite           string          `json:"suite"`
	Version         string          `json:"version"`
	GeneratedAt     time.Time       `json:"generated_at"`
	DockerAvailable bool            `json:"docker_available"`
	Services        []ServiceResult `json:"services"`
}

type ServiceResult struct {
	Provider string     `json:"provider"`
	Service  string     `json:"service"`
	Ops      []OpResult `json:"ops"`
}

type OpResult struct {
	Op     string `json:"op"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type PublicScore struct {
	ID          string  `json:"id"`
	Suite       string  `json:"suite"`
	Version     string  `json:"version"`
	GeneratedAt string  `json:"generated_at"`
	Services    int     `json:"services"`
	Operations  int     `json:"operations"`
	Passed      int     `json:"passed"`
	Failed      int     `json:"failed"`
	Skipped     int     `json:"skipped"`
	Score       float64 `json:"score"`
}

func DecodeReport(w http.ResponseWriter, r *http.Request) (Report, error) {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			return Report{}, errors.New("Content-Type must be application/json")
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodySize))
	if err != nil {
		return Report{}, fmt.Errorf("read report body: %w", err)
	}
	if len(body) == 0 {
		return Report{}, errors.New("report body is required")
	}
	if len(body) > maxBodySize {
		return Report{}, fmt.Errorf("report body exceeds %d bytes", maxBodySize)
	}
	if !utf8.Valid(body) {
		return Report{}, errors.New("report body must be valid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var report Report
	if err := decoder.Decode(&report); err != nil {
		return Report{}, fmt.Errorf("decode report: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Report{}, errors.New("report body must contain exactly one JSON object")
	}
	if err := ValidateReport(report); err != nil {
		return Report{}, err
	}
	return report, nil
}

func ValidateReport(report Report) error {
	if report.Suite != Suite {
		return errors.New("suite must be nimbus-conformance")
	}
	if report.Version != Version {
		return errors.New("version must be v1")
	}
	if report.GeneratedAt.IsZero() {
		return errors.New("generated_at must be a valid RFC 3339 timestamp")
	}
	if report.Services == nil {
		return errors.New("services must be an array")
	}
	if len(report.Services) > 1000 {
		return errors.New("services must contain at most 1000 entries")
	}
	for i, service := range report.Services {
		if service.Provider != "aws" && service.Provider != "azure" && service.Provider != "gcp" {
			return fmt.Errorf("services[%d].provider must be aws, azure, or gcp", i)
		}
		if !identifierPattern.MatchString(service.Service) {
			return fmt.Errorf("services[%d].service is invalid", i)
		}
		if service.Ops == nil {
			return fmt.Errorf("services[%d].ops must be an array", i)
		}
		if len(service.Ops) > 1000 {
			return fmt.Errorf("services[%d].ops must contain at most 1000 entries", i)
		}
		for j, op := range service.Ops {
			if !identifierPattern.MatchString(op.Op) {
				return fmt.Errorf("services[%d].ops[%d].op is invalid", i, j)
			}
			if op.Status != "passed" && op.Status != "failed" && op.Status != "skipped" {
				return fmt.Errorf("services[%d].ops[%d].status is invalid", i, j)
			}
			if utf8.RuneCountInString(op.Reason) > 512 {
				return fmt.Errorf("services[%d].ops[%d].reason exceeds 512 characters", i, j)
			}
		}
	}
	return nil
}

func Project(report Report) PublicScore {
	score := PublicScore{
		Suite: Suite, Version: Version,
		GeneratedAt: report.GeneratedAt.UTC().Format(timestampLayout),
		Services:    len(report.Services),
	}
	for _, service := range report.Services {
		score.Operations += len(service.Ops)
		for _, op := range service.Ops {
			switch op.Status {
			case "passed":
				score.Passed++
			case "failed":
				score.Failed++
			case "skipped":
				score.Skipped++
			}
		}
	}
	if scored := score.Passed + score.Failed; scored > 0 {
		score.Score = float64(score.Passed) / float64(scored) * 100
	}
	canonical, _ := json.Marshal(struct {
		Suite       string  `json:"suite"`
		Version     string  `json:"version"`
		GeneratedAt string  `json:"generated_at"`
		Services    int     `json:"services"`
		Operations  int     `json:"operations"`
		Passed      int     `json:"passed"`
		Failed      int     `json:"failed"`
		Skipped     int     `json:"skipped"`
		Score       float64 `json:"score"`
	}{score.Suite, score.Version, score.GeneratedAt, score.Services, score.Operations,
		score.Passed, score.Failed, score.Skipped, score.Score})
	digest := sha256.Sum256(canonical)
	score.ID = "sha256:" + hex.EncodeToString(digest[:])
	return score
}
