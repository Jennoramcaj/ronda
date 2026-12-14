package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every address a webhook may not reach, as an IP literal and through a name
// that resolves to one (localhost): the literal is refused when the URL is
// checked, the name when the dialer sees the resolved address.
func TestPrivateAddressesAreRefused(t *testing.T) {
	c := New(false, false, nil)
	for _, raw := range []string{
		"https://127.0.0.1/hook",
		"https://10.0.0.1/hook",
		"https://172.16.0.1/hook",
		"https://192.168.1.1/hook",
		"https://169.254.169.254/latest/meta-data/",
		"https://100.100.100.100/hook",
		"https://[::1]/hook",
		"https://[fd00::1]/hook",
		"https://[fd00:ec2::254]/hook",
		"https://[::ffff:127.0.0.1]/hook",
		"https://[64:ff9b::a00:1]/hook",
		"https://0.0.0.0/hook",
		"https://224.0.0.1/hook",
		"https://localhost/hook",
		"https://localhost:8443/hook",
		// A zone in the URL: netip.Prefix.Contains is false for any zoned address
		// (docs/security-review.md, outbound 1).
		"https://[::1%25x]/hook",
		"https://[::1%25lo0]:8443/hook",
		"https://[fe80::1%25eth0]/hook",
		"https://[fd00:ec2::254%25eth0]/hook",
		// IPv4-compatible and site-local, deprecated but still parsed.
		"https://[::127.0.0.1]/hook",
		"https://[fec0::1]/hook",
	} {
		_, err := c.Post(context.Background(), raw, []byte(`{}`), nil)
		if !errors.Is(err, ErrForbiddenAddress) {
			t.Errorf("%s: err = %v, want ErrForbiddenAddress", raw, err)
		}
	}
}

func TestOnlyHTTPSWithoutCredentials(t *testing.T) {
	c := New(false, false, nil)
	for _, raw := range []string{"http://example.com/hook", "ftp://example.com/", "https://user:pass@example.com/", "https:///nohost", "not a url", "//example.com"} {
		if err := c.Check(raw); !errors.Is(err, ErrBadURL) {
			t.Errorf("%s: err = %v, want ErrBadURL", raw, err)
		}
	}
	for _, raw := range []string{"https://hooks.slack.com/services/T0/B0/xyz", "https://8.8.8.8/hook", "https://[2606:4700::1111]/hook"} {
		if err := c.Check(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// With the exceptions on, a local server answers; a redirect, even to an
// allowed address, is returned as it is and never followed.
func TestExceptionsAndRedirects(t *testing.T) {
	var hits []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://169.254.169.254/latest/meta-data/", http.StatusFound)
			return
		}
		w.Write([]byte(strings.Repeat("x", 2*MaxResponse)))
	}))
	defer server.Close()
	tlsConfig := server.Client().Transport.(*http.Transport).TLSClientConfig

	if _, err := New(false, false, tlsConfig).Post(context.Background(), server.URL+"/hook", nil, nil); !errors.Is(err, ErrForbiddenAddress) {
		t.Fatalf("local server without exceptions: %v", err)
	}
	allowed := New(true, false, tlsConfig)
	if status, err := allowed.Post(context.Background(), server.URL+"/hook", nil, nil); err != nil || status != 200 {
		t.Fatalf("with private addresses allowed: %d, %v", status, err)
	}
	if status, err := allowed.Post(context.Background(), server.URL+"/redirect", nil, nil); err != nil || status != http.StatusFound {
		t.Fatalf("redirect: %d, %v", status, err)
	}
	if strings.Join(hits, ",") != "/hook,/redirect" {
		t.Errorf("requests = %v: the redirect was followed", hits)
	}

	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	if _, err := allowed.Post(context.Background(), plain.URL, nil, nil); !errors.Is(err, ErrBadURL) {
		t.Errorf("http without RONDA_WEBHOOK_ALLOW_HTTP: %v", err)
	}
	if status, err := New(true, true, nil).Post(context.Background(), plain.URL, nil, nil); err != nil || status != 200 {
		t.Errorf("http with both exceptions: %d, %v", status, err)
	}
}

func TestErrorsNeverContainTheURL(t *testing.T) {
	_, err := New(true, false, nil).Post(context.Background(), "https://127.0.0.1:1/services/SECRET-TOKEN", nil, nil)
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Errorf("err = %v", err)
	}
}

func TestSignatureVector(t *testing.T) {
	// hmac.new(b"whsec_test", b'1700000000.{"event":"test"}', sha256), computed outside Go.
	want := "t=1700000000,v1=21d2d3606ebbdbf9307ee15e83085df2b83c83dd87cc2e6d2ea6b1cb61afdc3c"
	if got := Sign("whsec_test", 1700000000, []byte(`{"event":"test"}`)); got != want {
		t.Errorf("Sign = %s\nwant %s", got, want)
	}
}
