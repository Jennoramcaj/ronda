package totp

import (
	"encoding/base32"
	"testing"
	"time"
)

// RFC 6238, appendix B, SHA1 rows, truncated to 6 digits as authenticator apps do.
func TestRFC6238Vectors(t *testing.T) {
	key := []byte("12345678901234567890")
	for _, tc := range []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		if got := Code(key, Counter(time.Unix(tc.unix, 0))); got != tc.want {
			t.Errorf("Code at %d = %s, want %s", tc.unix, got, tc.want)
		}
	}
}

func secretOf(key string) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte(key))
}

func TestVerifyAcceptsOneStepEitherSide(t *testing.T) {
	key := "12345678901234567890"
	secret := secretOf(key)
	now := time.Unix(1111111111, 0)
	current := Counter(now)

	for _, tc := range []struct {
		counter int64
		ok      bool
	}{
		{current - 2, false},
		{current - 1, true},
		{current, true},
		{current + 1, true},
		{current + 2, false},
	} {
		counter, ok := Verify(secret, Code([]byte(key), tc.counter), now, 0)
		if ok != tc.ok || (ok && counter != tc.counter) {
			t.Errorf("step %+d: Verify = %d, %v; want ok=%v", tc.counter-current, counter, ok, tc.ok)
		}
	}
}

func TestVerifyRefusesAReusedCode(t *testing.T) {
	key := "12345678901234567890"
	secret := secretOf(key)
	now := time.Unix(1111111111, 0)
	code := Code([]byte(key), Counter(now))

	counter, ok := Verify(secret, code, now, 0)
	if !ok {
		t.Fatal("the current code was refused")
	}
	if _, ok := Verify(secret, code, now, counter); ok {
		t.Error("the same code was accepted twice")
	}
	if _, ok := Verify(secret, Code([]byte(key), counter-1), now, counter); ok {
		t.Error("a code older than the last used one was accepted")
	}
	if _, ok := Verify(secret, Code([]byte(key), counter+1), now.Add(Step), counter); !ok {
		t.Error("the next code was refused")
	}
}

func TestVerifyRefusesMalformedInput(t *testing.T) {
	secret := NewSecret()
	for _, code := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := Verify(secret, code, time.Now(), 0); ok {
			t.Errorf("Verify(%q) = ok", code)
		}
	}
	if _, ok := Verify("not base32!", "123456", time.Now(), 0); ok {
		t.Error("a malformed secret verified")
	}
}

func TestNewSecretsAreRandom(t *testing.T) {
	a, b := NewSecret(), NewSecret()
	if a == b || len(a) != 32 {
		t.Errorf("NewSecret = %q, %q", a, b)
	}
}
