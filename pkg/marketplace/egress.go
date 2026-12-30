package marketplace

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type EgressEvidence struct {
	Mode       string   `json:"mode"`
	Enforced   bool     `json:"enforced"`
	Policy     string   `json:"policy"`
	Allow      []string `json:"allow"`
	Direct     string   `json:"direct_egress"`
	Capability string   `json:"capability,omitempty"`
}

type egressRule struct {
	host     string
	port     string
	loopback string
}

type ipResolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type egressPolicy struct {
	rules       map[string]egressRule
	localNimbus string
	resolver    ipResolver
}

func buildEgressPolicy(endpoints validationEndpoints, additional, mirror string) (*egressPolicy, EgressEvidence, error) {
	policy := &egressPolicy{rules: map[string]egressRule{}, resolver: net.DefaultResolver}
	evidence := EgressEvidence{Mode: "network-namespace+connect-proxy", Policy: "default-deny", Allow: []string{}, Direct: "denied"}
	if err := policy.addEndpoint(endpoints.Base, true); err != nil {
		return nil, evidence, fmt.Errorf("derive Nimbus endpoint egress rule: %w", err)
	}
	policy.localNimbus = endpoints.Base
	if parsed, err := url.Parse(endpoints.Base); err == nil {
		if address, parseErr := netip.ParseAddr(parsed.Hostname()); parseErr == nil && address.IsLoopback() {
			port := parsed.Port()
			if port == "" {
				port = "80"
			}
			policy.rules[net.JoinHostPort(nimbusProxyAlias, port)] = egressRule{host: nimbusProxyAlias, port: port, loopback: address.String()}
		}
	}
	mirror = strings.TrimSpace(mirror)
	if mirror == "" {
		if err := policy.addRule(RegistryHost, "443"); err != nil {
			return nil, evidence, err
		}
	} else if parsed, err := url.Parse(mirror); err == nil && parsed.Scheme == "file" {
		// Filesystem mirrors are local reads and add no network destination.
	} else if err := policy.addEndpoint(mirror, false); err != nil {
		return nil, evidence, fmt.Errorf("derive provider mirror egress rule: %w", err)
	}
	for _, item := range strings.Split(additional, ",") {
		host := strings.ToLower(strings.TrimSpace(item))
		if host == "" {
			continue
		}
		if err := policy.addRule(host, "443"); err != nil {
			return nil, evidence, fmt.Errorf("invalid NIMBUS_MARKETPLACE_EGRESS_ALLOW entry %q: %w", host, err)
		}
	}
	for _, rule := range policy.rules {
		evidence.Allow = append(evidence.Allow, net.JoinHostPort(rule.host, rule.port))
	}
	sort.Strings(evidence.Allow)
	return policy, evidence, nil
}

func (p *egressPolicy) addEndpoint(raw string, allowLocal bool) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "https" && !(allowLocal && parsed.Scheme == "http")) {
		return errors.New("endpoint must be an absolute HTTPS URL without user information")
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if port == "" {
		port = "443"
		if parsed.Scheme == "http" {
			port = "80"
		}
	}
	if address, err := netip.ParseAddr(host); err == nil {
		if !allowLocal || !address.IsLoopback() {
			return errors.New("IP endpoint destinations are denied except the derived loopback Nimbus endpoint")
		}
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return errors.New("destination port must be between 1 and 65535")
		}
		p.rules[net.JoinHostPort(host, port)] = egressRule{host: host, port: port}
		return nil
	} else if err := validDNSName(host); err != nil {
		return err
	}
	return p.addRule(host, port)
}

func (p *egressPolicy) addRule(host, port string) error {
	if host == nimbusProxyAlias {
		return errors.New("reserved Nimbus proxy alias cannot be configured")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return errors.New("IP literal allow rules are denied")
	}
	if err := validDNSName(host); err != nil {
		return err
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return errors.New("destination port must be between 1 and 65535")
	}
	p.rules[net.JoinHostPort(host, port)] = egressRule{host: host, port: port}
	return nil
}

func validDNSName(host string) error {
	if host == "" || len(host) > 253 || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return errors.New("destination must be a canonical DNS hostname")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return errors.New("destination contains an invalid DNS label")
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return errors.New("destination must contain only lowercase DNS letters, digits, and hyphens")
			}
		}
	}
	return nil
}

func (p *egressPolicy) allowedAddress(ctx context.Context, host, port string) ([]string, error) {
	rule, ok := p.rules[net.JoinHostPort(strings.ToLower(host), port)]
	if !ok {
		return nil, errors.New("destination host/port is not allowed")
	}
	if rule.loopback != "" {
		if rule.host != nimbusProxyAlias {
			return nil, errors.New("unrecognized loopback forwarding rule")
		}
		return []string{net.JoinHostPort(rule.loopback, rule.port)}, nil
	}
	if address, err := netip.ParseAddr(rule.host); err == nil {
		if !address.IsLoopback() || rule.host != p.nimbusHost() {
			return nil, errors.New("IP literal destination is denied")
		}
		return []string{net.JoinHostPort(address.String(), rule.port)}, nil
	}
	resolved, err := p.resolver.LookupIPAddr(ctx, rule.host)
	if err != nil || len(resolved) == 0 {
		return nil, errors.New("allowed destination DNS resolution failed")
	}
	addresses := []string{}
	for _, item := range resolved {
		address, ok := netip.AddrFromSlice(item.IP)
		if !ok || !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsMulticast() {
			if address.IsLoopback() && rule.host == p.nimbusHost() {
				addresses = append(addresses, net.JoinHostPort(address.String(), rule.port))
			}
			continue
		}
		addresses = append(addresses, net.JoinHostPort(address.String(), rule.port))
	}
	if len(addresses) == 0 {
		return nil, errors.New("allowed destination resolved only to denied addresses")
	}
	sort.Strings(addresses)
	return addresses, nil
}

func (p *egressPolicy) nimbusHost() string {
	parsed, _ := url.Parse(p.localNimbus)
	if parsed == nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func (p *egressPolicy) dial(ctx context.Context, host, port string) (net.Conn, error) {
	addresses, err := p.allowedAddress(ctx, host, port)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, address := range addresses {
		conn, err := (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", address)
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("connect validated destination: %w", lastErr)
}

type egressProxy struct {
	policy *egressPolicy
	server *http.Server
}

func newEgressProxy(policy *egressPolicy) *egressProxy {
	proxy := &egressProxy{policy: policy}
	proxy.server = &http.Server{Handler: http.HandlerFunc(proxy.serveHTTP), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute}
	return proxy
}

func (p *egressProxy) serveHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodConnect {
		p.serveConnect(writer, request)
		return
	}
	if request.URL == nil || (request.URL.Scheme != "http" && request.URL.Scheme != "https") || request.URL.Hostname() == "" {
		http.Error(writer, "absolute HTTP(S) destination required", http.StatusBadRequest)
		return
	}
	port := request.URL.Port()
	if port == "" {
		if request.URL.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return p.policy.dial(ctx, request.URL.Hostname(), port)
		},
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := p.policy.dial(ctx, request.URL.Hostname(), port)
			if err != nil {
				return nil, err
			}
			tlsConn := tls.Client(conn, &tls.Config{ServerName: request.URL.Hostname(), MinVersion: tls.VersionTLS12})
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return tlsConn, nil
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	outbound := request.Clone(request.Context())
	outbound.RequestURI = ""
	outbound.Header = request.Header.Clone()
	outbound.Header.Del("Proxy-Authorization")
	outbound.Header.Del("Proxy-Connection")
	response, err := transport.RoundTrip(outbound)
	if err != nil {
		http.Error(writer, "egress denied or destination unavailable", http.StatusForbidden)
		return
	}
	defer response.Body.Close()
	for key, values := range response.Header {
		for _, value := range values {
			writer.Header().Add(key, value)
		}
	}
	writer.WriteHeader(response.StatusCode)
	_, _ = io.Copy(writer, response.Body)
}

func (p *egressProxy) serveConnect(writer http.ResponseWriter, request *http.Request) {
	host, port, err := net.SplitHostPort(request.Host)
	if err != nil || host == "" {
		http.Error(writer, "CONNECT requires host:port", http.StatusBadRequest)
		return
	}
	destination, err := p.policy.dial(request.Context(), strings.ToLower(host), port)
	if err != nil {
		http.Error(writer, "egress denied", http.StatusForbidden)
		return
	}
	hijacker, ok := writer.(http.Hijacker)
	if !ok {
		_ = destination.Close()
		http.Error(writer, "proxy tunnel unavailable", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		_ = destination.Close()
		return
	}
	if buffered.Reader.Buffered() != 0 {
		_ = client.Close()
		_ = destination.Close()
		return
	}
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = client.Close()
		_ = destination.Close()
		return
	}
	var once sync.Once
	closeBoth := func() { _ = client.Close(); _ = destination.Close() }
	go func() { _, _ = io.Copy(destination, client); once.Do(closeBoth) }()
	go func() { _, _ = io.Copy(client, destination); once.Do(closeBoth) }()
}

func proxyEnvironment(proxyURL string) []string {
	values := map[string]string{
		"HTTP_PROXY": proxyURL, "HTTPS_PROXY": proxyURL,
		"http_proxy": proxyURL, "https_proxy": proxyURL,
		"NO_PROXY": "", "no_proxy": "",
		"GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "http.proxy", "GIT_CONFIG_VALUE_0": proxyURL,
		"GIT_CONFIG_KEY_1": "https.proxy", "GIT_CONFIG_VALUE_1": proxyURL,
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	environment := make([]string, 0, len(keys))
	for _, key := range keys {
		environment = append(environment, key+"="+values[key])
	}
	return environment
}

func mergeEnvironment(base, overrides []string) []string {
	values := map[string]string{}
	for _, entry := range append(append([]string{}, base...), overrides...) {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, key+"="+values[key])
	}
	return result
}

func configuredEgressEnvironment(ctx context.Context, endpoints validationEndpoints, runner *Runner) (*egressRun, EgressEvidence, error) {
	policy, evidence, err := buildEgressPolicy(endpoints, os.Getenv("NIMBUS_MARKETPLACE_EGRESS_ALLOW"), os.Getenv("NIMBUS_MARKETPLACE_PROVIDER_MIRROR"))
	if err != nil {
		return nil, evidence, err
	}
	factory := runner.newEgressRun
	if factory == nil {
		factory = newNetworkIsolatedEgressRun
	}
	run, err := factory(ctx, endpoints, policy)
	if err != nil {
		evidence.Capability = err.Error()
		return nil, evidence, err
	}
	if run == nil || run.close == nil {
		evidence.Capability = "egress isolation returned incomplete runtime state"
		return nil, evidence, errors.New(evidence.Capability)
	}
	evidence.Enforced = true
	return run, evidence, nil
}
