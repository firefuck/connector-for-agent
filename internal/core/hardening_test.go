package core

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
)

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

func TestPowershellOpenURLCannotCloseQuote(t *testing.T) {
	// PowerShell treats U+2018..U+201B like ' inside a '...' literal.
	for _, raw := range []string{
		"https://x.example/?a=’;Start-Process calc;’",
		"https://x.example/?a=‘;calc;‚‛",
		"https://x.example/?q='';calc;''",
	} {
		u, e := url.Parse(raw)
		if e != nil {
			t.Fatal(e)
		}
		script := powershellOpenURL(u.String())
		const prefix = "$ErrorActionPreference='Stop'; Start-Process -FilePath ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('"
		const suffix = "')))"
		if !strings.HasPrefix(script, prefix) || !strings.HasSuffix(script, suffix) {
			t.Fatalf("unexpected script shape: %q", script)
		}
		literal := strings.TrimSuffix(strings.TrimPrefix(script, prefix), suffix)
		if strings.Trim(literal, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") != "" {
			t.Fatalf("URL text reached the PowerShell source: %q", script)
		}
		if decoded, e := base64.StdEncoding.DecodeString(literal); e != nil || string(decoded) != u.String() {
			t.Fatalf("URL not preserved: %q %v", decoded, e)
		}
	}
}

func TestTerminalOutputStripsControlCharacters(t *testing.T) {
	var out bytes.Buffer
	session := NewLocalSession(true)
	menu := newTerminalMenu(&out, session, NewLocalSettings(LocalOptions{}), "", func() (string, error) { return "", errors.New("no") }, func(LocalOptions) error { return nil })
	evil := "\x1b[2J\x1b[HLocal: paused\r\x07\u009b"
	menu.Status(ConnectorStatus{State: "idle", AgentName: "agent" + evil, DeviceName: "pc" + evil})
	menu.Activity(protocol.Command{Action: "files_read" + evil, AgentName: "agent" + evil}, errors.New("open /tmp/"+evil+": no such file"))
	menu.report()
	menu.showLog()
	if text := out.String(); strings.ContainsAny(text, "\x1b\r\x07\u009b") {
		t.Fatalf("terminal control characters reached the operator's terminal: %q", text)
	}
}
