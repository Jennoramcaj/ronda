package actions

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"app/support/webhook"
)

// The error a delivery keeps, which every member of the organization reads,
// says what went wrong and never which addresses a name resolves to, nor
// whether an internal name exists (docs/security-review.md, outbound 2).
func TestWebhookErrorsAreClasses(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("dial tcp [::1]:443: %w", webhook.ErrForbiddenAddress), "the URL leads to an address that is not public"},
		{&net.DNSError{Err: "no such host", Name: "postgres", IsNotFound: true}, "the host name does not resolve"},
		{&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(203, 0, 113, 5), Port: 443}, Err: errors.New("connection refused")}, "the webhook could not be reached"},
		{context.DeadlineExceeded, "the webhook did not answer in time"},
	} {
		got := webhookError(c.err)
		if got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
		for _, leak := range []string{"::1", "postgres", "203.0.113.5"} {
			if strings.Contains(got, leak) {
				t.Errorf("%q leaks %s", got, leak)
			}
		}
	}
}
