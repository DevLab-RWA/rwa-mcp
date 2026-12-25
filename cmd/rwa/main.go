// Command rwa joins the DevLab RWA tools and gives them to agents over MCP.
// It holds no keys and sends no transactions.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/devlab-rwa/rwa-mcp/internal/cli/disclosure"
	"github.com/devlab-rwa/rwa-mcp/internal/cli/inspect"
	"github.com/devlab-rwa/rwa-mcp/internal/cli/watch"
	"github.com/devlab-rwa/rwa-mcp/internal/config"
	"github.com/devlab-rwa/rwa-mcp/internal/modules"
	"github.com/devlab-rwa/rwa-mcp/internal/server"
)

const usage = `Usage:
  rwa setup                 save access to a node
  rwa inspect <address> ... show who can mint, freeze, pause and upgrade a token
  rwa disclosure ...        check, hash and verify a disclosure
  rwa watch ...             watch tokens and report changes
  rwa mcp ...               give the tools to an agent over MCP
  rwa version

Add --help to a command to see its options.
`

const mcpUsage = `Usage:
  rwa mcp [--config <file>] [--transport stdio]
  rwa mcp [--config <file>] --transport http [--listen <address>]

--config     settings; without them the server uses the nodes saved by rwa setup
--transport  stdio (default): your app starts the program itself; http: apps connect to it
--listen     address for http, 127.0.0.1:8765 by default

With http, put a token of at least 32 characters into the environment variable
RWA_MCP_TOKEN. Clients send it in the header "Authorization: Bearer <token>".
`

const tokenVariable = "RWA_MCP_TOKEN"

// release is set by scripts/build-release.sh
var release string

func version() string {
	if release != "" {
		return release
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "unknown"
}

func main() {
	ctx := context.Background()
	// Only these commands end in order; Ctrl+C stops the others at once
	if len(os.Args) > 1 && (os.Args[1] == "watch" || os.Args[1] == "mcp") {
		ctx, _ = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	rest := args[1:]
	switch args[0] {
	case "setup":
		return inspect.Setup(rest, stdin, stdout, stderr)
	case "inspect":
		return inspect.Token(rest, modules.Version("rwa-inspect"), stdout, stderr)
	case "disclosure":
		return disclosure.Run(rest, stdout, stderr)
	case "watch":
		return watch.Run(ctx, rest, modules.Version("rwa-watch"), os.LookupEnv, stdout, stderr)
	case "mcp":
		return serve(ctx, rest, stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, "rwa", version())
		for _, name := range []string{"rwa-inspect", "rwa-disclosure", "rwa-watch"} {
			fmt.Fprintln(stdout, name, modules.Version(name))
		}
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "rwa: unknown command %q\n\n%s", args[0], usage)
	return 2
}

func serve(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fail := func(code int, format string, args ...any) int {
		fmt.Fprintf(stderr, "rwa: "+format+"\n", args...)
		return code
	}
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "", "")
	transport := flags.String("transport", "stdio", "")
	listen := flags.String("listen", "", "")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, mcpUsage)
		return 0
	} else if err != nil {
		return fail(2, "%v; run rwa mcp --help", err)
	}
	switch {
	case flags.NArg() > 0:
		return fail(2, "unexpected argument %q; run rwa mcp --help", flags.Arg(0))
	case *transport != "stdio" && *transport != "http":
		return fail(2, "--transport must be stdio or http")
	case *listen != "" && *transport != "http":
		return fail(2, "--listen works only with --transport http")
	}
	token := strings.TrimSpace(os.Getenv(tokenVariable))
	if *transport == "http" && len(token) < server.MinToken {
		return fail(2, "http needs a token of at least %d characters in the environment variable %s", server.MinToken, tokenVariable)
	}
	var settings *config.Config
	var err error
	if *path == "" {
		settings, err = config.Default()
	} else {
		settings, err = config.Load(*path, os.LookupEnv)
	}
	if err != nil {
		return fail(1, "the settings have problems:\n%v", err)
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	s := server.New(settings, version(), log)
	if len(settings.Nodes) == 0 {
		log.Warn("no node is saved, so only checks without a network work; run rwa setup")
	}
	if *transport == "stdio" {
		log.Info("waiting for a client on standard input; an MCP app usually starts this program itself")
		if err := s.Stdio(ctx); err != nil {
			return fail(1, "the client sent something that is not MCP; an MCP app has to start this command: %v", err)
		}
		return 0
	}
	if *listen == "" {
		*listen = "127.0.0.1:8765"
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return fail(1, "%v; choose another address with --listen, such as 127.0.0.1:8766", err)
	}
	if a, ok := listener.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() {
		log.Warn("other computers can reach this address and the connection is not encrypted; put a proxy with HTTPS in front of it")
	}
	log.Info("listening", "url", "http://"+listener.Addr().String()+"/mcp")
	if err := s.HTTP(ctx, listener, token); err != nil {
		return fail(1, "%v", err)
	}
	return 0
}
