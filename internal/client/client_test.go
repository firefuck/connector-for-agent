package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"relaydesk/internal/protocol"
	"relaydesk/internal/securefile"
	"runtime"
	"strings"
	"testing"
)

func TestRejectInsecureURL(t *testing.T) {
	if _, e := NewClient("http://example.com", "", false); e == nil {
		t.Fatal("insecure URL accepted")
	}
	if _, e := NewClient("http://10.1.1.1:8787", "", true); e != nil {
		t.Fatal(e)
	}
}

func TestHTTPAllowedOnlyForLoopbackWithoutWireGuardFlag(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:8787", "http://[::1]:8787", "http://localhost:8787"} {
		if _, e := NewClient(u, "", false); e != nil {
			t.Errorf("%s rejected: %v", u, e)
		}
	}
	for _, u := range []string{"http://10.20.0.10:8787", "http://[fd00::1]:8787", "http://127.0.0.1.example.com:8787"} {
		if _, e := NewClient(u, "", false); e == nil {
			t.Errorf("%s accepted without --wireguard-http", u)
		}
	}
}

func TestReadConfigRejectsOversize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversize")
	if e := os.WriteFile(path, []byte(strings.Repeat("x", protocol.MaxControlBodyBytes+1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadConfig(path); e == nil {
		t.Fatal("oversized config accepted")
	}
}

func TestSaveConfigPrivateReplacementAndFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connector.json")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Gateway: "https://example.invalid", Token: "synthetic-token", ID: "pc"}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("credential permissions: %o", info.Mode().Perm())
	}
	restored, err := ReadConfig(path)
	if err != nil || restored != cfg {
		t.Fatalf("read: %+v %v", restored, err)
	}
	directory := filepath.Join(t.TempDir(), "directory")
	os.Mkdir(directory, 0700)
	if err := securefile.WritePrivateFile(directory, []byte("secret")); err == nil {
		t.Fatal("expected rename failure")
	}
	entries, _ := os.ReadDir(filepath.Dir(directory))
	if len(entries) != 1 {
		t.Fatal("temporary credential left behind")
	}
}

func TestPlainHTTPGatewayBypassesProxy(t *testing.T) {
	old := proxyFromEnvironment
	proxyFromEnvironment = func(*http.Request) (*url.URL, error) { return url.Parse("http://proxy.invalid:3128") }
	defer func() { proxyFromEnvironment = old }()
	for _, tc := range []struct {
		gateway   string
		wireguard bool
		proxied   bool
	}{
		{"http://10.20.0.10:8787", true, false},
		{"http://127.0.0.1:8787", false, false},
		{"https://gateway.example", false, true},
	} {
		c, e := NewClient(tc.gateway, "secret", tc.wireguard)
		if e != nil {
			t.Fatal(e)
		}
		transport, ok := c.HTTP.Transport.(*http.Transport)
		if !ok || transport.Proxy == nil {
			t.Fatalf("%s: client uses a transport with environment proxy defaults", tc.gateway)
		}
		proxy, e := transport.Proxy(httptest.NewRequest("POST", tc.gateway+"/poll", nil))
		if e != nil || (proxy != nil) != tc.proxied {
			t.Fatalf("%s: proxy %v, %v; want proxied=%v (bearer token must not cross an HTTP proxy in cleartext)", tc.gateway, proxy, e, tc.proxied)
		}
	}
}

func TestClientRejectsOversizedSuccess(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(bytes.Repeat([]byte(" "), (12<<20)+1)) }))
	defer s.Close()
	c, _ := NewClient(s.URL, "", false)
	if c.Post(context.Background(), "/", map[string]any{}, nil) == nil {
		t.Fatal("oversized response silently truncated")
	}
}

func TestClientRedactsErrorCredentialsAndTerminalControls(t *testing.T) {
	token := protocol.Secret()
	for _, raw := range []bool{false, true} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(403)
			if raw {
				io.WriteString(w, token+" raw proxy response")
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"error": "denied " + token + "\x1b[31m\r\n" + strings.Repeat("x", 4096)})
		}))
		c, _ := NewClient(s.URL, token, false)
		err := c.Post(context.Background(), "/", map[string]any{}, nil)
		s.Close()
		if err == nil || strings.Contains(err.Error(), token) || strings.ContainsAny(err.Error(), "\x1b\r\n") || len(err.Error()) > 1100 {
			t.Fatal("unsafe or unbounded gateway error")
		}
	}
}
