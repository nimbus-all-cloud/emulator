// Package cost — cost prediction engine (SPEC §8.5).
//
// state.go implements the Terraform-state cost-estimation feature: it reads
// a .tfstate JSON file from the emulated object stores (AWS S3, GCP GCS, or
// Azure Blob), parses it, maps every supported managed resource to a db.Resource
// row without persisting anything, and prices each row against the static
// pricing tables. The endpoint is intentionally read-only so that estimate
// calls never mutate the resources registry or cost_monthly column.
package cost

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/terraform"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// StateSource identifies a Terraform state file stored in one of the
// emulated object stores.
type StateSource struct {
	Provider string `json:"provider"` // aws | gcp | azure
	Bucket   string `json:"bucket"`   // S3 bucket / GCS bucket / Azure container
	Key      string `json:"key"`      // S3 key / GCS object name / Azure blob name
}

// StateObject is a candidate state file listed from an emulated object store.
type StateObject struct {
	Key       string `json:"key"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updated_at"`
}

// StateFileReport is one parsed + estimated state file in an estimate call.
type StateFileReport struct {
	Provider  string                      `json:"provider"`
	Bucket    string                      `json:"bucket"`
	Key       string                      `json:"key"`
	Bytes     int                         `json:"bytes"`
	Resources int                         `json:"resources"` // mapped resource rows
	Skipped   []terraform.SkippedResource `json:"skipped"`
	Monthly   float64                     `json:"monthly"` // USD/mo for this file
}

// StateEstimate is the response body of POST /api/v1/cost/estimate-state.
type StateEstimate struct {
	Breakdown  Breakdown         `json:"breakdown"`
	StateFiles []StateFileReport `json:"state_files"`
}

// maxStateObjectBytes caps the size of a state file fetched from the
// object store (10 MiB, matching the terraform import endpoint limit).
const maxStateObjectBytes = 10 << 20

// maxStateFiles caps how many state files can be estimated in a single call
// to bound CPU and memory for untrusted multi-source requests.
const maxStateFiles = 10

// ListStateObjects returns the latest version of every object in the given
// bucket/container, ordered by key. The provider field selects the object
// store table to query (aws_s3_objects, gcp_gcs_objects, or azure_blobs).
func ListStateObjects(ctx context.Context, st *db.Store, provider, bucket string) ([]StateObject, error) {
	ws := workspacectx.From(ctx)
	switch provider {
	case "aws":
		return listS3Objects(ctx, st, ws, bucket)
	case "gcp":
		return listGCSObjects(ctx, st, ws, bucket)
	case "azure":
		return listAzureBlobs(ctx, st, ws, bucket)
	default:
		return nil, fmt.Errorf("cost/estimate-state: unsupported provider %q (want aws|gcp|azure)", provider)
	}
}

// fetchStateObject reads the latest non-delete-marker version of a single
// object from the emulated object store. It returns the raw bytes.
func fetchStateObject(ctx context.Context, st *db.Store, src StateSource) ([]byte, error) {
	ws := workspacectx.From(ctx)
	switch src.Provider {
	case "aws":
		return fetchS3Object(ctx, st, ws, src.Bucket, src.Key)
	case "gcp":
		return fetchGCSObject(ctx, st, ws, src.Bucket, src.Key)
	case "azure":
		return fetchAzureBlob(ctx, st, ws, src.Bucket, src.Key)
	default:
		return nil, fmt.Errorf("cost/estimate-state: unsupported provider %q", src.Provider)
	}
}

// EstimateStateBreakdown reads one or more Terraform state files from the
// emulated object stores, parses and prices every supported resource inside
// them, and returns the aggregated Breakdown. No store mutations occur:
// the resources registry and cost_monthly columns are left untouched.
func EstimateStateBreakdown(ctx context.Context, st *db.Store, sources []StateSource) (*StateEstimate, error) {
	if len(sources) == 0 {
		return nil, fmt.Errorf("cost/estimate-state: at least one source is required")
	}
	if len(sources) > maxStateFiles {
		return nil, fmt.Errorf("cost/estimate-state: too many sources (max %d)", maxStateFiles)
	}
	if err := ensureLoaded(); err != nil {
		return nil, err
	}
	result := &StateEstimate{
		Breakdown: Breakdown{
			PerProvider: map[string]float64{},
			PerService:  map[string]float64{},
			PerResource: []ResourceCost{},
		},
		StateFiles: make([]StateFileReport, 0, len(sources)),
	}
	var total float64
	for _, src := range sources {
		fileBytes, err := fetchStateObject(ctx, st, src)
		report := StateFileReport{
			Provider: src.Provider,
			Bucket:   src.Bucket,
			Key:      src.Key,
		}
		if err != nil {
			report.Skipped = []terraform.SkippedResource{{
				Address: src.Provider + "/" + src.Bucket + "/" + src.Key,
				Reason:  "failed to fetch object: " + err.Error(),
			}}
			result.StateFiles = append(result.StateFiles, report)
			continue
		}
		stParsed, err := terraform.ParseState(fileBytes)
		if err != nil {
			report.Bytes = len(fileBytes)
			report.Skipped = []terraform.SkippedResource{{
				Address: src.Provider + "/" + src.Bucket + "/" + src.Key,
				Reason:  "invalid state JSON: " + err.Error(),
			}}
			result.StateFiles = append(result.StateFiles, report)
			continue
		}
		resources, skipped := terraform.ResourcesFromState(stParsed)
		report.Bytes = len(fileBytes)
		report.Skipped = skipped
		report.Resources = len(resources)
		var fileMonthly float64
		for _, r := range resources {
			rc, err := EstimateResource(r)
			if err != nil {
				return nil, fmt.Errorf("cost/estimate-state: estimate %s: %w", r.ID, err)
			}
			total += rc.Monthly
			fileMonthly += rc.Monthly
			result.Breakdown.PerProvider[r.Provider] = round4(result.Breakdown.PerProvider[r.Provider] + rc.Monthly)
			svcKey := r.Provider + "/" + r.Service
			result.Breakdown.PerService[svcKey] = round4(result.Breakdown.PerService[svcKey] + rc.Monthly)
			result.Breakdown.PerResource = append(result.Breakdown.PerResource, rc)
		}
		report.Monthly = round4(fileMonthly)
		result.StateFiles = append(result.StateFiles, report)
	}
	result.Breakdown.TotalMonthly = round4(total)
	return result, nil
}

// --- S3 ---

func listS3Objects(ctx context.Context, st *db.Store, ws, bucket string) ([]StateObject, error) {
	rows, err := st.DB().Query(st.Rebind(
		`SELECT key, size, COALESCE(created_at, '') FROM aws_s3_objects
		 WHERE workspace = ? AND bucket = ? AND is_delete_marker = 0
		 ORDER BY key, created_at DESC`), ws, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []StateObject
	for rows.Next() {
		var o StateObject
		if err := rows.Scan(&o.Key, &o.Size, &o.UpdatedAt); err != nil {
			return nil, err
		}
		if seen[o.Key] {
			continue
		}
		seen[o.Key] = true
		out = append(out, o)
	}
	return out, rows.Err()
}

func fetchS3Object(ctx context.Context, st *db.Store, ws, bucket, key string) ([]byte, error) {
	var data []byte
	err := st.DB().QueryRow(st.Rebind(
		`SELECT data FROM aws_s3_objects
		 WHERE workspace = ? AND bucket = ? AND key = ? AND is_delete_marker = 0
		 ORDER BY created_at DESC LIMIT 1`), ws, bucket, key).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("object not found: %s/%s", bucket, key)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxStateObjectBytes {
		return nil, fmt.Errorf("state file too large (%d bytes, max %d)", len(data), maxStateObjectBytes)
	}
	return data, nil
}

// --- GCS ---

func listGCSObjects(ctx context.Context, st *db.Store, ws, bucket string) ([]StateObject, error) {
	rows, err := st.DB().Query(st.Rebind(
		`SELECT name, size, COALESCE(updated_at, created_at, '') FROM gcp_gcs_objects
		 WHERE workspace = ? AND bucket = ?
		 ORDER BY name`), ws, bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StateObject
	for rows.Next() {
		var o StateObject
		if err := rows.Scan(&o.Key, &o.Size, &o.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func fetchGCSObject(ctx context.Context, st *db.Store, ws, bucket, key string) ([]byte, error) {
	var data []byte
	err := st.DB().QueryRow(st.Rebind(
		`SELECT content FROM gcp_gcs_objects
		 WHERE workspace = ? AND bucket = ? AND name = ?`), ws, bucket, key).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("object not found: %s/%s", bucket, key)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxStateObjectBytes {
		return nil, fmt.Errorf("state file too large (%d bytes, max %d)", len(data), maxStateObjectBytes)
	}
	return data, nil
}

// --- Azure Blob ---

func listAzureBlobs(ctx context.Context, st *db.Store, ws, container string) ([]StateObject, error) {
	rows, err := st.DB().Query(st.Rebind(
		`SELECT name, LENGTH(content), COALESCE(updated_at, created_at, '') FROM azure_blobs
		 WHERE workspace = ? AND container = ?
		 ORDER BY name`), ws, container)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StateObject
	for rows.Next() {
		var o StateObject
		if err := rows.Scan(&o.Key, &o.Size, &o.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func fetchAzureBlob(ctx context.Context, st *db.Store, ws, container, name string) ([]byte, error) {
	var data []byte
	err := st.DB().QueryRow(st.Rebind(
		`SELECT content FROM azure_blobs
		 WHERE workspace = ? AND container = ? AND name = ?`), ws, container, name).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("object not found: %s/%s", container, name)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxStateObjectBytes {
		return nil, fmt.Errorf("state file too large (%d bytes, max %d)", len(data), maxStateObjectBytes)
	}
	return data, nil
}
