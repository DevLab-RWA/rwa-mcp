package disclosure

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devlab-rwa/rwa-disclosure/pkg/disclosure"
	"github.com/ethereum/go-ethereum/crypto"
)

const example = "../../server/testdata/disclosure.json"

// command runs the CLI and checks its exit status and output
func command(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if got := Run(args, &stdout, &stderr); got != code {
		t.Fatalf("%v: exit status %d, want %d\n%s%s", args, got, code, &stdout, &stderr)
	}
	if out := stdout.String() + stderr.String(); !strings.Contains(out, want) {
		t.Errorf("%v: output lacks %q:\n%s", args, want, out)
	}
}

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	raw, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := disclosure.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := crypto.Sign(doc.SigningHash().Bytes(), key)
	if err != nil {
		t.Fatal(err)
	}
	signer, signature := crypto.PubkeyToAddress(key.PublicKey).Hex(), "0x"+hex.EncodeToString(sig)
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, bytes.Replace(raw, []byte(`"LU"`), []byte(`"ZZ"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}

	command(t, 0, "on chain 31337", "validate", example)
	command(t, 0, doc.ContentHashString(), "digest", example)
	command(t, 0, `"primaryType": "Disclosure"`, "typed-data", example)
	command(t, 1, "identity.issuer.jurisdiction", "validate", broken)
	command(t, 0, "Usage", "help")
	command(t, 0, "Usage", "verify", "-h")

	command(t, 2, "Usage")
	command(t, 2, "unknown command", "sign", example)
	command(t, 2, "exactly one file", "validate")
	command(t, 2, "exactly one file", "validate", example, example)
	command(t, 2, "missing.json", "validate", filepath.Join(dir, "missing.json"))
	command(t, 2, "not defined", "digest", example, "--x")

	good, bad := filepath.Join(dir, "signed.json"), filepath.Join(dir, "bad.json")
	command(t, 0, "Wrote", "attach", example, "--signer", signer, "--signature", signature, "--out", good)
	command(t, 2, "exists", "attach", example, "--signer", signer, "--signature", signature, "--out", good)
	command(t, 2, "--signer", "attach", example, "--signer", "0x1", "--signature", signature, "--out", bad)
	command(t, 2, "--signature", "attach", example, "--signer", signer, "--signature", "zz", "--out", bad)
	command(t, 2, "needs", "attach", example, "--signer", signer)
	command(t, 0, "warning", "attach", example, "--signer", "0x70997970C51812dc3A010C7d01b50e0d17dc79C8", "--signature", signature, "--out", bad)

	command(t, 0, "signature: confirmed", "verify", good)
	command(t, 0, "authority: undetermined - not checked", "verify", good)
	command(t, 1, "signature: not_found", "verify", bad)
	command(t, 1, "exactly two fields", "verify", example)
	command(t, 1, "signed file", "validate", good)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"result":"0x1"}`))
	}))
	defer srv.Close()
	command(t, 2, "another chain", "verify", "--rpc", srv.URL, good)
	command(t, 2, "http or https", "verify", good, "--rpc", "ws://x")
	srv.Close()
	command(t, 3, "eth_chainId", "verify", good, "--rpc", srv.URL)
}
