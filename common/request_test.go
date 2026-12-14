package common

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"testing"
)

func TestValidateOutboundURLBlocksUnsafeTargets(t *testing.T) {
	tests := []string{
		"file:///etc/passwd",
		"ftp://example.com/sub",
		"http://user:pass@example.com/sub",
		"http://127.0.0.1/sub",
		"http://localhost/sub",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1/sub",
		"http://172.16.0.1/sub",
		"http://192.168.1.1/sub",
		"http://100.64.0.1/sub",
		"http://198.18.0.1/sub",
		"http://[::1]/sub",
		"http://[fc00::1]/sub",
		"http://[fe80::1]/sub",
		"http://[::ffff:127.0.0.1]/sub",
	}

	for _, rawURL := range tests {
		t.Run(rawURL, func(t *testing.T) {
			u, err := url.Parse(rawURL)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if err := validateOutboundURL(context.Background(), u); !errors.Is(err, errBlockedOutboundURL) {
				t.Fatalf("expected blocked URL, got %v", err)
			}
		})
	}
}

func TestValidateOutboundURLAllowsPublicTargets(t *testing.T) {
	for _, rawURL := range []string{
		"http://8.8.8.8/sub",
		"https://1.1.1.1/sub",
	} {
		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse URL: %v", err)
		}
		if err := validateOutboundURL(context.Background(), u); err != nil {
			t.Fatalf("expected %s to be allowed: %v", rawURL, err)
		}
	}
}

func TestValidateOutboundURLAllowsPublicHostname(t *testing.T) {
	u, err := url.Parse("https://example.com/sub")
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if err := validateOutboundURL(context.Background(), u); err != nil {
		t.Fatalf("expected public hostname to be allowed: %v", err)
	}
}

func TestRequestBlocksLoopbackSubscription(t *testing.T) {
	client := Request(0)
	defer client.Close()

	resp, err := client.R().Get("http://127.0.0.1/sub")
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected loopback request to be blocked")
	}
	if !errors.Is(err, errBlockedOutboundURL) {
		t.Fatalf("expected blocked outbound URL error, got %v", err)
	}
}

func TestValidateRedirectTargetBlocksNonPublicURL(t *testing.T) {
	for _, target := range []string{
		"http://127.0.0.1/latest/meta-data",
		"http://[::ffff:127.0.0.1]/latest/meta-data",
	} {
		redirectReq, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("create redirect request: %v", err)
		}
		if err := validateRedirectTarget(redirectReq, nil); !errors.Is(err, errBlockedOutboundURL) {
			t.Fatalf("expected redirect to %s to be blocked, got %v", target, err)
		}
	}
}

func TestRequestBlocksIPv4MappedLoopback(t *testing.T) {
	client := Request(0)
	defer client.Close()

	resp, err := client.R().Get("http://[::ffff:127.0.0.1]/sub")
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected mapped loopback request to be blocked")
	}
	if !errors.Is(err, errBlockedOutboundURL) {
		t.Fatalf("expected blocked outbound URL error, got %v", err)
	}
}

func TestSafeDialContextRejectsNonPublicAddress(t *testing.T) {
	dial := safeDialContext(&net.Dialer{})
	conn, err := dial(context.Background(), "tcp", "127.0.0.1:80")
	if err == nil {
		conn.Close()
		t.Fatal("expected loopback dial to be blocked")
	}
	if !errors.Is(err, errBlockedOutboundURL) {
		t.Fatalf("expected blocked outbound URL error, got %v", err)
	}
}
