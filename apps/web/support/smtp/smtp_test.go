package smtp

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	laravelmail "go.laravel.com/mail"

	"app/support/webhook"
)

// fakeServer is the smallest SMTP server go-mail talks to: no TLS, no auth.
// It records the envelope recipients and the message of each DATA.
type fakeServer struct {
	addr     string
	conns    atomic.Int32
	mu       sync.Mutex
	rcpts    []string
	messages []string
}

func newFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return serveFake(t, ln)
}

// newFakeTLSServer speaks SMTP inside TLS from the first byte (port 465);
// roots trusts its certificate, valid for 127.0.0.1.
func newFakeTLSServer(t *testing.T) (server *fakeServer, roots *x509.CertPool) {
	t.Helper()
	https := httptest.NewTLSServer(http.NotFoundHandler())
	config, cert := https.TLS.Clone(), https.Certificate()
	https.Close()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	roots = x509.NewCertPool()
	roots.AddCert(cert)
	return serveFake(t, ln), roots
}

func serveFake(t *testing.T, ln net.Listener) *fakeServer {
	t.Cleanup(func() { ln.Close() })
	s := &fakeServer{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *fakeServer) serve(conn net.Conn) {
	s.conns.Add(1)
	defer conn.Close()
	r := bufio.NewReader(conn)
	say := func(line string) { io.WriteString(conn, line+"\r\n") }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250-fake")
			say("250 8BITMIME")
		case strings.HasPrefix(cmd, "MAIL FROM"), strings.HasPrefix(cmd, "RSET"), strings.HasPrefix(cmd, "NOOP"):
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO"):
			s.mu.Lock()
			s.rcpts = append(s.rcpts, strings.TrimSpace(line[len("RCPT TO:"):]))
			s.mu.Unlock()
			say("250 ok")
		case cmd == "DATA":
			say("354 go ahead")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			s.mu.Lock()
			s.messages = append(s.messages, data.String())
			s.mu.Unlock()
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}

func transportFor(t *testing.T, s *fakeServer) Transport {
	host, port, _ := net.SplitHostPort(s.addr)
	var p int
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return Transport{Host: host, Port: p, Encryption: None}
}

func TestSendWritesTextAndHTMLWithoutInjectedHeaders(t *testing.T) {
	server := newFakeServer(t)
	email := &laravelmail.Email{
		ID:      "0190f3c2-7d1e-7000-8000-000000000001",
		From:    laravelmail.Address{Name: "Ronda\r\nBcc: evil@example.com", Email: "ronda@example.com"},
		To:      []laravelmail.Address{{Name: "Ada", Email: "ada@example.com"}},
		Subject: "New issue: Boom\r\nBcc: x@y\r\nX-Injected: yes",
		Text:    "Hello <b>text</b>",
		HTML:    "<p>Hello &lt;b&gt;html&lt;/b&gt;</p>",
	}
	if err := transportFor(t, server).Send(context.Background(), email); err != nil {
		t.Fatal(err)
	}

	if len(server.rcpts) != 1 || !strings.Contains(server.rcpts[0], "ada@example.com") {
		t.Fatalf("envelope recipients = %q, want only ada@example.com", server.rcpts)
	}
	msg, err := mail.ReadMessage(strings.NewReader(server.messages[0]))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Bcc", "X-Injected"} {
		if v := msg.Header.Get(name); v != "" {
			t.Errorf("header %s = %q was injected", name, v)
		}
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(subject, "\r\n") || !strings.HasPrefix(subject, "New issue: Boom") {
		t.Errorf("subject = %q", subject)
	}
	if id := msg.Header.Get("Message-Id"); id != "<0190f3c2-7d1e-7000-8000-000000000001@example.com>" {
		t.Errorf("Message-ID = %q", id)
	}

	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type = %q (%v)", msg.Header.Get("Content-Type"), err)
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	var types []string
	for {
		part, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, strings.Split(part.Header.Get("Content-Type"), ";")[0])
	}
	if strings.Join(types, ",") != "text/plain,text/html" {
		t.Errorf("parts = %v, want text/plain then text/html", types)
	}
}

func TestPlaintextOnlyTowardsLocalHosts(t *testing.T) {
	for _, tt := range []struct {
		transport Transport
		ok        bool
	}{
		{Transport{Host: "127.0.0.1", Encryption: None}, true},
		{Transport{Host: "localhost", Encryption: None}, true},
		{Transport{Host: "::1", Encryption: None}, true},
		{Transport{Host: "smtp.example.com", Encryption: None}, false},
		{Transport{Host: "10.0.0.5", Encryption: None}, false},
		{Transport{Host: "smtp.example.com", Encryption: None, AllowPlaintext: true}, true},
		{Transport{Host: "smtp.example.com", Encryption: StartTLS}, true},
		{Transport{Host: "smtp.example.com", Encryption: TLS}, true},
		{Transport{Host: "smtp.example.com", Encryption: "ssl"}, false},
	} {
		if err := tt.transport.Check(); (err == nil) != tt.ok {
			t.Errorf("%+v: Check() = %v, want ok %v", tt.transport, err, tt.ok)
		}
	}
	// Send refuses too, before connecting.
	err := Transport{Host: "smtp.example.com", Encryption: None}.Send(context.Background(), &laravelmail.Email{})
	if err == nil {
		t.Error("Send over plaintext to a remote host succeeded")
	}
}

// The panel's SMTP host is typed by a user: a name that resolves to a private
// address is refused when connecting, before a byte is sent.
func TestPublicOnlyRefusesPrivateAddresses(t *testing.T) {
	server := newFakeServer(t)
	transport := transportFor(t, server)
	transport.Host, transport.Encryption, transport.PublicOnly = "localhost", StartTLS, true
	email := &laravelmail.Email{
		From: laravelmail.Address{Email: "ronda@example.com"}, To: []laravelmail.Address{{Email: "ada@example.com"}},
		Subject: "Hi", Text: "Hi",
	}
	err := transport.Send(context.Background(), email)
	if !errors.Is(err, webhook.ErrForbiddenAddress) {
		t.Fatalf("Send = %v, want ErrForbiddenAddress", err)
	}
	// The message reaches the test mail's flash and last_error: no internal address.
	if msg := err.Error(); strings.Contains(msg, "127.0.0.1") || strings.Contains(msg, "::1") {
		t.Errorf("the error shows the address: %v", err)
	}
	if n := server.conns.Load(); n != 0 {
		t.Errorf("the server got %d connections", n)
	}
}

func TestPublicOnlyRefusesPlaintext(t *testing.T) {
	transport := Transport{Host: "smtp.example.com", Encryption: None, AllowPlaintext: true, PublicOnly: true}
	if err := transport.Check(); err == nil {
		t.Error("Check accepted plaintext for the panel's SMTP")
	}
}

// Implicit TLS from the panel: a custom dialer must still wrap the connection.
func TestPublicOnlyTLSUsesTLS(t *testing.T) {
	server, roots := newFakeTLSServer(t)
	transport := transportFor(t, server)
	transport.Encryption, transport.PublicOnly, transport.Timeout = TLS, true, 3*time.Second
	transport.TLSConfig = &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"}
	transport.control = func(string, string, syscall.RawConn) error { return nil } // loopback, for the test
	email := &laravelmail.Email{
		From: laravelmail.Address{Email: "ronda@example.com"}, To: []laravelmail.Address{{Email: "ada@example.com"}},
		Subject: "Hi", Text: "Hi",
	}
	if err := transport.Send(context.Background(), email); err != nil {
		t.Fatal(err)
	}
	if len(server.messages) != 1 {
		t.Errorf("messages = %d", len(server.messages))
	}
}
