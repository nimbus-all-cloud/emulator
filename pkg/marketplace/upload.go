package marketplace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	localUploadMaxBytes       = 8 << 20
	localUploadMaxFiles       = 512
	localUploadMaxFileBytes   = 4 << 20
	localUploadBodyAllowance  = localUploadMaxBytes + 64<<10
	localModuleVersion        = "0.0.0-local"
	localModuleDefaultName    = "local-module"
	localModuleDefaultSpace   = "local"
	localUploadMaxMemoryBytes = 1 << 20
)

// errUploadTooLarge marks cap violations so the handler answers 413 while
// malformed or unsafe archives stay 400.
var errUploadTooLarge = errors.New("local module upload exceeds the archive limits")

var localUploadFields = map[string]bool{
	"module": true, "provider": true, "name": true, "namespace": true,
	"engine": true, "variables": true, "acknowledge_untrusted_code": true,
}

// validateLocalModule accepts a confined tar.gz upload of one Terraform module
// root and validates it plan-only through the same runner as Registry modules.
// Auth, RBAC, workspace, and audit boundaries are inherited from the parent mux.
func (s *Service) validateLocalModule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, localUploadBodyAllowance)
	if err := r.ParseMultipartForm(localUploadMaxMemoryBytes); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("%w: compressed archive must be at most %d MiB", errUploadTooLarge, localUploadMaxBytes>>20))
			return
		}
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid local module upload: %w", err))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
		for key := range r.MultipartForm.Value {
			if !localUploadFields[key] || key == "module" {
				writeError(w, http.StatusBadRequest, fmt.Errorf("unknown form field %q", key))
				return
			}
		}
		for key := range r.MultipartForm.File {
			if key != "module" {
				writeError(w, http.StatusBadRequest, fmt.Errorf("unknown form field %q", key))
				return
			}
		}
	}

	provider := strings.ToLower(multipartValue(r.MultipartForm, "provider"))
	switch provider {
	case "aws", "azurerm", "google":
	default:
		writeError(w, http.StatusBadRequest, errors.New(`provider must be "aws", "azurerm", or "google"`))
		return
	}
	namespace := multipartValue(r.MultipartForm, "namespace")
	if namespace == "" {
		namespace = localModuleDefaultSpace
	}
	name := multipartValue(r.MultipartForm, "name")
	if name == "" {
		name = localModuleDefaultName
	}
	if !validSegment(namespace) || !validSegment(name) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%w: namespace and name must be alphanumeric segments with - or _", ErrInvalidAddress))
		return
	}
	engine := strings.ToLower(multipartValue(r.MultipartForm, "engine"))
	if engine != "" {
		if _, err := normalizeEngineID(engine); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	variables := map[string]any{}
	if raw := multipartValue(r.MultipartForm, "variables"); raw != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		if err := decoder.Decode(&variables); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("variables must be a JSON object: %v", err))
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			writeError(w, http.StatusBadRequest, errors.New("variables must contain one JSON object"))
			return
		}
		if variables == nil {
			writeError(w, http.StatusBadRequest, errors.New("variables must be a JSON object"))
			return
		}
		if len(variables) > 256 {
			writeError(w, http.StatusBadRequest, errors.New("a validation may provide at most 256 module inputs"))
			return
		}
	}

	detail := ModuleDetail{ModuleSummary: ModuleSummary{
		Address:   namespace + "/" + name + "/" + provider,
		Namespace: namespace, Name: name, Provider: provider, System: provider,
		Version: localModuleVersion,
	}}
	if multipartValue(r.MultipartForm, "acknowledge_untrusted_code") != "true" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":          "explicit acknowledgement is required before executing an uploaded module",
			"required_field": "acknowledge_untrusted_code",
			"warnings":       customModuleWarnings(detail),
		})
		return
	}

	file, _, err := r.FormFile("module")
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("a module .tar.gz file is required"))
		return
	}
	defer file.Close()
	extracted, err := extractModuleArchive(file)
	if err != nil {
		if errors.Is(err, errUploadTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, err)
			return
		}
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// The runner copies the extracted tree into its own disposable workspace
	// before executing, so removing the upload directory afterwards is safe.
	defer os.RemoveAll(extracted)
	digest, err := canonicalTreeDigest(extracted)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("module archive has no readable module source: %w", err))
		return
	}
	detail.LocalSource = extracted
	detail.ExpectedDigest = digest

	s.logger.InfoContext(r.Context(), "marketplace local module validation started", "module", detail.Address, "engine", engine, "provided_inputs", len(variables))
	report := s.validator.Validate(r.Context(), detail, variables, engine)
	if err := s.saveValidation(r.Context(), report); err != nil {
		s.logger.ErrorContext(r.Context(), "marketplace validation evidence was not persisted", "validation_id", report.ID, "err", err)
		report.Warnings = append(report.Warnings, "Validation completed, but Nimbus could not persist its historical evidence. Download this report now.")
	}
	writeJSON(w, http.StatusOK, map[string]any{"validation": report})
}

func multipartValue(form *multipart.Form, key string) string {
	if form == nil {
		return ""
	}
	values := form.Value[key]
	if len(values) == 0 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

// extractModuleArchive streams one gzipped tar into a fresh mode-0700
// directory. Only regular files and directories are written; absolute paths,
// ".." segments, links, and device entries are rejected.
func extractModuleArchive(source io.Reader) (string, error) {
	compressed, err := io.ReadAll(io.LimitReader(source, localUploadMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read module archive: %w", err)
	}
	if int64(len(compressed)) > localUploadMaxBytes {
		return "", fmt.Errorf("%w: compressed archive must be at most %d MiB", errUploadTooLarge, localUploadMaxBytes>>20)
	}
	gzipReader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return "", errors.New("module archive must be a gzip-compressed tar (.tar.gz)")
	}
	defer gzipReader.Close()
	dir, err := os.MkdirTemp("", "nimbus-marketplace-upload-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	tarReader := tar.NewReader(gzipReader)
	entries := 0
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("module archive is malformed: %w", err)
		}
		entries++
		if entries > localUploadMaxFiles {
			return "", fmt.Errorf("%w: module archive exceeds %d files", errUploadTooLarge, localUploadMaxFiles)
		}
		target, err := safeArchiveTarget(dir, header.Name)
		if err != nil {
			return "", err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return "", fmt.Errorf("extract module archive: %w", err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if header.Size < 0 || header.Size > localUploadMaxFileBytes {
				return "", fmt.Errorf("%w: archive entry %q exceeds the %d MiB per-file limit", errUploadTooLarge, header.Name, localUploadMaxFileBytes>>20)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return "", fmt.Errorf("extract module archive: %w", err)
			}
			if err := writeArchiveFile(target, tarReader); err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("archive entry %q is not a regular file or directory; links and devices are not accepted", header.Name)
		}
	}
	keep = true
	return dir, nil
}

func safeArchiveTarget(root, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("archive entry has an empty name")
	}
	if path.IsAbs(name) || filepath.IsAbs(name) {
		return "", fmt.Errorf("archive entry %q uses an absolute path", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." {
			return "", fmt.Errorf("archive entry %q escapes the module root", name)
		}
	}
	cleaned := path.Clean(name)
	if cleaned == "." {
		return root, nil
	}
	target := filepath.Join(root, filepath.FromSlash(cleaned))
	if target != root && !strings.HasPrefix(target, root+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry %q escapes the module root", name)
	}
	return target, nil
}

func writeArchiveFile(target string, source io.Reader) error {
	file, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("extract module archive: %w", err)
	}
	defer file.Close()
	written, err := io.Copy(file, io.LimitReader(source, localUploadMaxFileBytes+1))
	if err != nil {
		return fmt.Errorf("extract module archive: %w", err)
	}
	if written > localUploadMaxFileBytes {
		return fmt.Errorf("%w: archive entry %q exceeds the %d MiB per-file limit", errUploadTooLarge, filepath.Base(target), localUploadMaxFileBytes>>20)
	}
	return nil
}
