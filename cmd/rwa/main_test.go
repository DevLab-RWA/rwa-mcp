package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArguments(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, dir)
	}
	t.Setenv("INFURA_API_KEY", "")
	broken := filepath.Join(dir, "broken.yaml")
	if err := os.WriteFile(broken, []byte("networks: {moon: x}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args, token string
		code        int
		want        string
	}{
		{"", "", 2, "Usage"},
		{"help", "", 0, "Usage"},
		{"version", "", 0, "rwa-inspect"},
		{"sign", "", 2, "unknown command"},
		{"inspect --help", "", 0, "rwa inspect"},
		{"setup --help", "", 0, "setup"},
		{"disclosure --help", "", 0, "rwa disclosure"},
		{"watch --help", "", 0, "rwa watch"},
		{"mcp --help", "", 0, "RWA_MCP_TOKEN"},
		{"mcp --rpc x", "", 2, "not defined"},
		{"mcp x", "", 2, "unexpected argument"},
		{"mcp --transport ws", "", 2, "stdio or http"},
		{"mcp --listen :1", "", 2, "--transport http"},
		{"mcp --transport http", "", 2, "RWA_MCP_TOKEN"},
		{"mcp --transport http", "short", 2, "at least 32"},
		{"mcp --config " + broken, "", 1, "moon"},
		{"mcp --config " + dir + "/none.yaml", "", 1, "none.yaml"},
	} {
		t.Setenv(tokenVariable, c.token)
		var out bytes.Buffer
		if code := run(t.Context(), strings.Fields(c.args), strings.NewReader(""), &out, &out); code != c.code || !strings.Contains(out.String(), c.want) {
			t.Errorf("%q: exit %d, %s", c.args, code, &out)
		}
	}
}

func TestHTTPStops(t *testing.T) {
	t.Setenv("INFURA_API_KEY", "")
	t.Setenv(tokenVariable, strings.Repeat("k", 32))
	for listen, warn := range map[string]bool{"127.0.0.1:0": false, ":0": true} {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		var out bytes.Buffer
		code := run(ctx, []string{"mcp", "--transport", "http", "--listen", listen}, strings.NewReader(""), &out, &out)
		cancel()
		if code != 0 || !strings.Contains(out.String(), "/mcp") || strings.Contains(out.String(), "not encrypted") != warn || strings.Contains(out.String(), "kkkk") {
			t.Errorf("%s: exit %d, %s", listen, code, &out)
		}
	}
}
