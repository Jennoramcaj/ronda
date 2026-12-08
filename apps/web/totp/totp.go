// Package totp implements RFC 6238 time-based one-time passwords with the
// parameters every authenticator app supports: HMAC-SHA1, 6 digits, 30
// second steps.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	Digits = 6
	Step   = 30 * time.Second
	// Skew is how many steps before and after the current one a code may come from.
	Skew = 1
)

var encoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random 160-bit secret, base32-encoded as authenticator apps expect.
func NewSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b) // never fails: crypto/rand panics instead
	return encoding.EncodeToString(b)
}

// Counter is the time step t falls in.
func Counter(t time.Time) int64 {
	return t.Unix() / int64(Step/time.Second)
}

// Code is the one-time password of key for counter (RFC 4226, section 5.3).
func Code(key []byte, counter int64) string {
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, counter)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", Digits, value%1_000_000)
}

// Verify checks code against secret at time now, accepting the steps
// within Skew. To refuse a code that was already used, it accepts only
// counters after last, the counter of the last accepted code. It returns the
// code's counter, to be stored as the new last.
func Verify(secret, code string, now time.Time, last int64) (int64, bool) {
	key, err := encoding.DecodeString(strings.ToUpper(secret))
	code = strings.ReplaceAll(code, " ", "")
	if err != nil || len(code) != Digits {
		return 0, false
	}
	current := Counter(now)
	for counter := current - Skew; counter <= current+Skew; counter++ {
		if counter <= last {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(Code(key, counter)), []byte(code)) == 1 {
			return counter, true
		}
	}
	return 0, false
}

// URI is the otpauth:// link that authenticator apps read from a QR code.
func URI(secret, issuer, account string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}
