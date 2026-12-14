package feature_test

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.laravel.com/laraveltest"

	"app/mcp"
	"app/tests"
)

// mcpServer is the application of ronda:mcp in a test, with the dashboard's
// client to build its data in the same transaction.
type mcpServer struct {
	*laraveltest.Client
}

func newMCP(t *testing.T) mcpServer {
	return mcpServer{tests.NewMCP(t)}
}

// throughClient sends the SDK client's requests to the test application,
// with a key, as an MCP client would: no Origin, no cookies.
type throughClient struct {
	client *laraveltest.Client
	token  string
}

func (c throughClient) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	r := httptest.NewRequest(req.Method, req.URL.RequestURI(), bytes.NewReader(body))
	r.Header = req.Header.Clone()
	// Present but empty: the test client adds a browser's otherwise.
	for _, h := range []string{"Origin", "Sec-Fetch-Site"} {
		if _, set := r.Header[h]; !set {
			r.Header[h] = nil
		}
	}
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	// The production composition: mcp.Only in front of the application.
	w := httptest.NewRecorder()
	mcp.Only(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := c.client.WithoutRedirects().Do(r)
		maps.Copy(w.Header(), res.Header)
		w.WriteHeader(res.Status)
		io.WriteString(w, res.Body)
	})).ServeHTTP(w, r)
	res := w.Result()
	res.Request = req
	return res, nil
}

// session connects an SDK client with the key token.
func (s mcpServer) session(t *testing.T, token string) *sdk.ClientSession {
	t.Helper()
	transport := &sdk.StreamableClientTransport{
		Endpoint:   "http://mcp.test/mcp",
		HTTPClient: &http.Client{Transport: throughClient{s.Client, token}},
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "v1"}, nil)
	session, err := client.Connect(s.Context(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

// call calls a tool and returns its text, failing the test on a protocol
// error; a tool's own error is text with isError.
func (s mcpServer) call(t *testing.T, session *sdk.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := session.CallTool(s.Context(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return text.String(), res.IsError
}

// post sends a raw JSON-RPC body to the endpoint.
func (s mcpServer) post(token, body string, headers ...string) *http.Response {
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	res, _ := throughClient{client: s.Client}.RoundTrip(r)
	return res
}

func jsonArgs(t *testing.T, s string) map[string]any {
	t.Helper()
	var args map[string]any
	if err := json.Unmarshal([]byte(s), &args); err != nil {
		t.Fatal(err)
	}
	return args
}
