package notify

import (
	"net"
	"net/netip"
	"net/url"
	"strings"

	"github.com/zakotixera/tix-shared/errx"
)

// ValidateWebhookURL guards multi-tenant SaaS notification channels against SSRF
// targeting loopback, private RFC1918/ULA networks, or cloud metadata endpoints
// (169.254.169.254) unless allowPrivate is explicitly enabled (e.g. local self-hosted dev).
func ValidateWebhookURL(rawURL string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return nil, errx.Errorf(errx.CodeInvalidArgument, "notify: invalid endpoint URL %q", rawURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if allowPrivate {
		if scheme != "https" && scheme != "http" {
			return nil, errx.Errorf(errx.CodeInvalidArgument, "notify: unsupported URL scheme %q", u.Scheme)
		}
		return u, nil
	}
	if scheme != "https" {
		return nil, errx.New(errx.CodeInvalidArgument, "notify: webhook URL must use https in SaaS mode")
	}

	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local") {
		return nil, errx.Errorf(errx.CodePermissionDenied, "notify: local/internal webhook host %q is blocked", host)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if isRestrictedAddr(addr) {
			return nil, errx.Errorf(errx.CodePermissionDenied, "notify: private or link-local IP %s is blocked", addr)
		}
		return u, nil
	}

	// Ensure bracketed/zone IP literals via net.ParseIP are also caught.
	if ip := net.ParseIP(host); ip != nil {
		if addr, ok := netip.AddrFromSlice(ip); ok && isRestrictedAddr(addr.Unmap()) {
			return nil, errx.Errorf(errx.CodePermissionDenied, "notify: private or link-local IP %s is blocked", ip)
		}
	}
	return u, nil
}

func isRestrictedAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() ||
		a.IsPrivate() ||
		a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() ||
		a.IsMulticast() ||
		a.IsUnspecified()
}
