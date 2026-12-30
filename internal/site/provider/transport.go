package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/util"
	"github.com/yzgolden86/PivotFlow/internal/version"
)

const maxResponseBytes int64 = 2 << 20

const DirectProxyURL = "direct://"

type ClientFactory struct {
	AllowPrivate bool
	Resolver     *net.Resolver
	Budget       *RequestBudget
}

func (f ClientFactory) New(proxyURL string) (*http.Client, error) {
	resolver := f.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	hops := &proxyHopTracker{}
	proxyFunc := http.ProxyFromEnvironment
	if strings.EqualFold(strings.TrimSpace(proxyURL), DirectProxyURL) {
		proxyFunc = nil
		proxyURL = ""
	}
	if proxyFunc != nil {
		// The selector runs per request and may pick a different proxy for
		// different targets, so recording here is the only way the dialer learns
		// about an env-configured proxy it never saw at construction time.
		proxyFunc = hops.wrap(proxyFunc)
	}
	transport := &http.Transport{Proxy: proxyFunc, ForceAttemptHTTP2: true, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		// A proxy hop is dialled as configured rather than filtered. The
		// private-address rule below exists to stop a site URL from reaching
		// internal services, but when a proxy is configured the transport dials
		// the proxy, not the site — so the rule rejected every localhost proxy
		// (Clash / v2ray on 127.0.0.1, which is exactly what the per-site proxy
		// field is for) with "provider host resolves only to private or unsafe
		// addresses", while protecting nothing: the proxy is what reaches the
		// target. The site URL itself is still checked by ValidateBaseURL.
		if hops.isProxyHop(host) {
			return dialer.DialContext(ctx, network, address)
		}
		ips, err := resolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, fmt.Errorf("resolve provider host: %w", err)
		}
		for _, ip := range ips {
			if !f.AllowPrivate && isPrivateAddress(ip) {
				continue
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		return nil, errors.New("provider host resolves only to private or unsafe addresses")
	}}
	if strings.TrimSpace(proxyURL) != "" {
		parsed, err := url.Parse(proxyURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, errors.New("invalid site proxy url")
		}
		transport.Proxy = http.ProxyURL(parsed)
		hops.remember(parsed.Hostname())
	}
	client := &http.Client{Transport: &userAgentTransport{base: f.Budget.wrap(transport)}, Timeout: 30 * time.Second}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := util.AuthenticatedRedirectPolicy(req, via); err != nil {
			return fmt.Errorf("provider redirect rejected: %w", err)
		}
		if err := ValidateBaseURL(req.URL.String(), f.AllowPrivate); err != nil {
			return err
		}
		return nil
	}
	return client, nil
}

// CheckSiteReachability reports whether the configured site URL returned an
// HTTP response. HTTP status codes such as 401, 403, 404, and 5xx still prove
// that the host is reachable, so platform detection can continue separately.
func (f ClientFactory) CheckSiteReachability(ctx context.Context, baseURL, proxyURL string) error {
	if err := ValidateBaseURL(baseURL, f.AllowPrivate); err != nil {
		return &Error{Code: CodeInvalidResponse, Message: err.Error()}
	}
	client, err := f.New(proxyURL)
	if err != nil {
		return &Error{Code: CodeRequestFailed, Message: err.Error()}
	}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(baseURL), nil)
	if err != nil {
		return &Error{Code: CodeInvalidResponse, Message: "invalid site URL"}
	}
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &Error{Code: CodeSiteUnreachable, Message: "site did not respond before the connection timed out"}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Code: CodeSiteUnreachable, Message: "site did not return an HTTP response"}
	}
	_ = response.Body.Close()
	return nil
}

// userAgentTransport gives every provider request the User-Agent the rest of
// PivotFlow already sends (version checks, channel health tests).
//
// Sending none is not neutral: Cloudflare answers a UA-less request with its
// 403 block page, whose JSON body the caller then reads as a rejected
// credential - a live cun.ai request without a UA returns exactly that, while
// the same request with any UA returns the real 401 and its message. An
// explicitly set header always wins, so a caller that wants to look like
// something else keeps control.
type userAgentTransport struct{ base http.RoundTripper }

func (t *userAgentTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func (t *userAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("User-Agent") == "" {
		clone := req.Clone(req.Context())
		clone.Header.Set("User-Agent", version.OutboundUserAgent())
		req = clone
	}
	return t.base.RoundTrip(req)
}

func ValidateBaseURL(raw string, allowPrivate bool) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("invalid site url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("site url must use http or https")
	}
	if parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return errors.New("site url contains forbidden components")
	}
	hostname := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if !allowPrivate && (hostname == "localhost" || strings.HasSuffix(hostname, ".localhost")) {
		return errors.New("site url points to a private or unsafe address")
	}
	if ip, err := netip.ParseAddr(parsed.Hostname()); err == nil && !allowPrivate && isPrivateAddress(ip) {
		return errors.New("site url points to a private or unsafe address")
	}
	return nil
}

func isPrivateAddress(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || ip.String() == "169.254.169.254"
}

// proxyHopTracker remembers which host names the transport may dial as a proxy
// hop, so DialContext can tell "connecting to the proxy" apart from "connecting
// to the site" — they are the same callback but need opposite handling.
type proxyHopTracker struct{ hosts sync.Map }

func (t *proxyHopTracker) remember(hostname string) {
	if hostname = strings.ToLower(strings.TrimSpace(hostname)); hostname != "" {
		t.hosts.Store(hostname, struct{}{})
	}
}

func (t *proxyHopTracker) isProxyHop(hostname string) bool {
	_, ok := t.hosts.Load(strings.ToLower(hostname))
	return ok
}

func (t *proxyHopTracker) wrap(selectProxy func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		selected, err := selectProxy(req)
		if selected != nil {
			t.remember(selected.Hostname())
		}
		return selected, err
	}
}
