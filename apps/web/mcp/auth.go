package mcp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/actions"
	"app/services"
)

// Limits of the endpoint (docs/architecture.md, "Sicurezza dell'endpoint").
var (
	callLimit  = rate.PerMinute(120) // requests per key
	writeLimit = rate.PerMinute(20)  // update_issues calls per key
)

// FailuresPerMinute is how many requests without a valid key an address may
// send; past them it gets 429 without a query.
const FailuresPerMinute = 20

type accessKey struct{}

// Authenticate lets a request through with a valid key only: an unknown,
// expired or revoked key, or none, is the same 401 at the same cost. A
// browser's request (Origin) is 403, and an address past its failures 429,
// before the key is read. The key's access, read again on every request, is
// in the context for the tools (Access).
type Authenticate struct{}

func (Authenticate) Handle(r *web.Request, next web.Next) *web.Response {
	if r.Header.Get("Origin") != "" {
		return failure(http.StatusForbidden, "Browser requests are not accepted: use an MCP client with an API key.")
	}
	ip := r.IP()
	failures, from := services.From(r).APIKeyFailures, network(ip)
	if failures.Exhausted(from, FailuresPerMinute) {
		return failure(http.StatusTooManyRequests, "Too many requests without a valid API key: try again in a minute.").
			WithHeader("Retry-After", "60")
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	access, err := actions.AuthenticateAPIKey(r, strings.TrimSpace(token))
	if errors.Is(err, actions.ErrInvalidAPIKey) {
		failures.Allow(from, FailuresPerMinute)
		// No resource_metadata: Claude Code would look for OAuth and drop the
		// static Authorization header.
		return failure(http.StatusUnauthorized, "Invalid, expired or revoked API key: create one in Ronda, Settings → API keys.").
			WithHeader("WWW-Authenticate", `Bearer error="invalid_token"`)
	}
	if err != nil {
		return web.Fail(err)
	}
	if res := limit(r, fmt.Sprintf("mcp:%d", access.Key.ID), callLimit); res != nil {
		return res
	}
	if err := actions.TouchAPIKey(r, access.Key.ID, ip); err != nil {
		return web.Fail(err)
	}
	return next(r.WithContext(context.WithValue(r.Context(), accessKey{}, &access)))
}

// network is what the failures count per: an IPv4 address, or the /64 of
// an IPv6 one, which a single client holds whole.
func network(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Is4() || addr.Is4In6() {
		return ip
	}
	prefix, _ := addr.Prefix(64)
	return prefix.String()
}

// Access is the key of the request and what it may reach.
func Access(ctx context.Context) *actions.APIAccess {
	a, _ := ctx.Value(accessKey{}).(*actions.APIAccess)
	return a
}

// countCall counts a tool call against the key's limit, as requests are
// (Authenticate): calls are what cost, whatever requests carry them.
func countCall(ctx context.Context, keyID int64) error {
	_, err := rate.Attempt(ctx, fmt.Sprintf("mcp-calls:%d", keyID), callLimit)
	if _, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
		return limitedf("Too many calls with this API key (120 a minute): slow down.")
	}
	return err
}

// limit counts an attempt against a limit: past it, the 429 to answer.
func limit(r *web.Request, key string, l rate.Limit) *web.Response {
	_, err := rate.Attempt(r, key, l)
	if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
		return failure(http.StatusTooManyRequests, "Too many calls with this API key: slow down.").
			WithHeader("Retry-After", strconv.Itoa(retryAfter(tooMany.RetryAfter)))
	}
	if err != nil {
		return web.Fail(err)
	}
	return nil
}

func retryAfter(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

func failure(status int, message string) *web.Response {
	return web.JSON(map[string]string{"error": message}).WithStatus(status)
}
