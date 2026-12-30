package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
)

const validationBodyMax = 512 << 10

type Service struct {
	registry         Registry
	validator        Validator
	logger           *slog.Logger
	store            *db.Store
	historyRetention time.Duration
	features         featuregate.Gate
}

func NewService(store *db.Store, logger *slog.Logger) *Service {
	service, err := NewServiceChecked(store, logger)
	if err == nil {
		return service
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error("marketplace configuration is invalid", "err", err)
	return &Service{registry: failingRegistry{err: err}, validator: NewRunner(logger), logger: logger, store: store, historyRetention: defaultHistoryRetention}
}

// NewServiceChecked fails startup when an explicitly configured signed
// catalog cannot be authenticated, has expired, or no longer matches its
// module source trees. New application wiring must use this constructor.
func NewServiceChecked(store *db.Store, logger *slog.Logger) (*Service, error) {
	if logger == nil {
		logger = slog.Default()
	}
	registry, err := registryFromEnv(logger)
	if err != nil {
		return nil, err
	}
	historyRetention, err := parseHistoryRetention(os.Getenv("NIMBUS_MARKETPLACE_HISTORY_RETENTION"))
	if err != nil {
		return nil, err
	}
	return &Service{registry: registry, validator: NewRunner(logger), logger: logger,
		store: store, historyRetention: historyRetention}, nil
}

func (s *Service) SetFeatureGate(gate featuregate.Gate) {
	s.features = gate
}

type failingRegistry struct{ err error }

func (registry failingRegistry) List(context.Context, string, string, int, int) (CatalogResult, error) {
	return CatalogResult{}, registry.err
}
func (registry failingRegistry) Detail(context.Context, string, string, string, string) (ModuleDetail, error) {
	return ModuleDetail{}, registry.err
}
func (registry failingRegistry) ResolveURL(context.Context, string) (ModuleDetail, error) {
	return ModuleDetail{}, registry.err
}

// RegisterRoutes mounts the curated catalog, custom-link resolution, detail,
// and plan-only validation endpoints. The parent app wraps them in shared auth, RBAC,
// workspace, licensing, mutation-audit, and request-observability boundary.
func RegisterRoutes(mux *http.ServeMux, service *Service) {
	if service == nil {
		service = NewService(nil, nil)
	}
	mux.HandleFunc("GET /api/v1/marketplace/modules", service.listModules)
	mux.HandleFunc("GET /api/v1/marketplace/engines", service.listEngines)
	mux.HandleFunc("GET /api/v1/marketplace/modules/{namespace}/{name}/{provider}", service.moduleDetail)
	mux.HandleFunc("GET /api/v1/marketplace/modules/{namespace}/{name}/{provider}/docs", service.moduleDocs)
	mux.HandleFunc("POST /api/v1/marketplace/custom-modules/resolve", service.resolveCustomModule)
	mux.HandleFunc("POST /api/v1/marketplace/validations", service.validateModule)
	mux.HandleFunc("POST /api/v1/marketplace/validations/local", service.validateLocalModule)
	mux.HandleFunc("POST /api/v1/marketplace/validations/comparisons", service.compareModule)
	mux.HandleFunc("GET /api/v1/marketplace/validations/comparisons/{id}", service.comparisonEvidence)
	mux.HandleFunc("GET /api/v1/marketplace/validations", service.validationHistory)
	mux.HandleFunc("GET /api/v1/marketplace/validations/{id}", service.validationEvidence)
}

func (s *Service) listEngines(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.validator.Engines(r.Context()))
}

func (s *Service) listModules(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	result, err := s.registry.List(r.Context(), r.URL.Query().Get("provider"), r.URL.Query().Get("q"), limit, offset)
	if err != nil {
		s.writeRegistryError(w, "list modules", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Service) moduleDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := s.registry.Detail(r.Context(), r.PathValue("namespace"), r.PathValue("name"), r.PathValue("provider"), strings.TrimSpace(r.URL.Query().Get("version")))
	if err != nil {
		s.writeRegistryError(w, "module detail", err)
		return
	}
	if detail.Documentation == nil {
		doc := GenerateTerraformDocs(r.Context(), detail)
		detail.Documentation = &doc
	}
	compatibility, prediction := analyzeDeclared(detail.Resources)
	writeJSON(w, http.StatusOK, map[string]any{
		"module": detail, "compatibility": compatibility, "cost": prediction,
	})
}

func (s *Service) moduleDocs(w http.ResponseWriter, r *http.Request) {
	detail, err := s.registry.Detail(r.Context(), r.PathValue("namespace"), r.PathValue("name"), r.PathValue("provider"), strings.TrimSpace(r.URL.Query().Get("version")))
	if err != nil {
		s.writeRegistryError(w, "module documentation", err)
		return
	}
	doc := GenerateTerraformDocs(r.Context(), detail)
	writeJSON(w, http.StatusOK, doc)
}

type customModuleRequest struct {
	RegistryURL string `json:"registry_url"`
}

func (s *Service) resolveCustomModule(w http.ResponseWriter, r *http.Request) {
	var input customModuleRequest
	if err := decodeRequestJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid custom module request: %w", err))
		return
	}
	detail, err := s.registry.ResolveURL(r.Context(), input.RegistryURL)
	if err != nil {
		s.writeRegistryError(w, "resolve custom module", err)
		return
	}
	if detail.Documentation == nil {
		doc := GenerateTerraformDocs(r.Context(), detail)
		detail.Documentation = &doc
	}
	compatibility, prediction := analyzeDeclared(detail.Resources)
	writeJSON(w, http.StatusOK, map[string]any{
		"module": detail, "compatibility": compatibility, "cost": prediction,
		"source": "user_registry_url", "warnings": customModuleWarnings(detail),
	})
}

func customModuleWarnings(detail ModuleDetail) []string {
	if detail.Official {
		return []string{}
	}
	trust := "This publisher is outside Nimbus's curated cloud-vendor allowlist."
	if detail.Verified {
		trust = "Terraform Registry marks this as a partner module, but its publisher is outside Nimbus's curated cloud-vendor allowlist."
	} else {
		trust = "Terraform Registry does not mark this publisher as verified, and it is outside Nimbus's curated cloud-vendor allowlist."
	}
	return []string{
		trust,
		"Only continue if you own or independently trust the module. Module and provider code can access the emulator container's filesystem and network during init or plan.",
	}
}

type validationRequest struct {
	Namespace                string         `json:"namespace,omitempty"`
	Name                     string         `json:"name,omitempty"`
	Provider                 string         `json:"provider,omitempty"`
	Version                  string         `json:"version,omitempty"`
	RegistryURL              string         `json:"registry_url,omitempty"`
	AcknowledgeUntrustedCode bool           `json:"acknowledge_untrusted_code,omitempty"`
	Engine                   string         `json:"engine,omitempty"`
	Variables                map[string]any `json:"variables,omitempty"`
}

func (s *Service) validateModule(w http.ResponseWriter, r *http.Request) {
	var input validationRequest
	if err := decodeRequestJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid validation request: %w", err))
		return
	}
	detail, failure := s.resolveValidationInput(r.Context(), &input)
	if failure != nil {
		s.writeValidationFailure(w, "resolve validation module", failure)
		return
	}
	s.logger.InfoContext(r.Context(), "marketplace module validation started", "module", detail.Address, "version", detail.Version, "engine", input.Engine, "provided_inputs", len(input.Variables))
	report := s.validator.Validate(r.Context(), detail, input.Variables, input.Engine)
	if err := s.saveValidation(r.Context(), report); err != nil {
		s.logger.ErrorContext(r.Context(), "marketplace validation evidence was not persisted", "validation_id", report.ID, "err", err)
		report.Warnings = append(report.Warnings, "Validation completed, but Nimbus could not persist its historical evidence. Download this report now.")
	}
	writeJSON(w, http.StatusOK, map[string]any{"validation": report})
}

type validationFailure struct {
	status   int
	err      error
	payload  map[string]any
	registry bool
}

func (s *Service) resolveValidationInput(ctx context.Context, input *validationRequest) (ModuleDetail, *validationFailure) {
	if input.Variables == nil {
		input.Variables = map[string]any{}
	}
	input.RegistryURL = strings.TrimSpace(input.RegistryURL)
	input.Version = strings.TrimSpace(input.Version)
	input.Engine = strings.ToLower(strings.TrimSpace(input.Engine))
	if input.Engine != "" {
		if _, err := normalizeEngineID(input.Engine); err != nil {
			return ModuleDetail{}, &validationFailure{status: http.StatusBadRequest, err: err}
		}
	}
	if len(input.Variables) > 256 {
		return ModuleDetail{}, &validationFailure{status: http.StatusBadRequest, err: errors.New("a validation may provide at most 256 module inputs")}
	}
	var detail ModuleDetail
	var err error
	if input.RegistryURL != "" {
		detail, err = s.registry.ResolveURL(ctx, input.RegistryURL)
		if err == nil {
			if input.Version != "" && input.Version != detail.Version {
				err = fmt.Errorf("%w: requested version does not match the exact Registry URL", ErrInvalidAddress)
			} else if (input.Namespace != "" && !strings.EqualFold(input.Namespace, detail.Namespace)) ||
				(input.Name != "" && !strings.EqualFold(input.Name, detail.Name)) ||
				(input.Provider != "" && !strings.EqualFold(input.Provider, detail.System)) {
				err = fmt.Errorf("%w: module identity does not match the Registry URL", ErrInvalidAddress)
			}
		}
	} else {
		detail, err = s.registry.Detail(ctx, input.Namespace, input.Name, input.Provider, input.Version)
	}
	if err != nil {
		return ModuleDetail{}, &validationFailure{err: err, registry: true}
	}
	if !detail.Official && !detail.CatalogTrusted && !input.AcknowledgeUntrustedCode {
		return ModuleDetail{}, &validationFailure{status: http.StatusBadRequest, payload: map[string]any{
			"error":          "explicit acknowledgement is required for a module outside Nimbus's curated publisher allowlist",
			"required_field": "acknowledge_untrusted_code",
			"warnings":       customModuleWarnings(detail),
		}}
	}
	known := make(map[string]ModuleInput, len(detail.Inputs))
	missing := []string{}
	for _, moduleInput := range detail.Inputs {
		known[moduleInput.Name] = moduleInput
		if moduleInput.Required {
			if _, provided := input.Variables[moduleInput.Name]; !provided {
				missing = append(missing, moduleInput.Name)
			}
		}
	}
	if len(missing) > 0 {
		return ModuleDetail{}, &validationFailure{status: http.StatusBadRequest, payload: map[string]any{
			"error": "required module inputs are missing", "missing_inputs": missing,
		}}
	}
	for name, value := range input.Variables {
		definition, exists := known[name]
		if !exists {
			return ModuleDetail{}, &validationFailure{status: http.StatusBadRequest, err: fmt.Errorf("unknown module input %q", name)}
		}
		if err := validateInputType(definition, value); err != nil {
			return ModuleDetail{}, &validationFailure{status: http.StatusBadRequest, err: err}
		}
	}
	return detail, nil
}

func (s *Service) writeValidationFailure(w http.ResponseWriter, operation string, failure *validationFailure) {
	if failure.registry {
		s.writeRegistryError(w, operation, failure.err)
		return
	}
	if failure.payload != nil {
		writeJSON(w, failure.status, failure.payload)
		return
	}
	writeError(w, failure.status, failure.err)
}

func (s *Service) validationHistory(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.listValidationHistory(r.Context(), r.URL.Query().Get("module"), limit)
	if err != nil {
		if errors.Is(err, ErrInvalidAddress) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeError(w, http.StatusInternalServerError, errors.New("list validation history failed"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"validations": items})
}

func (s *Service) validationEvidence(w http.ResponseWriter, r *http.Request) {
	report, err := s.getValidation(r.Context(), r.PathValue("id"))
	if err != nil {
		if errors.Is(err, ErrValidationNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, errors.New("get validation evidence failed"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"validation": report})
}

func decodeRequestJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, validationBodyMax))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request must contain one JSON object")
	}
	return nil
}

func validateInputType(input ModuleInput, value any) error {
	typeName := strings.TrimSpace(input.Type)
	switch typeName {
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("module input %q must be a string", input.Name)
		}
	case "bool":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("module input %q must be a boolean", input.Name)
		}
	case "number":
		if _, ok := value.(float64); !ok {
			return fmt.Errorf("module input %q must be a number", input.Name)
		}
	default:
		if strings.HasPrefix(typeName, "list(") || strings.HasPrefix(typeName, "set(") || strings.HasPrefix(typeName, "tuple(") {
			if _, ok := value.([]any); !ok {
				return fmt.Errorf("module input %q must be a JSON array for Terraform type %s", input.Name, typeName)
			}
		}
		if strings.HasPrefix(typeName, "map(") || strings.HasPrefix(typeName, "object(") {
			if _, ok := value.(map[string]any); !ok {
				return fmt.Errorf("module input %q must be a JSON object for Terraform type %s", input.Name, typeName)
			}
		}
	}
	return nil
}

func registryErrorStatus(err error) int {
	switch {
	case errors.Is(err, ErrInvalidAddress):
		return http.StatusBadRequest
	case errors.Is(err, ErrNotOfficial):
		return http.StatusForbidden
	case errors.Is(err, ErrModuleNotFound):
		return http.StatusNotFound
	default:
		return http.StatusBadGateway
	}
}

func (s *Service) writeRegistryError(w http.ResponseWriter, operation string, err error) {
	status := registryErrorStatus(err)
	if status >= 500 {
		s.logger.Warn("marketplace: "+operation, "err", err)
	}
	writeError(w, status, err)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
