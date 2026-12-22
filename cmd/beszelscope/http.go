package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agrmohit/beszelscope/internal/config"
)

// sessionTimeout closes a session idle this long, so sessions from clients
// that went away do not pile up. A client sending to a closed session gets
// 404 and starts a new one; confide does so.
const sessionTimeout = time.Hour

// httpCmd runs `beszelscope http`: the same tools over MCP Streamable HTTP,
// for clients that cannot start a process. Stdio stays the default.
func httpCmd(ctx context.Context, args []string, env map[string]string, stderr io.Writer, tokens tokenStore) error {
	if len(args) > 0 {
		return fmt.Errorf("http takes no arguments, got %q", args)
	}
	hc, err := config.ParseHTTP(env)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	a, err := newApp(ctx, env, stderr, tokens)
	if err != nil {
		return err
	}
	defer a.flush()
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", hc.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	return serveHTTP(ctx, ln, newHTTPHandler(a.srv, hc.Token, a.log), a.srv, a.log)
}

// newHTTPHandler serves srv at /mcp to callers that send token as a bearer
// token. Every other path is 404.
func newHTTPHandler(srv *mcp.Server, token config.Secret, log *slog.Logger) http.Handler {
	want := []byte(token.Reveal())
	verify := func(ctx context.Context, got string, r *http.Request) (*auth.TokenInfo, error) {
		if subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			log.WarnContext(ctx, "http.auth_failed", slog.String("remote_addr", r.RemoteAddr))
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{}, nil
	}
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Logger: log, SessionTimeout: sessionTimeout})
	mux := http.NewServeMux()
	// The token is static, so it has no expiry for the middleware to check.
	mux.Handle("/mcp", auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})(h))
	return mux
}

// newHTTPServer bounds how long any caller, token or not, can hold a connection.
// A stalled body would otherwise hold even a 401 open. No write timeout:
// responses stream, and Go clears the read deadline once the body is read.
func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second, // headers and body
		IdleTimeout:       2 * time.Minute,  // keep-alive between requests
	}
}

// serveHTTP serves h on ln until ctx is cancelled, then shuts down.
func serveHTTP(ctx context.Context, ln net.Listener, h http.Handler, srv *mcp.Server, log *slog.Logger) error {
	hs := newHTTPServer(h)
	// An open event stream holds Shutdown until its deadline, so close the MCP
	// sessions too, in parallel: Close waits for that session's calls in flight.
	// Shutdown runs this after closing the listener; its deadline bounds the wait.
	hs.RegisterOnShutdown(func() {
		for ss := range srv.Sessions() {
			go func() { _ = ss.Close() }()
		}
	})
	served := make(chan error, 1)
	go func() { served <- hs.Serve(ln) }()
	log.InfoContext(ctx, "http.listening", slog.String("addr", ln.Addr().String()))

	select {
	case err := <-served:
		return fmt.Errorf("http: %w", err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http shutdown: %w", err)
	}
	return nil
}
