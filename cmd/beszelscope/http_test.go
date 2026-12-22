package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agrmohit/beszelscope/internal/config"
)

var callerToken = config.Secret(strings.Repeat("c", 40))

// echoServer is an MCP server with one tool, standing in for the real tools:
// these tests cover the transport and auth, not the tools.
func echoServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	type in struct {
		Text string `json:"text"`
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "echo"}, func(_ context.Context, _ *mcp.CallToolRequest, i in) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: i.Text}}}, nil, nil
	})
	return srv
}

const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

// TestHTTPAuth: only a request with exactly the caller token reaches MCP.
func TestHTTPAuth(t *testing.T) {
	ts := httptest.NewServer(newHTTPHandler(echoServer(), callerToken, slog.New(slog.DiscardHandler)))
	defer ts.Close()
	tok := callerToken.Reveal()
	tests := []struct {
		name   string
		path   string
		header string // Authorization; "" sends none
		want   int
	}{
		{name: "right token", path: "/mcp", header: "Bearer " + tok, want: http.StatusOK},
		{name: "scheme in lower case", path: "/mcp", header: "bearer " + tok, want: http.StatusOK},
		{name: "no header", path: "/mcp", want: http.StatusUnauthorized},
		{name: "wrong token, same length", path: "/mcp", header: "Bearer " + strings.Repeat("d", len(tok)), want: http.StatusUnauthorized},
		{name: "right token with a suffix", path: "/mcp", header: "Bearer " + tok + "x", want: http.StatusUnauthorized},
		{name: "right token cut short", path: "/mcp", header: "Bearer " + tok[:len(tok)-1], want: http.StatusUnauthorized},
		{name: "empty bearer", path: "/mcp", header: "Bearer ", want: http.StatusUnauthorized},
		{name: "basic scheme", path: "/mcp", header: "Basic " + tok, want: http.StatusUnauthorized},
		{name: "token alone", path: "/mcp", header: tok, want: http.StatusUnauthorized},
		{name: "other path", path: "/", header: "Bearer " + tok, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+tt.path, strings.NewReader(initBody))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("status %d, want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

// bearer adds the caller token to every request, as confide does.
type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, fmt.Errorf("round trip: %w", err)
	}
	return resp, nil
}

func connectHTTP(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: url, HTTPClient: &http.Client{Transport: bearer{callerToken.Reveal()}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return cs
}

// TestHTTPCallsTools: a client with the token can list and call tools.
func TestHTTPCallsTools(t *testing.T) {
	ts := httptest.NewServer(newHTTPHandler(echoServer(), callerToken, slog.New(slog.DiscardHandler)))
	defer ts.Close()
	cs := connectHTTP(t, ts.URL+"/mcp")
	defer func() { _ = cs.Close() }()

	for _, text := range []string{"hello", "", "two words"} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": text}})
		if err != nil {
			t.Fatalf("CallTool(%q): %v", text, err)
		}
		if got := res.Content[0].(*mcp.TextContent).Text; got != text {
			t.Fatalf("echo %q = %q", text, got)
		}
	}
}

// TestRunHTTP: `beszelscope http` serves the real tools until ctx is cancelled.
func TestRunHTTP(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // free the port for run; another process taking it in between fails the test loudly
	environ := []string{
		"BESZELSCOPE_URL=" + fakeHub(t, http.StatusOK), "BESZELSCOPE_ALLOW_INSECURE_HTTP=1",
		"BESZELSCOPE_TOKEN=" + makeToken(t, time.Now().Add(365*24*time.Hour)),
		"BESZELSCOPE_HTTP_ADDR=" + addr, "BESZELSCOPE_HTTP_TOKEN=" + callerToken.Reveal(),
	}
	errR, errW := io.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"http"}, environ, strings.NewReader(""), io.Discard, errW, nil)
		_ = errW.Close()
	}()
	// Wait for the listening log line, and keep draining stderr after it.
	listening := make(chan struct{})
	go func() {
		var once sync.Once
		sc := bufio.NewScanner(errR)
		for sc.Scan() {
			if strings.Contains(sc.Text(), `"msg":"http.listening"`) {
				once.Do(func() { close(listening) })
			}
		}
	}()
	select {
	case <-listening:
	case err := <-done:
		t.Fatalf("run returned before listening: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no http.listening log within 10 s")
	}

	cs := connectHTTP(t, "http://"+addr+"/mcp")
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"fleet_status", "metric_history", "system_detail"}) {
		t.Fatalf("tools = %q", names)
	}
	_ = cs.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
}

// TestServeHTTPStops: cancelling ctx stops the server promptly even while a
// client holds a session and its event stream open.
func TestHTTPServerTimeouts(t *testing.T) {
	hs := newHTTPServer(http.NotFoundHandler())
	tests := []struct {
		name    string
		got     time.Duration
		bounded bool // false: must stay 0, for streaming
	}{
		{name: "headers", got: hs.ReadHeaderTimeout, bounded: true},
		{name: "headers and body", got: hs.ReadTimeout, bounded: true},
		{name: "idle keep-alive", got: hs.IdleTimeout, bounded: true},
		{name: "response", got: hs.WriteTimeout, bounded: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if (tt.got > 0) != tt.bounded {
				t.Fatalf("timeout %v; want bounded=%v", tt.got, tt.bounded)
			}
		})
	}
}

// TestHTTPStalledBodyIsCut proves a caller without the token cannot hold a
// connection by never sending the body it announced.
func TestHTTPStalledBodyIsCut(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := newHTTPServer(newHTTPHandler(echoServer(), callerToken, slog.New(slog.DiscardHandler)))
	hs.ReadTimeout = 200 * time.Millisecond // the real 30 s would make the test slow
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { _ = hs.Close() })

	conn, err := new(net.Dialer).DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "POST /mcp HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	// The guard deadline only fails the test; the server must close first.
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(conn)
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		t.Fatal("server held the stalled connection open for 10 s")
	}
}

// TestServeHTTPClosesSessionsInParallel: one session's slow call in flight
// must not keep shutdown from closing another, idle session.
func TestServeHTTPClosesSessionsInParallel(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := echoServer()
	started, release := make(chan struct{}), make(chan struct{})
	mcp.AddTool(srv, &mcp.Tool{Name: "block"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		close(started)
		<-release
		return &mcp.CallToolResult{}, nil, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveHTTP(ctx, ln, newHTTPHandler(srv, callerToken, slog.New(slog.DiscardHandler)), srv, slog.New(slog.DiscardHandler))
	}()
	url := "http://" + ln.Addr().String() + "/mcp"

	busy := connectHTTP(t, url) // first, so a one-at-a-time close reaches it first
	defer func() { _ = busy.Close() }()
	go func() { _, _ = busy.CallTool(t.Context(), &mcp.CallToolParams{Name: "block"}) }()
	<-started
	idle := connectHTTP(t, url)
	defer func() { _ = idle.Close() }()
	var idleOnServer *mcp.ServerSession
	for ss := range srv.Sessions() {
		if ss.ID() == idle.ID() {
			idleOnServer = ss
		}
	}
	if idleOnServer == nil {
		t.Fatal("the idle session is not on the server")
	}

	cancel()
	idleClosed := make(chan struct{})
	go func() { _ = idleOnServer.Wait(); close(idleClosed) }()
	select {
	case <-idleClosed:
	case <-time.After(3 * time.Second): // a guard only; the close should be immediate
		t.Error("the idle session stayed open while another session's call was in flight")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("serveHTTP: %v", err)
	}
}

func TestServeHTTPStops(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := echoServer()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveHTTP(ctx, ln, newHTTPHandler(srv, callerToken, slog.New(slog.DiscardHandler)), srv, slog.New(slog.DiscardHandler))
	}()

	cs := connectHTTP(t, "http://"+ln.Addr().String()+"/mcp")
	defer func() { _ = cs.Close() }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveHTTP: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serveHTTP did not stop within 10 s of cancel")
	}
}
