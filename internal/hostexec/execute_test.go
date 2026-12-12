package hostexec

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"relaydesk/internal/protocol"
	"strings"
	"testing"
	"time"
)

func TestTimeoutKillsProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	Execute(ctx, protocol.Command{Action: "system_exec", Args: map[string]any{"command": "sleep 30"}})
	if time.Since(start) > 3*time.Second {
		t.Fatal("subprocess failed to stop")
	}
}

func TestRegularFileAndBoundedDirectoryOperations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	write := protocol.Command{Action: "files_write", Args: map[string]any{"path": path, "base64": "aGVsbG8="}}
	if _, err := Execute(context.Background(), write); err != nil {
		t.Fatal(err)
	}
	if _, err := Execute(context.Background(), write); err == nil {
		t.Fatal("overwrite without permission")
	}
	write.Args["overwrite"] = true
	write.Args["base64"] = "eA=="
	if _, err := Execute(context.Background(), write); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "x" {
		t.Fatal("overwrite did not truncate")
	}
	for _, action := range []string{"files_read", "files_write"} {
		if _, err := Execute(context.Background(), protocol.Command{Action: action, Args: map[string]any{"path": dir, "base64": "", "overwrite": true}}); err == nil {
			t.Fatal("directory accepted as file")
		}
	}
	for i := 0; i < 2005; i++ {
		name, _ := json.Marshal(i)
		if err := os.WriteFile(filepath.Join(dir, string(name)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := Execute(context.Background(), protocol.Command{Action: "files_list", Args: map[string]any{"path": dir}})
	if err != nil || len(result.([]map[string]any)) != 2000 {
		t.Fatalf("bounded list: %v", err)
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
