package middleware

import (
	"crypto/rand"
	"net/url"
	"strings"

	"go.laravel.com/vite"
	"go.laravel.com/web"
)

// SecurityHeaders adds the dashboard's security headers to every response
// (docs/architecture.md, "Sicurezza", "Dashboard"): a CSP whose scripts need
// the request's nonce, a same-origin Referrer-Policy, a Permissions-Policy
// that turns off every powerful feature, and HSTS on HTTPS requests.
type SecurityHeaders struct {
	// ViteDevServer lets the page reach Vite's dev server for hot reload (local only).
	ViteDevServer string
}

func (m SecurityHeaders) Handle(r *web.Request, next web.Next) *web.Response {
	nonce := rand.Text()
	res := next(r.WithContext(vite.WithCSPNonce(r.Context(), nonce)))

	connect := "'self'"
	if m.ViteDevServer != "" {
		connect += " " + m.ViteDevServer + " " + strings.Replace(m.ViteDevServer, "http", "ws", 1)
	}
	res.Header.Set("Content-Security-Policy", strings.Join([]string{
		"default-src 'self'",
		"script-src 'nonce-" + nonce + "' 'strict-dynamic'",
		// Vue and the Inertia progress bar set inline styles; scripts stay nonce-only.
		"style-src 'self' 'unsafe-inline'",
		// data: for the two-factor QR code.
		"img-src 'self' data:",
		"connect-src " + connect,
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; "))
	res.Header.Set("Referrer-Policy", "same-origin")
	res.Header.Set("Permissions-Policy", "accelerometer=(), camera=(), display-capture=(), geolocation=(), gyroscope=(), "+
		"magnetometer=(), microphone=(), midi=(), payment=(), publickey-credentials-get=(), usb=(), "+
		"screen-wake-lock=(), xr-spatial-tracking=()")
	if r.IsSecure() {
		res.Header.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	// Pages hold the user's data: never stored, so after a logout the browser's
	// history can't show one from its cache (docs/security-review.md,
	// frontend 1). Responses that set their own, such as the built assets, keep it.
	if res.Header.Get("Cache-Control") == "" {
		res.Header.Set("Cache-Control", "no-store")
	}
	return res
}

// SameOriginReferer drops a Referer header from another site. web.Back and
// the redirect after a failed validation go to the Referer, so without this
// a crafted cross-site Referer could turn them into an open redirect.
type SameOriginReferer struct{}

func (SameOriginReferer) Handle(r *web.Request, next web.Next) *web.Response {
	if referer := r.Header.Get("Referer"); referer != "" {
		u, err := url.Parse(referer)
		if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
			r.Header.Del("Referer")
		}
	}
	return next(r)
}
