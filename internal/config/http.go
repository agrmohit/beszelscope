package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// minHTTPToken is the shortest caller token accepted: the endpoint holds the
// hub token, so a guessable caller token would expose the whole fleet.
const minHTTPToken = 32

// HTTP is the validated configuration of `beszelscope http`.
type HTTP struct {
	Addr  string // host:port to listen on
	Token Secret // the bearer token callers must send
}

// ParseHTTP validates the HTTP settings in env. It reports every problem at once.
func ParseHTTP(env map[string]string) (HTTP, error) {
	addr := env["BESZELSCOPE_HTTP_ADDR"]
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	tok := env["BESZELSCOPE_HTTP_TOKEN"]
	if err := errors.Join(checkAddr(addr), checkHTTPToken(tok)); err != nil {
		return HTTP{}, err
	}
	return HTTP{Addr: addr, Token: Secret(tok)}, nil
}

func checkAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("BESZELSCOPE_HTTP_ADDR=%q: want host:port: %w", addr, err)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("BESZELSCOPE_HTTP_ADDR=%q: want port 1-65535", addr)
	}
	return nil
}

// checkHTTPToken never puts the token in its error.
func checkHTTPToken(tok string) error {
	switch {
	case tok == "":
		return errors.New("BESZELSCOPE_HTTP_TOKEN is required: callers must send it as a bearer token")
	case strings.ContainsFunc(tok, func(r rune) bool { return r < '!' || r > '~' }):
		return errors.New("BESZELSCOPE_HTTP_TOKEN must be printable ASCII with no spaces: it travels in an Authorization header")
	case len(tok) < minHTTPToken: // all ASCII by now, so bytes are characters
		return fmt.Errorf("BESZELSCOPE_HTTP_TOKEN must be at least %d characters, got %d", minHTTPToken, len(tok))
	default:
		return nil
	}
}
