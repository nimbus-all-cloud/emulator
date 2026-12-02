package fidelity

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

var deniedReplicationPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2002::/16"),
}

func specialPurposeReplicationIP(address net.IP) bool {
	parsed, ok := netip.AddrFromSlice(address)
	if !ok {
		return true
	}
	parsed = parsed.Unmap()
	for _, prefix := range deniedReplicationPrefixes {
		if prefix.Contains(parsed) {
			return true
		}
	}
	return false
}

func privateReplicationIP(address net.IP) bool {
	return address.IsPrivate() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast()
}

func replicationIPAllowed(address net.IP) bool {
	if address == nil {
		return false
	}
	if address.IsLoopback() {
		return true
	}
	if address.IsUnspecified() || address.IsMulticast() || specialPurposeReplicationIP(address) {
		return false
	}
	if privateReplicationIP(address) {
		return os.Getenv("NIMBUS_REPLICATION_ALLOW_PRIVATE") == "1"
	}
	return true
}

func resolveReplicationTarget(ctx context.Context, hostname string) ([]net.IP, error) {
	hostname = strings.TrimSuffix(strings.ToLower(hostname), ".")
	if literal := net.ParseIP(hostname); literal != nil {
		if !replicationIPAllowed(literal) {
			return nil, fmt.Errorf("replication target resolves to a denied address")
		}
		return []net.IP{literal}, nil
	}
	addresses, err := net.DefaultResolver.LookupIP(ctx, "ip", hostname)
	if err != nil {
		return nil, fmt.Errorf("resolve replication target: %w", err)
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("replication target has no IP addresses")
	}
	for _, address := range addresses {
		if !replicationIPAllowed(address) {
			return nil, fmt.Errorf("replication target resolves to a denied address")
		}
	}
	return addresses, nil
}

func safeReplicationTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			addresses, err := resolveReplicationTarget(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, candidate := range addresses {
				connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
				if err == nil {
					return connection, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        20,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
}

func (e *Engine) replicationClient() *http.Client {
	client := &http.Client{Timeout: 20 * time.Second, Transport: safeReplicationTransport()}
	if e.httpClient != nil && e.httpClient.Transport != nil {
		client.Transport = e.httpClient.Transport
		if e.httpClient.Timeout > 0 {
			client.Timeout = e.httpClient.Timeout
		}
	}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func decodeInventory(reader io.Reader) (Inventory, error) {
	limited := &io.LimitedReader{R: reader, N: maxInventoryBytes + 1}
	decoder := json.NewDecoder(limited)
	decoder.DisallowUnknownFields()
	var inventory Inventory
	if err := decoder.Decode(&inventory); err != nil {
		return Inventory{}, fmt.Errorf("decode inventory: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Inventory{}, fmt.Errorf("decode inventory: expected one JSON object")
	}
	if limited.N <= 0 {
		return Inventory{}, fmt.Errorf("inventory exceeds %d bytes", maxInventoryBytes)
	}
	return inventory, nil
}

func (e *Engine) fetchInventory(ctx context.Context, source ReplicationSource) (Inventory, error) {
	safeURL, err := validateReplicationURL(source.URL)
	if err != nil {
		return Inventory{}, err
	}
	parsed, _ := url.Parse(safeURL)
	if _, err := resolveReplicationTarget(ctx, parsed.Hostname()); err != nil {
		return Inventory{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, safeURL, nil)
	if err != nil {
		return Inventory{}, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "nimbus-fidelity/1.0")
	if source.AuthorizationEnv != "" {
		value, ok := os.LookupEnv(source.AuthorizationEnv)
		if !ok || strings.TrimSpace(value) == "" {
			return Inventory{}, fmt.Errorf("replication authorization is not configured")
		}
		request.Header.Set("Authorization", value)
	}
	response, err := e.replicationClient().Do(request)
	if err != nil {
		return Inventory{}, fmt.Errorf("fetch inventory: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Inventory{}, fmt.Errorf("fetch inventory returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxInventoryBytes {
		return Inventory{}, fmt.Errorf("inventory exceeds %d bytes", maxInventoryBytes)
	}
	return decodeInventory(response.Body)
}

func (e *Engine) failedPullRun(ctx context.Context, source ReplicationSource, cause error) (ReplicationRun, error) {
	run, err := e.createReplicationRun(ctx, source, 0)
	if err != nil {
		return ReplicationRun{}, errors.Join(cause, err)
	}
	run.Status = "failed"
	run.addError("", "", cause)
	finished, finishErr := e.finishReplicationRun(ctx, run)
	return finished, errors.Join(cause, finishErr)
}

// PullSource performs an immediate, SSRF-hardened inventory pull. The same
// database lease is used by API-triggered and scheduled work.
func (e *Engine) PullSource(ctx context.Context, sourceID string) (ReplicationRun, error) {
	source, err := e.acquireSource(ctx, sourceID)
	if err != nil {
		return ReplicationRun{}, err
	}
	if source.Mode != "pull" {
		_ = e.releaseSource(ctx, source, "failed", "source mode is not pull", false)
		return ReplicationRun{}, fmt.Errorf("source mode is not pull")
	}
	stopRenewal := e.startSourceLeaseRenewal(source)
	inventory, fetchErr := e.fetchInventory(ctx, source)
	if fetchErr != nil {
		run, runErr := e.failedPullRun(ctx, source, fetchErr)
		stopRenewal()
		releaseErr := e.releaseSource(ctx, source, "failed", fetchErr.Error(), false)
		return run, errors.Join(runErr, releaseErr)
	}
	run, syncErr := e.syncInventory(ctx, source, inventory)
	stopRenewal()
	releaseErr := e.releaseSource(ctx, source, run.Status, errorString(syncErr), syncErr == nil)
	return run, errors.Join(syncErr, releaseErr)
}

func (e *Engine) duePullSources(ctx context.Context) ([]struct{ Workspace, ID string }, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT workspace,id FROM fidelity_replication_sources
		WHERE enabled=1 AND mode='pull' AND next_sync_at<>'' AND next_sync_at<=?
		AND (lease_until='' OR lease_until<?) ORDER BY next_sync_at,workspace,id LIMIT 20`), now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []struct{ Workspace, ID string }{}
	for rows.Next() {
		var item struct{ Workspace, ID string }
		if err := rows.Scan(&item.Workspace, &item.ID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (e *Engine) replicationLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.done:
			return
		case <-ticker.C:
			items, err := e.duePullSources(context.Background())
			if err != nil {
				e.logger.Warn("fidelity: list scheduled replication sources", "err", err)
				continue
			}
			for _, item := range items {
				ctx := workspacectx.With(context.Background(), item.Workspace)
				ctx = workspacectx.WithIdentity(ctx, workspacectx.Identity{Principal: "fidelity-scheduler", Role: "admin", Kind: "system"})
				if _, err := e.PullSource(ctx, item.ID); err != nil && !errors.Is(err, ErrSourceBusy) {
					e.logger.Warn("fidelity: scheduled replication failed", "workspace", item.Workspace, "source", item.ID, "err", err)
				}
			}
		}
	}
}
