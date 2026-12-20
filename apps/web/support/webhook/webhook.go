// Package webhook posts alert webhooks without letting a URL reach the
// server's own network (docs/architecture.md, "Protezione SSRF dei webhook").
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"
	"time"
)

const (
	// Timeout bounds a whole request: connection, TLS, sending and the response.
	Timeout = 5 * time.Second
	// MaxResponse is how much of a response is read.
	MaxResponse = 64 << 10
)

var (
	// ErrForbiddenAddress is a connection to an address webhooks may not reach.
	ErrForbiddenAddress = errors.New("the address is not public")
	// ErrBadURL is a URL a webhook can't use.
	ErrBadURL = errors.New("the URL is not a public https URL")
)

// blocked are the networks a webhook may not reach unless private addresses
// are allowed: this host, private and shared networks (Tailscale's
// 100.64.0.0/10 included), link-local (cloud metadata included), multicast
// and reserved ranges, NAT64, which maps IPv4 addresses into IPv6, and the
// deprecated IPv4-compatible (::/96) and site-local (fec0::/10) ranges.
var blocked = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4",
	"::/96", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, p := range list {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// Public reports whether a webhook may connect to ip.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	// A zoned address is never public, and Prefix.Contains is false for any
	// of them: [::1%25x] would pass every prefix (docs/security-review.md,
	// outbound 1).
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type Client struct {
	// AllowPrivate lets webhooks reach every address (RONDA_WEBHOOK_ALLOW_PRIVATE).
	AllowPrivate bool
	// AllowHTTP lets webhooks use plain http (RONDA_WEBHOOK_ALLOW_HTTP).
	AllowHTTP bool

	http *http.Client
}

// New builds a client. tlsConfig is nil except in tests, to trust a local server.
func New(allowPrivate, allowHTTP bool, tlsConfig *tls.Config) *Client {
	c := &Client{AllowPrivate: allowPrivate, AllowHTTP: allowHTTP}
	dialer := &net.Dialer{Timeout: Timeout, Control: c.control}
	c.http = &http.Client{
		Timeout: Timeout,
		Transport: &http.Transport{
			Proxy:                 nil, // a proxy from the environment would connect for us, unchecked
			DialContext:           dialer.DialContext,
			TLSClientConfig:       tlsConfig,
			TLSHandshakeTimeout:   Timeout,
			ResponseHeaderTimeout: Timeout,
			MaxIdleConns:          4,
			IdleConnTimeout:       30 * time.Second,
			ForceAttemptHTTP2:     true,
		},
		// A redirect could lead anywhere: it is never followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c
}

// control runs for every address the dialer connects to, after DNS, so a
// name that resolves to a private address, now or after a rebinding, is
// refused at connection time.
func (c *Client) control(network, address string, conn syscall.RawConn) error {
	if c.AllowPrivate {
		return nil
	}
	return RefusePrivate(network, address, conn)
}

// RefusePrivate is a net.Dialer Control that refuses every address that isn't
// Public, after DNS: the webhooks' dialer and the SMTP server chosen in
// /admin/mail use it.
func RefusePrivate(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return ErrForbiddenAddress
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !Public(ip) {
		return ErrForbiddenAddress
	}
	return nil
}

// Check validates a webhook URL when a channel is saved: https (or http when
// allowed), a host, no credentials, and no IP literal of a forbidden network.
// The dialer checks again on every connection.
func (c *Client) Check(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" {
		return ErrBadURL
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && c.AllowHTTP) {
		return ErrBadURL
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !c.AllowPrivate && !Public(ip) {
		return ErrForbiddenAddress
	}
	return nil
}

// Post sends body and returns the response status. Errors never contain the
// URL, which may hold a secret token: net/http's errors do, so they are
// unwrapped.
func (c *Client) Post(ctx context.Context, raw string, body []byte, header http.Header) (int, error) {
	if err := c.Check(raw); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return 0, ErrBadURL
	}
	for name, values := range header {
		req.Header[name] = values
	}
	res, err := c.http.Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, MaxResponse))
	return res.StatusCode, nil
}

// Sign is the X-Ronda-Signature of a generic webhook: the unix time t and the
// hex HMAC-SHA256 of "t.body" with the channel's secret.
func Sign(secret string, t int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(t, 10) + "."))
	mac.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", t, hex.EncodeToString(mac.Sum(nil)))
}
