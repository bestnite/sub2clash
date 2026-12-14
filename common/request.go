package common

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"resty.dev/v3"
)

var errBlockedOutboundURL = errors.New("outbound request target is not allowed")

// Request builds the HTTP client used for user-supplied subscription and
// template URLs. The dialer validates the actual IP address at connection time
// so a hostname cannot pass validation and then resolve to an internal address.
func Request(retryTimes int) *resty.Client {
	client := resty.New()
	client.Client().Timeout = 60 * time.Second
	client.
		SetRetryCount(retryTimes).
		SetTransport(newSafeTransport()).
		SetRedirectPolicy(resty.RedirectPolicyFunc(validateRedirectTarget))
	return client
}

func newSafeTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		// Ignore HTTP(S)_PROXY for these requests: an HTTP proxy would receive
		// the target hostname and perform DNS itself, bypassing local IP checks.
		Proxy:                 nil,
		DialContext:           safeDialContext(dialer),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func safeDialContext(dialer *net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid dial address", errBlockedOutboundURL)
		}

		ips, err := resolvePublicIPs(ctx, host)
		if err != nil {
			return nil, err
		}

		var lastErr error
		for _, ip := range ips {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr == nil {
			lastErr = errBlockedOutboundURL
		}
		return nil, lastErr
	}
}

func validateRedirectTarget(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("stopped after 10 redirects")
	}
	return validateOutboundURL(req.Context(), req.URL)
}

func resolvePublicIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if host == "" {
		return nil, fmt.Errorf("%w: missing host", errBlockedOutboundURL)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !isPublicAddr(addr) {
			return nil, fmt.Errorf("%w: %s", errBlockedOutboundURL, addr)
		}
		return []netip.Addr{addr}, nil
	}

	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve outbound host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: %s resolved to no addresses", errBlockedOutboundURL, host)
	}

	public := make([]netip.Addr, 0, len(addrs))
	for _, addr := range addrs {
		addr = addr.Unmap()
		if !isPublicAddr(addr) {
			return nil, fmt.Errorf("%w: %s resolves to %s", errBlockedOutboundURL, host, addr)
		}
		if !containsAddr(public, addr) {
			public = append(public, addr)
		}
	}
	return public, nil
}

func validateOutboundURL(ctx context.Context, u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: missing URL", errBlockedOutboundURL)
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("%w: scheme %q", errBlockedOutboundURL, u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("%w: userinfo is not allowed", errBlockedOutboundURL)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: missing host", errBlockedOutboundURL)
	}
	_, err := resolvePublicIPs(ctx, host)
	return err
}

func isPublicAddr(addr netip.Addr) bool {
	if !addr.IsValid() || !addr.IsGlobalUnicast() {
		return false
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}

	// RFC 6598 shared address space (carrier-grade NAT) is not public.
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	// RFC 2544 benchmarking range is not a valid subscription target.
	benchmark := netip.MustParsePrefix("198.18.0.0/15")
	return !cgnat.Contains(addr) && !benchmark.Contains(addr)
}

func containsAddr(addrs []netip.Addr, target netip.Addr) bool {
	for _, addr := range addrs {
		if addr == target {
			return true
		}
	}
	return false
}
