package featuregate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	EnvFlagsmithEnabled      = "NIMBUS_FLAGSMITH_ENABLED"
	EnvFlagsmithServerKey    = "NIMBUS_FLAGSMITH_SERVER_KEY"
	EnvFlagsmithURL          = "NIMBUS_FLAGSMITH_URL"
	EnvFlagsmithPollInterval = "NIMBUS_FLAGSMITH_POLL_INTERVAL"
	EnvFlagsmithTimeout      = "NIMBUS_FLAGSMITH_TIMEOUT"

	DefaultFlagsmithURL          = "https://edge.api.flagsmith.com/api/v1"
	DefaultFlagsmithPollInterval = 30 * time.Second
	DefaultFlagsmithTimeout      = 5 * time.Second
	maxFlagsResponseBytes        = int64(1 << 20)
)

// Config configures optional Flagsmith polling.
type Config struct {
	Enabled      bool
	ServerKey    string
	URL          string
	PollInterval time.Duration
	Timeout      time.Duration
}

// ConfigFromOsEnv reads Flagsmith configuration from the process environment.
func ConfigFromOsEnv() (Config, error) {
	return ConfigFromEnv(os.LookupEnv)
}

// ConfigFromEnv reads and validates Flagsmith configuration. Network
// availability is deliberately not checked during startup.
func ConfigFromEnv(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Enabled:      true,
		URL:          DefaultFlagsmithURL,
		PollInterval: DefaultFlagsmithPollInterval,
		Timeout:      DefaultFlagsmithTimeout,
	}
	if raw, ok := lookup(EnvFlagsmithEnabled); ok {
		enabled, err := parseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("%s: %w", EnvFlagsmithEnabled, err)
		}
		cfg.Enabled = enabled
	}
	if raw, ok := lookup(EnvFlagsmithServerKey); ok {
		cfg.ServerKey = strings.TrimSpace(raw)
	}
	if raw, ok := lookup(EnvFlagsmithURL); ok && strings.TrimSpace(raw) != "" {
		cfg.URL = strings.TrimSpace(raw)
	}
	var err error
	if raw, ok := lookup(EnvFlagsmithPollInterval); ok {
		cfg.PollInterval, err = positiveDuration(EnvFlagsmithPollInterval, raw)
		if err != nil {
			return Config{}, err
		}
	}
	if raw, ok := lookup(EnvFlagsmithTimeout); ok {
		cfg.Timeout, err = positiveDuration(EnvFlagsmithTimeout, raw)
		if err != nil {
			return Config{}, err
		}
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func positiveDuration(name, raw string) (time.Duration, error) {
	duration, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("%s: must be a positive duration", name)
	}
	return duration, nil
}

func (c Config) validate() error {
	if !c.Enabled {
		return nil
	}
	if c.PollInterval <= 0 {
		return fmt.Errorf("%s: must be a positive duration", EnvFlagsmithPollInterval)
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("%s: must be a positive duration", EnvFlagsmithTimeout)
	}
	_, err := flagsmithEndpoint(c.URL)
	return err
}

func flagsmithEndpoint(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%s: must be a valid HTTP(S) base URL", EnvFlagsmithURL)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("%s: query and fragment are not supported", EnvFlagsmithURL)
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	if !strings.HasSuffix(basePath, "/api/v1") {
		basePath += "/api/v1"
	}
	parsed.Path = basePath + "/flags/"
	parsed.RawPath = ""
	return parsed.String(), nil
}

// FlagsmithGate caches known Flagsmith values and retains its fallback until
// the first valid response. Its request path never performs network I/O.
type FlagsmithGate struct {
	cfg      Config
	endpoint string
	client   *http.Client
	logger   *slog.Logger

	valuesMu sync.RWMutex
	values   map[Key]bool

	lifecycleMu sync.Mutex
	started     bool
	closed      bool
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

// NewFlagsmithGate constructs a gate from an immutable environment fallback.
// Enabled configuration is validated by ConfigFromEnv and again by Start.
func NewFlagsmithGate(cfg Config, fallback Set, logger *slog.Logger) *FlagsmithGate {
	if cfg.URL == "" {
		cfg.URL = DefaultFlagsmithURL
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = DefaultFlagsmithPollInterval
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultFlagsmithTimeout
	}
	endpoint, _ := flagsmithEndpoint(cfg.URL)
	values := make(map[Key]bool, len(fallback.values))
	for key, enabled := range fallback.values {
		values[key] = enabled
	}
	return &FlagsmithGate{
		cfg:      cfg,
		endpoint: endpoint,
		client:   &http.Client{Timeout: cfg.Timeout},
		logger:   logger,
		values:   values,
	}
}

// Start launches one immediate poll followed by non-overlapping timed polls.
func (g *FlagsmithGate) Start(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("featuregate: nil context")
	}
	if err := g.cfg.validate(); err != nil {
		return err
	}
	if !g.cfg.Enabled || strings.TrimSpace(g.cfg.ServerKey) == "" {
		return nil
	}
	g.lifecycleMu.Lock()
	defer g.lifecycleMu.Unlock()
	if g.closed {
		return fmt.Errorf("featuregate: cannot start a closed Flagsmith gate")
	}
	if g.started {
		return nil
	}
	pollCtx, cancel := context.WithCancel(ctx)
	g.cancel = cancel
	g.started = true
	g.wg.Add(1)
	go g.poll(pollCtx)
	return nil
}

func (g *FlagsmithGate) poll(ctx context.Context) {
	defer g.wg.Done()
	g.refreshAndLog(ctx)
	timer := time.NewTimer(g.cfg.PollInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			g.refreshAndLog(ctx)
			timer.Reset(g.cfg.PollInterval)
		}
	}
}

func (g *FlagsmithGate) refreshAndLog(ctx context.Context) {
	if err := g.refresh(ctx); err != nil && g.logger != nil && ctx.Err() == nil {
		g.logger.Warn("flagsmith feature poll failed; retaining last known good value", "err", err)
	}
}

// Close cancels polling and waits for any in-flight request. It is idempotent.
func (g *FlagsmithGate) Close() error {
	g.lifecycleMu.Lock()
	g.closed = true
	cancel := g.cancel
	g.lifecycleMu.Unlock()
	if cancel != nil {
		cancel()
	}
	g.wg.Wait()
	return nil
}

// Enabled returns the current cached value. Unknown keys always return false.
func (g *FlagsmithGate) Enabled(key Key) bool {
	g.valuesMu.RLock()
	enabled, known := g.values[key]
	g.valuesMu.RUnlock()
	return known && enabled
}

type flagsmithFlag struct {
	Feature struct {
		Name string `json:"name"`
	} `json:"feature"`
	Enabled bool `json:"enabled"`
}

func (g *FlagsmithGate) refresh(ctx context.Context) error {
	requestCtx, cancel := context.WithTimeout(ctx, g.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, g.endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Environment-Key", g.cfg.ServerKey)
	req.Header.Set("Accept", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("flagsmith: GET flags: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFlagsResponseBytes+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > maxFlagsResponseBytes {
		return fmt.Errorf("flagsmith: flags response exceeds %d bytes", maxFlagsResponseBytes)
	}
	var flags []flagsmithFlag
	if err := json.Unmarshal(body, &flags); err != nil {
		return fmt.Errorf("flagsmith: decode flags response: %w", err)
	}
	if flags == nil {
		return fmt.Errorf("flagsmith: decode flags response: expected an array")
	}
	g.valuesMu.Lock()
	next := make(map[Key]bool, len(g.values))
	for key, enabled := range g.values {
		next[key] = enabled
	}
	for _, flag := range flags {
		key := Key(flag.Feature.Name)
		if _, known := definitions[key]; known {
			next[key] = flag.Enabled
		}
	}
	g.values = next
	g.valuesMu.Unlock()
	return nil
}
