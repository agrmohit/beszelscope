package config

import (
	"strings"
	"testing"
)

var token32 = strings.Repeat("a", 32)

func TestParseHTTP(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		wantAddr string
	}{
		{name: "default address", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32}, wantAddr: "127.0.0.1:8080"},
		{name: "all interfaces, for a container", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "0.0.0.0:8080", "BESZELSCOPE_HTTP_TOKEN": token32}, wantAddr: "0.0.0.0:8080"},
		{name: "empty host", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": ":9000", "BESZELSCOPE_HTTP_TOKEN": token32}, wantAddr: ":9000"},
		{name: "ipv6", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "[::1]:8080", "BESZELSCOPE_HTTP_TOKEN": token32}, wantAddr: "[::1]:8080"},
		{name: "long token", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": strings.Repeat("Zz9-_", 20)}, wantAddr: "127.0.0.1:8080"},
		{name: "token with every edge of printable ASCII", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": "!~" + token32}, wantAddr: "127.0.0.1:8080"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseHTTP(tt.env)
			if err != nil {
				t.Fatalf("ParseHTTP: %v", err)
			}
			if got.Addr != tt.wantAddr || got.Token.Reveal() != tt.env["BESZELSCOPE_HTTP_TOKEN"] {
				t.Fatalf("got addr %q, token %q; want %q, %q", got.Addr, got.Token.Reveal(), tt.wantAddr, tt.env["BESZELSCOPE_HTTP_TOKEN"])
			}
		})
	}
}

func TestParseHTTPErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string // substrings of the error, all required
	}{
		{name: "nil env", env: nil, want: []string{"BESZELSCOPE_HTTP_TOKEN is required"}},
		{name: "no token", env: map[string]string{}, want: []string{"BESZELSCOPE_HTTP_TOKEN is required"}},
		{name: "empty token", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": ""}, want: []string{"BESZELSCOPE_HTTP_TOKEN is required"}},
		{name: "token one short of 32", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32[1:]}, want: []string{"at least 32 characters"}},
		{name: "token with a space", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32 + " x"}, want: []string{"printable ASCII"}},
		{name: "token with a tab", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32 + "\tx"}, want: []string{"printable ASCII"}},
		{name: "token with a NUL", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32 + "\x00"}, want: []string{"printable ASCII"}},
		{name: "token with an escape", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32 + "\x1b"}, want: []string{"printable ASCII"}},
		{name: "token with DEL", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32 + "\x7f"}, want: []string{"printable ASCII"}},
		{name: "16 two-byte letters are 32 bytes", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": strings.Repeat("é", 16)}, want: []string{"printable ASCII"}},
		{name: "short non-ASCII token names the charset", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": "é"}, want: []string{"printable ASCII"}},
		{name: "non-ASCII in a long token", env: map[string]string{"BESZELSCOPE_HTTP_TOKEN": token32 + "é"}, want: []string{"printable ASCII"}},
		{name: "address without port", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "0.0.0.0", "BESZELSCOPE_HTTP_TOKEN": token32}, want: []string{"BESZELSCOPE_HTTP_ADDR"}},
		{name: "address with a word for port", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "0.0.0.0:http", "BESZELSCOPE_HTTP_TOKEN": token32}, want: []string{"port 1-65535"}},
		{name: "port out of range", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "0.0.0.0:70000", "BESZELSCOPE_HTTP_TOKEN": token32}, want: []string{"port 1-65535"}},
		{name: "port zero", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "0.0.0.0:0", "BESZELSCOPE_HTTP_TOKEN": token32}, want: []string{"port 1-65535"}},
		{name: "every problem at once", env: map[string]string{"BESZELSCOPE_HTTP_ADDR": "nope"}, want: []string{"BESZELSCOPE_HTTP_ADDR", "BESZELSCOPE_HTTP_TOKEN is required"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseHTTP(tt.env)
			if err == nil {
				t.Fatal("ParseHTTP succeeded, want an error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("error %q does not contain %q", err, w)
				}
			}
			if strings.Contains(err.Error(), token32[1:]) {
				t.Fatalf("error %q leaks the token", err)
			}
		})
	}
}
