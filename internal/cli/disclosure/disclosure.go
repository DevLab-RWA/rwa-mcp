// Package disclosure holds the command disclosure, which works like rwa-disclosure
package disclosure

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/devlab-rwa/rwa-disclosure/pkg/disclosure"
)

const usage = `Usage:
  rwa disclosure validate   <file>
  rwa disclosure digest     <file>
  rwa disclosure typed-data <file>
  rwa disclosure attach     <file> --signer <address> --signature <hex> --out <signed>
  rwa disclosure verify     <signed> [--rpc <url>]

validate    checks the schema and rules
digest      prints the contentHash
typed-data  prints the EIP-712 data for the issuer's wallet or Safe
attach      writes a signed file; never overwrites an existing one
verify      checks the signature; with --rpc also contract signatures and whether the
            signer controls the token

Exit status: 0 success, 1 the document or signature failed, 2 bad arguments,
3 network error.
`

const (
	exitOK = iota
	exitInvalid
	exitUsage
	exitNetwork
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func usageError(format string, args ...any) error {
	return &exitError{exitUsage, fmt.Errorf(format, args...)}
}

func invalid(path string, err error) error {
	return &exitError{exitInvalid, fmt.Errorf("%s:\n%w", path, err)}
}

// Run runs rwa disclosure
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	commands := map[string]func([]string, io.Writer, io.Writer) error{
		"validate": validate, "digest": digest, "typed-data": typedData, "attach": attach, "verify": verify,
	}
	if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	command, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "rwa disclosure: unknown command %q\n\n%s", args[0], usage)
		return exitUsage
	}
	err := command(args[1:], stdout, stderr)
	if err == nil {
		return exitOK
	}
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	fmt.Fprintln(stderr, "rwa disclosure:", err)
	var e *exitError
	if errors.As(err, &e) {
		return e.code
	}
	return exitInvalid
}

// parse accepts flags before and after the single file argument
func parse(fs *flag.FlagSet, args []string) (string, error) {
	fs.SetOutput(io.Discard)
	var files []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return "", err
			}
			return "", usageError("%v", err)
		}
		if fs.NArg() == 0 {
			break
		}
		files = append(files, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(files) != 1 {
		return "", usageError("%s needs exactly one file", fs.Name())
	}
	return files[0], nil
}

func read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, &exitError{exitUsage, err}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, disclosure.MaxFileBytes+1))
	if err != nil {
		return nil, &exitError{exitUsage, err}
	}
	if len(raw) > disclosure.MaxFileBytes {
		return nil, invalid(path, fmt.Errorf("the file exceeds %d bytes", disclosure.MaxFileBytes))
	}
	return raw, nil
}

func open(name string, args []string) (*disclosure.Document, error) {
	path, err := parse(flag.NewFlagSet(name, flag.ContinueOnError), args)
	if err != nil {
		return nil, err
	}
	raw, err := read(path)
	if err != nil {
		return nil, err
	}
	doc, err := disclosure.Parse(raw)
	if err != nil {
		return nil, invalid(path, err)
	}
	return doc, nil
}

func validate(args []string, stdout, _ io.Writer) error {
	doc, err := open("validate", args)
	if err != nil {
		return err
	}
	s := doc.Disclosure.Subject
	fmt.Fprintf(stdout, "OK: token %s on chain %d, %s\n", s.Token, s.ChainID, doc.ContentHashString())
	return nil
}

func digest(args []string, stdout, _ io.Writer) error {
	doc, err := open("digest", args)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, doc.ContentHashString())
	return nil
}

func typedData(args []string, stdout, _ io.Writer) error {
	doc, err := open("typed-data", args)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(doc.TypedData())
}

func attach(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	signerFlag := fs.String("signer", "", "")
	signatureFlag := fs.String("signature", "", "")
	out := fs.String("out", "", "")
	path, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *signerFlag == "" || *signatureFlag == "" || *out == "" {
		return usageError("attach needs --signer, --signature and --out")
	}
	signer, err := disclosure.ParseAddress(*signerFlag)
	if err != nil {
		return usageError("--signer: %w", err)
	}
	signature, err := disclosure.ParseSignature(*signatureFlag)
	if err != nil {
		return usageError("--signature: %w", err)
	}
	raw, err := read(path)
	if err != nil {
		return err
	}
	signed, err := disclosure.Attach(raw, signer, signature)
	if err != nil {
		return invalid(path, err)
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return usageError("--out: %w", err)
	}
	_, err = f.Write(signed)
	if err = errors.Join(err, f.Close()); err != nil {
		return usageError("--out: %w", err)
	}
	fmt.Fprintln(stdout, "Wrote", *out)

	parsed, err := disclosure.ParseSigned(signed)
	if err != nil {
		return invalid(*out, err)
	}
	if res, _ := parsed.Verify(context.Background(), nil); res.Signature.State != disclosure.Confirmed {
		fmt.Fprintln(stderr, "warning: the signature is not confirmed:", res.Signature.Reason)
	}
	return nil
}

func verify(args []string, stdout, _ io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	rpcURL := fs.String("rpc", "", "")
	path, err := parse(fs, args)
	if err != nil {
		return err
	}
	var chain disclosure.Backend
	if *rpcURL != "" {
		if chain, err = disclosure.NewHTTPBackend(*rpcURL); err != nil {
			return usageError("--rpc: %w", err)
		}
	}
	raw, err := read(path)
	if err != nil {
		return err
	}
	signed, err := disclosure.ParseSigned(raw)
	if err != nil {
		return invalid(path, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := signed.Verify(ctx, chain)
	if errors.Is(err, disclosure.ErrWrongChain) {
		return usageError("--rpc: %w", err)
	} else if err != nil {
		return &exitError{exitNetwork, err}
	}
	d := signed.Document.Disclosure
	fmt.Fprintf(stdout, "token:     %s on chain %d\nissued:    %s\ncontent:   %s\n", d.Subject.Token, d.Subject.ChainID, d.IssuedAt, signed.Document.ContentHashString())
	fmt.Fprintf(stdout, "signature: %s - %s\n", res.Signature.State, res.Signature.Reason)
	fmt.Fprintf(stdout, "authority: %s - %s\n", res.Authority.State, res.Authority.Reason)
	if chain != nil {
		fmt.Fprintf(stdout, "block:     %d\n", res.Block)
	}
	if res.Signature.State != disclosure.Confirmed {
		return &exitError{exitInvalid, errors.New("the signature is not confirmed")}
	}
	return nil
}
