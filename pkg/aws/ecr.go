package aws

// ECR emulates the AWS JSON control plane for repositories and image
// manifests. Layer upload endpoints are intentionally outside this first
// tranche; SDK/Terraform repository lifecycle and image metadata workflows
// use the native AmazonEC2ContainerRegistry target protocol.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type ecrService struct{ svc }

func newECR(d gateway.Deps) gateway.Service { return &ecrService{svc{deps: d}} }
func (s *ecrService) Provider() string      { return "aws" }
func (s *ecrService) Name() string          { return "ecr" }
func (s *ecrService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/ecr/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_ecr_repositories (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  created_at TEXT, updated_at TEXT, PRIMARY KEY (workspace,name)
);
CREATE TABLE IF NOT EXISTS aws_ecr_images (
  workspace TEXT NOT NULL DEFAULT 'default', repository TEXT NOT NULL,
  digest TEXT NOT NULL, tag TEXT NOT NULL DEFAULT '', manifest TEXT NOT NULL,
  pushed_at TEXT NOT NULL, PRIMARY KEY (workspace,repository,digest)
);
CREATE INDEX IF NOT EXISTS idx_aws_ecr_images_tag ON aws_ecr_images(workspace,repository,tag);
`}}
}
func (s *ecrService) RegisterHTTP(mux *http.ServeMux) { mux.HandleFunc("POST /", s.serve) }

func (s *ecrService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "CreateRepository":
		s.createRepository(r.Context(), w, body)
	case "DescribeRepositories":
		s.describeRepositories(r.Context(), w, body)
	case "DeleteRepository":
		s.deleteRepository(r.Context(), w, body)
	case "PutImage":
		s.putImage(r.Context(), w, body)
	case "BatchGetImage":
		s.batchGetImage(r.Context(), w, body)
	case "DescribeImages":
		s.describeImages(r.Context(), w, body)
	case "ListImages":
		s.listImages(r.Context(), w, body)
	case "BatchDeleteImage":
		s.batchDeleteImage(r.Context(), w, body)
	case "GetAuthorizationToken":
		s.authorizationToken(r.Context(), w)
	case "PutImageScanningConfiguration", "PutImageTagMutability", "PutLifecyclePolicy", "SetRepositoryPolicy":
		s.updateRepository(r.Context(), w, body)
	case "GetLifecyclePolicy", "GetRepositoryPolicy":
		s.getRepositoryPolicy(r.Context(), w, body)
	case "TagResource", "UntagResource", "ListTagsForResource":
		s.tags(r.Context(), w, body, targetOp(r))
	default:
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "unsupported ECR operation: "+targetOp(r))
	}
}

func (s *ecrService) repository(ctx context.Context, name string) (*primaryRow, map[string]any) {
	row, _ := s.getPrimary(ctx, "aws_ecr_repositories", name)
	if row == nil {
		return nil, nil
	}
	attrs := map[string]any{}
	unmarshalJSON(row.Attributes, &attrs)
	return row, attrs
}

func (s *ecrService) createRepository(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["repositoryName"])
	if name == "" {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "repositoryName is required")
		return
	}
	if row, _ := s.repository(ctx, name); row != nil {
		jsonError(w, http.StatusBadRequest, "RepositoryAlreadyExistsException", "repository already exists")
		return
	}
	now := s.store().Now(ctx)
	repository := map[string]any{
		"repositoryArn": arn("ecr", s.region(), "repository/"+name), "registryId": accountID,
		"repositoryName": name, "repositoryUri": accountID + ".dkr.ecr." + s.region() + ".amazonaws.com/" + name,
		"createdAt": float64(now.Unix()), "imageTagMutability": stringOr(body["imageTagMutability"], "MUTABLE"),
		"imageScanningConfiguration": valueOr(body["imageScanningConfiguration"], map[string]any{"scanOnPush": false}),
		"encryptionConfiguration":    valueOr(body["encryptionConfiguration"], map[string]any{"encryptionType": "AES256"}),
		"tags":                       valueOr(body["tags"], []any{}),
	}
	attrs, _ := marshalJSON(repository)
	if err := s.putPrimary(ctx, "aws_ecr_repositories", name, s.region(), attrs, nil, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	s.register(ctx, "ecr", "repository", name, s.region(), repository)
	writeJSON(w, http.StatusOK, map[string]any{"repository": repository})
}

func (s *ecrService) describeRepositories(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	wanted := stringList(body["repositoryNames"])
	rows, err := s.listPrimary(ctx, "aws_ecr_repositories")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	allowed := map[string]bool{}
	for _, name := range wanted {
		allowed[name] = true
	}
	repositories := []any{}
	for _, row := range rows {
		if len(allowed) > 0 && !allowed[row.Name] {
			continue
		}
		attrs := map[string]any{}
		unmarshalJSON(row.Attributes, &attrs)
		if str(attrs["repositoryName"]) == "" {
			attrs["repositoryName"] = row.Name
			attrs["repositoryArn"] = arn("ecr", stringOr(row.Region, s.region()), "repository/"+row.Name)
			attrs["registryId"] = accountID
			attrs["repositoryUri"] = accountID + ".dkr.ecr." + stringOr(row.Region, s.region()) + ".amazonaws.com/" + row.Name
		}
		repositories = append(repositories, attrs)
	}
	if len(wanted) > 0 && len(repositories) != len(wanted) {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "one or more repositories were not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": repositories})
}

func (s *ecrService) deleteRepository(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["repositoryName"])
	_, repository := s.repository(ctx, name)
	if repository == nil {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "repository not found")
		return
	}
	var images int
	_ = s.store().DB().QueryRow(s.store().Rebind(`SELECT COUNT(*) FROM aws_ecr_images WHERE workspace=? AND repository=?`), workspacectx.From(ctx), name).Scan(&images)
	force, _ := body["force"].(bool)
	if images > 0 && !force {
		jsonError(w, http.StatusBadRequest, "RepositoryNotEmptyException", "repository contains images")
		return
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_ecr_images WHERE workspace=? AND repository=?`), workspacectx.From(ctx), name)
	_ = s.deletePrimary(ctx, "aws_ecr_repositories", name)
	s.deregister(ctx, "ecr", "repository", name)
	writeJSON(w, http.StatusOK, map[string]any{"repository": repository})
}

type ecrImage struct {
	Digest   string
	Tag      string
	Manifest string
	PushedAt string
}

func (s *ecrService) image(ctx context.Context, repository string, id map[string]any) *ecrImage {
	query := `SELECT digest,tag,manifest,pushed_at FROM aws_ecr_images WHERE workspace=? AND repository=?`
	args := []any{workspacectx.From(ctx), repository}
	if digest := str(id["imageDigest"]); digest != "" {
		query += ` AND digest=?`
		args = append(args, digest)
	} else {
		query += ` AND tag=?`
		args = append(args, str(id["imageTag"]))
	}
	var image ecrImage
	if err := s.store().DB().QueryRow(s.store().Rebind(query), args...).Scan(&image.Digest, &image.Tag, &image.Manifest, &image.PushedAt); err != nil {
		return nil
	}
	return &image
}

func imageID(image *ecrImage) map[string]any {
	id := map[string]any{"imageDigest": image.Digest}
	if image.Tag != "" {
		id["imageTag"] = image.Tag
	}
	return id
}

func (s *ecrService) putImage(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	repository := str(body["repositoryName"])
	if row, _ := s.repository(ctx, repository); row == nil {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "repository not found")
		return
	}
	manifest := str(body["imageManifest"])
	if manifest == "" {
		jsonError(w, http.StatusBadRequest, "InvalidParameterException", "imageManifest is required")
		return
	}
	digest := str(body["imageDigest"])
	if digest == "" {
		sum := sha256.Sum256([]byte(manifest))
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}
	tag := str(body["imageTag"])
	if tag != "" {
		_, _ = s.store().DB().Exec(s.store().Rebind(`UPDATE aws_ecr_images SET tag='' WHERE workspace=? AND repository=? AND tag=?`), workspacectx.From(ctx), repository, tag)
	}
	_, err := s.store().DB().Exec(s.store().Rebind(`INSERT INTO aws_ecr_images(workspace,repository,digest,tag,manifest,pushed_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT(workspace,repository,digest) DO UPDATE SET tag=excluded.tag,manifest=excluded.manifest,pushed_at=excluded.pushed_at`),
		workspacectx.From(ctx), repository, digest, tag, manifest, s.nowTS(ctx))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	image := &ecrImage{Digest: digest, Tag: tag, Manifest: manifest, PushedAt: s.nowTS(ctx)}
	writeJSON(w, http.StatusOK, map[string]any{"image": map[string]any{
		"registryId": accountID, "repositoryName": repository, "imageId": imageID(image), "imageManifest": manifest,
	}})
}

func (s *ecrService) listRepositoryImages(ctx context.Context, repository string) ([]ecrImage, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(`SELECT digest,tag,manifest,pushed_at FROM aws_ecr_images WHERE workspace=? AND repository=? ORDER BY pushed_at,digest`), workspacectx.From(ctx), repository)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := []ecrImage{}
	for rows.Next() {
		var image ecrImage
		if err := rows.Scan(&image.Digest, &image.Tag, &image.Manifest, &image.PushedAt); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, rows.Err()
}

func (s *ecrService) listImages(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	repository := str(body["repositoryName"])
	if row, _ := s.repository(ctx, repository); row == nil {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "repository not found")
		return
	}
	images, err := s.listRepositoryImages(ctx, repository)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	ids := []any{}
	for i := range images {
		ids = append(ids, imageID(&images[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"imageIds": ids})
}

func (s *ecrService) describeImages(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	repository := str(body["repositoryName"])
	images, err := s.listRepositoryImages(ctx, repository)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "ServerException", err.Error())
		return
	}
	details := []any{}
	for i := range images {
		detail := map[string]any{"registryId": accountID, "repositoryName": repository, "imageDigest": images[i].Digest, "imagePushedAt": images[i].PushedAt}
		if images[i].Tag != "" {
			detail["imageTags"] = []string{images[i].Tag}
		}
		details = append(details, detail)
	}
	writeJSON(w, http.StatusOK, map[string]any{"imageDetails": details})
}

func (s *ecrService) batchGetImage(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	repository := str(body["repositoryName"])
	images := []any{}
	failures := []any{}
	for _, rawID := range asList(body["imageIds"]) {
		id, _ := rawID.(map[string]any)
		image := s.image(ctx, repository, id)
		if image == nil {
			failures = append(failures, map[string]any{"imageId": id, "failureCode": "ImageNotFound", "failureReason": "Requested image not found"})
			continue
		}
		images = append(images, map[string]any{"registryId": accountID, "repositoryName": repository, "imageId": imageID(image), "imageManifest": image.Manifest})
	}
	writeJSON(w, http.StatusOK, map[string]any{"images": images, "failures": failures})
}

func (s *ecrService) batchDeleteImage(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	repository := str(body["repositoryName"])
	deleted := []any{}
	failures := []any{}
	for _, rawID := range asList(body["imageIds"]) {
		id, _ := rawID.(map[string]any)
		image := s.image(ctx, repository, id)
		if image == nil {
			failures = append(failures, map[string]any{"imageId": id, "failureCode": "ImageNotFound"})
			continue
		}
		_, _ = s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_ecr_images WHERE workspace=? AND repository=? AND digest=?`), workspacectx.From(ctx), repository, image.Digest)
		deleted = append(deleted, imageID(image))
	}
	writeJSON(w, http.StatusOK, map[string]any{"imageIds": deleted, "failures": failures})
}

func (s *ecrService) authorizationToken(ctx context.Context, w http.ResponseWriter) {
	token := base64.StdEncoding.EncodeToString([]byte("AWS:nimbus-" + randHex(16)))
	writeJSON(w, http.StatusOK, map[string]any{"authorizationData": []any{map[string]any{
		"authorizationToken": token, "expiresAt": float64(s.store().Now(ctx).Add(12 * time.Hour).Unix()),
		"proxyEndpoint": "https://" + accountID + ".dkr.ecr." + s.region() + ".amazonaws.com",
	}}})
}

func (s *ecrService) updateRepository(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["repositoryName"])
	row, repository := s.repository(ctx, name)
	if row == nil {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "repository not found")
		return
	}
	for _, key := range []string{"imageScanningConfiguration", "imageTagMutability", "lifecyclePolicyText", "policyText"} {
		if value, exists := body[key]; exists {
			repository[key] = value
		}
	}
	attrs, _ := marshalJSON(repository)
	_ = s.putPrimary(ctx, "aws_ecr_repositories", name, s.region(), attrs, nil, nil)
	s.register(ctx, "ecr", "repository", name, s.region(), repository)
	writeJSON(w, http.StatusOK, map[string]any{"repository": repository, "repositoryName": name, "registryId": accountID})
}

func (s *ecrService) getRepositoryPolicy(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["repositoryName"])
	_, repository := s.repository(ctx, name)
	if repository == nil {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "repository not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"registryId": accountID, "repositoryName": name,
		"lifecyclePolicyText": repository["lifecyclePolicyText"], "policyText": repository["policyText"]})
}

func (s *ecrService) tags(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	identifier := str(body["resourceArn"])
	if identifier == "" {
		identifier = str(body["resourceArn"])
	}
	name := awsNameFromARN(identifier)
	_, repository := s.repository(ctx, name)
	if repository == nil {
		jsonError(w, http.StatusBadRequest, "RepositoryNotFoundException", "repository not found")
		return
	}
	tags := asList(repository["tags"])
	switch operation {
	case "TagResource":
		tags = append(tags, asList(body["tags"])...)
	case "UntagResource":
		remove := map[string]bool{}
		for _, key := range stringList(body["tagKeys"]) {
			remove[key] = true
		}
		filtered := []any{}
		for _, tag := range tags {
			if !remove[mapString(tag, "Key")] && !remove[mapString(tag, "key")] {
				filtered = append(filtered, tag)
			}
		}
		tags = filtered
	}
	repository["tags"] = tags
	attrs, _ := marshalJSON(repository)
	_ = s.putPrimary(ctx, "aws_ecr_repositories", name, s.region(), attrs, nil, nil)
	s.register(ctx, "ecr", "repository", name, s.region(), repository)
	if operation == "ListTagsForResource" {
		writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
