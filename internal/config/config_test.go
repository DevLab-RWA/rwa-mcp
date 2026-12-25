package config

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	token = "0x1111111111111111111111111111111111111111"
	safe  = "0x2222222222222222222222222222222222222222"
	node  = "networks: {base: \"https://node.example/VAR\"}\n"
)

func load(t *testing.T, text string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rwa.yaml")
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(text, "VAR", "$"+"{KEY}")), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path, func(name string) (string, bool) {
		if name != "KEY" {
			return "", false
		}
		return " s3cret ", true
	})
}

func project(name, fields string) string {
	return "prepareTransactions:\n  enabled: true\n  projects:\n    - {name: " + name + ", " + fields + "}\n"
}

func TestLoad(t *testing.T) {
	c, err := load(t, node+"watchState: state/watch.db\n"+project("gold", "network: base, token: \""+token+"\", safes: [\""+safe+"\"]"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"base", "8453", " Base "} {
		if id, url, ok := c.Node(name); !ok || id != 8453 || url != "https://node.example/s3cret" {
			t.Errorf("%q: %d %s", name, id, url)
		}
	}
	if _, _, ok := c.Node("ethereum"); ok {
		t.Error("a network without a node was found")
	}
	if !filepath.IsAbs(c.WatchState) || filepath.Base(c.WatchState) != "watch.db" {
		t.Error(c.WatchState)
	}
	if c.Limits != (Limits{30, 5 * time.Minute, 500_000}) || !c.Download() {
		t.Errorf("%+v", c)
	}
	if p := c.Project("gold"); p == nil || p.ChainID != 8453 || p.TokenAddress.Hex() != token || c.Project("silver") != nil || !slices.Equal(c.ProjectNames(), []string{"gold"}) {
		t.Errorf("%+v", p)
	}
	if c, err := load(t, "networks: {Base: \"https://a.b\"}\n"); err != nil || len(c.Nodes) != 1 {
		t.Error(err)
	}
	if c, err := load(t, node+"downloadDisclosures: false\n"); err != nil || c.Download() || c.Prepare.Enabled {
		t.Error(err)
	}
}

func TestMistakes(t *testing.T) {
	fields := "network: base, token: \"" + token + "\", safes: [\"" + safe + "\"]"
	for text, want := range map[string]string{
		"network: {}\n":                                                         "unknown setting network",
		"networks: {moon: \"https://a.b\"}\n":                                   "neither a known name",
		"networks: {base: \"ws://a.b\"}\n":                                      "must start with",
		"networks: {base: \"https://a.b/$" + "{NONE}\"}\n":                      "NONE is not set",
		"networks: {base: \"https://a.b\", 8453: \"https://a.b\"}\n":            "set twice",
		node + "limits: {callsPerMinute: -1}\n":                                 "callsPerMinute",
		node + "limits: {timeout: 1ms}\n":                                       "timeout",
		node + "limits: {timeout: 5}\n":                                         "write a number with a unit",
		"networks: {base: @x}\n":                                                "cannot start any token",
		node + "limits:\n\ttimeout: 5m\n":                                       "instead of tabs",
		node + "limits: {responseBytes: 1}\n":                                   "responseBytes",
		node + "prepareTransactions: {enabled: true}\n":                         "at least one project",
		node + project("Gold Bar", fields):                                      "small letters",
		node + project("gold", strings.Replace(fields, "base", "polygon", 1)):   "no node for the network",
		node + project("gold", strings.Replace(fields, token, "0x12", 1)):       "token",
		node + project("gold", "network: base, token: \""+token+"\""):           "safes needs",
		node + project("gold", fields+", incomeDistributor: \"0x1\""):           "incomeDistributor",
		node + project("gold", fields) + "    - {name: gold, " + fields + "}\n": "used twice",
		node + "---\n" + node:                                                   "one YAML document",
	} {
		if _, err := load(t, text); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v, want %s", text, err, want)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml"), os.LookupEnv); err == nil {
		t.Error("a missing file was read")
	}
}

func TestExample(t *testing.T) {
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("INFURA_API_KEY", "")
	if c, err := Load("../../rwa.example.yaml", os.LookupEnv); err != nil || c.Prepare.Enabled {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../rwa.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The lines that are switched off must work too
	on := regexp.MustCompile("(?m)^#([a-zA-Z]|  )").ReplaceAllString(string(raw), "$1")
	c, err := load(t, strings.ReplaceAll(on, "INFURA_API_KEY", "KEY"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Nodes) != 2 || c.WatchState == "" || c.Project("gold") == nil || !c.Prepare.Enabled {
		t.Errorf("%+v", c)
	}
}
