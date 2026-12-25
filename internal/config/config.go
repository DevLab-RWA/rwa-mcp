// Package config reads the settings of rwa mcp
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/devlab-rwa/rwa-disclosure/pkg/disclosure"
	"github.com/devlab-rwa/rwa-mcp/internal/cli/inspect"
	"github.com/ethereum/go-ethereum/common"
	"go.yaml.in/yaml/v3"
)

// Config is the settings file
type Config struct {
	Networks            map[string]string `yaml:"networks"`
	WatchState          string            `yaml:"watchState"`
	DownloadDisclosures *bool             `yaml:"downloadDisclosures"`
	Limits              Limits            `yaml:"limits"`
	Prepare             Prepare           `yaml:"prepareTransactions"`

	// Nodes are the RPC endpoints by chain ID
	Nodes map[uint64]string `yaml:"-"`
}

// Limits protect the node and the client
type Limits struct {
	CallsPerMinute int           `yaml:"callsPerMinute"`
	Timeout        time.Duration `yaml:"timeout"`
	ResponseBytes  int           `yaml:"responseBytes"`
}

// Prepare turns prepare_transaction on for the listed projects
type Prepare struct {
	Enabled  bool      `yaml:"enabled"`
	Projects []Project `yaml:"projects"`
}

// Project is a rwa-platform-evm project with the Safes that hold its roles
type Project struct {
	Name              string   `yaml:"name"`
	Network           string   `yaml:"network"`
	Token             string   `yaml:"token"`
	Safes             []string `yaml:"safes"`
	IncomeDistributor string   `yaml:"incomeDistributor"`

	ChainID       uint64           `yaml:"-"`
	TokenAddress  common.Address   `yaml:"-"`
	SafeAddresses []common.Address `yaml:"-"`
	Distributor   common.Address   `yaml:"-"`
}

const maxFile = 1 << 20

var (
	variable    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	projectName = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,62}$")
)

// Default works without a file: it uses the nodes that rwa setup saved
func Default() (*Config, error) {
	c := &Config{}
	return c, c.finish(".", os.LookupEnv)
}

// Load reads the file at path
func Load(path string, getenv func(string) (string, bool)) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxFile {
		return nil, errors.New("the settings file is larger than 1 MiB")
	}
	c := &Config{}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return nil, plain(err, raw)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, errors.New("the settings file must hold one YAML document; check that the main settings start at the beginning of their lines")
	}
	return c, c.finish(filepath.Dir(path), getenv)
}

var (
	unknownField = regexp.MustCompile(`field (\S+) not found in type \S+`)
	badTime      = regexp.MustCompile("cannot unmarshal !!\\w+ (.*) into time.Duration")
)

// plain explains the common mistakes in words
func plain(err error, raw []byte) error {
	s := unknownField.ReplaceAllString(err.Error(), "unknown setting $1")
	s = badTime.ReplaceAllString(s, "$1 is not a time; write a number with a unit, such as 5m or 30s")
	if strings.Contains(s, "cannot start any token") && bytes.ContainsRune(raw, '\t') {
		s += "; use spaces instead of tabs"
	}
	return errors.New(s)
}

func (c *Config) finish(dir string, getenv func(string) (string, bool)) error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	c.Nodes = map[uint64]string{}
	if len(c.Networks) == 0 {
		nodes, err := inspect.Saved()
		if err != nil {
			fail("%w", err)
		}
		c.Nodes = nodes
	}
	names := make([]string, 0, len(c.Networks))
	for name := range c.Networks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		id := inspect.ChainID(strings.ToLower(name))
		if id == 0 {
			fail("networks: %q is neither a known name nor a chain ID", name)
			continue
		}
		if c.Nodes[id] != "" {
			fail("networks: chain %d is set twice", id)
		}
		missing := ""
		node := variable.ReplaceAllStringFunc(c.Networks[name], func(s string) string {
			v, _ := getenv(s[2 : len(s)-1])
			if v = strings.TrimSpace(v); v == "" {
				missing = s[2 : len(s)-1]
			}
			return v
		})
		u, err := url.Parse(node)
		switch {
		case missing != "":
			fail("networks: %s: the environment variable %s is not set", name, missing)
		case err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "":
			fail("networks: %s: the address of the node must start with https:// or http://", name)
		}
		c.Nodes[id] = node
	}

	if c.WatchState != "" && !filepath.IsAbs(c.WatchState) {
		c.WatchState = filepath.Join(dir, c.WatchState)
	}
	c.limits(fail)
	if c.Prepare.Enabled && len(c.Prepare.Projects) == 0 {
		fail("prepareTransactions: projects needs at least one project")
	}
	seen := map[string]bool{}
	for i := range c.Prepare.Projects {
		p := &c.Prepare.Projects[i]
		if !projectName.MatchString(p.Name) {
			fail("project %d: name must have only small letters, digits and hyphens", i+1)
		} else if seen[p.Name] {
			fail("project %s: the name is used twice", p.Name)
		}
		seen[p.Name] = true
		p.finish(c, func(format string, args ...any) { fail("project "+p.Name+": "+format, args...) })
	}
	return errors.Join(errs...)
}

func (c *Config) limits(fail func(string, ...any)) {
	l := &c.Limits
	if l.CallsPerMinute == 0 {
		l.CallsPerMinute = 30
	}
	if l.Timeout == 0 {
		l.Timeout = 5 * time.Minute
	}
	if l.ResponseBytes == 0 {
		l.ResponseBytes = 500_000
	}
	if l.CallsPerMinute < 1 || l.CallsPerMinute > 10_000 {
		fail("limits: callsPerMinute must be from 1 to 10000")
	}
	if l.Timeout < time.Second || l.Timeout > time.Hour {
		fail("limits: timeout must be from 1s to 1h, for example 5m")
	}
	if l.ResponseBytes < 1000 || l.ResponseBytes > 50_000_000 {
		fail("limits: responseBytes must be from 1000 to 50000000")
	}
}

func (p *Project) finish(c *Config, fail func(string, ...any)) {
	address := func(field, s string) common.Address {
		a, err := disclosure.ParseAddress(s)
		if err != nil {
			fail("%s: %w", field, err)
		}
		return a
	}
	if p.ChainID = inspect.ChainID(strings.ToLower(p.Network)); c.Nodes[p.ChainID] == "" {
		fail("there is no node for the network %q", p.Network)
	}
	p.TokenAddress = address("token", p.Token)
	if len(p.Safes) == 0 {
		fail("safes needs at least one address")
	}
	for _, s := range p.Safes {
		a := address("safes", s)
		if slices.Contains(p.SafeAddresses, a) {
			fail("safes: %s is listed twice", a)
		}
		p.SafeAddresses = append(p.SafeAddresses, a)
	}
	if p.IncomeDistributor != "" {
		p.Distributor = address("incomeDistributor", p.IncomeDistributor)
	}
}

// Available lists the networks that have a node
func (c *Config) Available() []string {
	ids := make([]uint64, 0, len(c.Nodes))
	for id := range c.Nodes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = inspect.Name(id)
	}
	return list
}

// Node finds a network by name or chain ID
func (c *Config) Node(network string) (chainID uint64, endpoint string, ok bool) {
	chainID = inspect.ChainID(strings.ToLower(strings.TrimSpace(network)))
	endpoint, ok = c.Nodes[chainID]
	return chainID, endpoint, ok
}

// Download tells whether get_disclosure may open the link from the token
func (c *Config) Download() bool { return c.DownloadDisclosures == nil || *c.DownloadDisclosures }

// Project finds a project by name
func (c *Config) Project(name string) *Project {
	i := slices.IndexFunc(c.Prepare.Projects, func(p Project) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	return &c.Prepare.Projects[i]
}

// ProjectNames lists the projects
func (c *Config) ProjectNames() []string {
	var list []string
	for _, p := range c.Prepare.Projects {
		list = append(list, p.Name)
	}
	return list
}
