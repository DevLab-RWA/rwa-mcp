// Package e2e runs the built program against rwa-platform-evm on a local Anvil node
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devlab-rwa/rwa-inspect/schema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Anvil accounts, which the node signs for
const (
	deployer = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"
	treasury = "0x90F79bf6EB2c4f870365E785982E1f101E93b906"
	investor = "0x15d34AAf54267DB7D7c367839AAf71A00a2C6A65"
	other    = "0x9965507D1a55bcC2695C58ba16FB37d819B0A4dc"
)

var (
	listening = regexp.MustCompile(`Listening on (127\.0\.0\.1:[0-9]+)`)
	created   = regexp.MustCompile("Deployed to: (0x[0-9a-fA-F]{40})")
)

type world struct {
	t        *testing.T
	platform string
	url      string
	at       map[string]string
	session  *mcp.ClientSession
	used     map[string]bool
}

func run(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), err
}

func (w *world) must(dir, name string, args ...string) string {
	w.t.Helper()
	out, err := run(dir, nil, name, args...)
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func start(t *testing.T) *world {
	platform, err := filepath.Abs("../../.deps/rwa-platform-evm/contracts")
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(platform, "lib", "openzeppelin-contracts"))
	for _, tool := range []string{"anvil", "forge", "cast"} {
		if err == nil {
			_, err = exec.LookPath(tool)
		}
	}
	if err != nil {
		if os.Getenv("REQUIRE_E2E") != "" {
			t.Fatal(err)
		}
		t.Skip("run make e2e")
	}
	cmd := exec.Command("anvil", "--port", "0", "--chain-id", "31337", "--hardfork", "cancun", "--gas-limit", "1000000000")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	address := make(chan string, 1)
	go func() {
		for s := bufio.NewScanner(out); s.Scan(); {
			if m := listening.FindStringSubmatch(s.Text()); m != nil {
				address <- m[1]
			}
		}
	}()
	w := &world{t: t, platform: platform, at: map[string]string{}, used: map[string]bool{}}
	select {
	case a := <-address:
		w.url = "http://" + a
	case <-time.After(30 * time.Second):
		t.Fatal("anvil did not start")
	}
	return w
}

func (w *world) create(dir, contract string, args ...string) string {
	w.t.Helper()
	list := []string{"create", contract, "--rpc-url", w.url, "--broadcast", "--unlocked", "--from", deployer}
	if len(args) > 0 {
		list = append(append(list, "--constructor-args"), args...)
	}
	return created.FindStringSubmatch(w.must(dir, "forge", list...))[1]
}

// deploy launches a project whose roles belong to the Safe
func (w *world) deploy(env ...string) map[string]string {
	w.t.Helper()
	log, err := run(w.platform, env, "forge", "script", "script/Deploy.s.sol:Deploy", "--rpc-url", w.url, "--broadcast", "--non-interactive", "-vv")
	if err != nil {
		w.t.Fatal(err)
	}
	at := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^ *([a-zA-Z]+) +(0x[0-9a-fA-F]{40})").FindAllStringSubmatch(log, -1) {
		at[m[1]] = m[2]
	}
	return at
}

func (w *world) call(to, signature string, args ...string) string {
	w.t.Helper()
	out := w.must("", "cast", append([]string{"call", "--rpc-url", w.url, w.at[to], signature}, args...)...)
	return strings.Trim(strings.Split(out, " [")[0], "\"")
}

func (w *world) expect(to, signature, want string, args ...string) {
	w.t.Helper()
	if got := w.call(to, signature, args...); !strings.EqualFold(got, want) {
		w.t.Errorf("%s %s is %s, want %s", to, signature, got, want)
	}
}

func (w *world) send(from, to, signature string, args ...string) {
	w.t.Helper()
	w.must("", "cast", append([]string{"send", "--rpc-url", w.url, "--unlocked", "--from", from, w.at[to], signature}, args...)...)
}

func (w *world) rpc(args ...string) {
	w.t.Helper()
	w.must("", "cast", append([]string{"rpc", "--rpc-url", w.url}, args...)...)
}

func (w *world) wait(seconds string) {
	w.t.Helper()
	w.rpc("evm_increaseTime", seconds)
	w.rpc("evm_mine")
}

func (w *world) now() time.Time {
	w.t.Helper()
	var n int64
	fmt.Sscan(w.must("", "cast", "block", "latest", "--field", "timestamp", "--rpc-url", w.url), &n)
	return time.Unix(n, 0).UTC()
}

func (w *world) ask(tool string, in map[string]any) (map[string]any, string) {
	w.t.Helper()
	res, err := w.session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: in})
	if err != nil {
		w.t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		w.t.Fatal(text)
	}
	if res.IsError {
		return nil, out["error"].(map[string]any)["code"].(string)
	}
	return out, ""
}

type prepared struct {
	Safe     string
	Warnings []string
	Summary  string
	Calls    []struct{ Address, Function, Trial string }
	Batch    struct {
		ChainID      string
		Meta         struct{ CreatedFromSafeAddress string }
		Transactions []struct{ To, Value, Data string }
	}
}

func (w *world) prepare(project, action string, params map[string]any) prepared {
	w.t.Helper()
	out, code := w.ask("prepare_transaction", map[string]any{"project": project, "action": action, "params": params})
	if code != "" {
		w.t.Fatalf("%s: %s", action, code)
	}
	raw, _ := json.Marshal(out)
	var p prepared
	if err := json.Unmarshal(raw, &p); err != nil {
		w.t.Fatal(err)
	}
	if p.Batch.ChainID != "31337" || p.Batch.Meta.CreatedFromSafeAddress != p.Safe || len(p.Calls) != len(p.Batch.Transactions) {
		w.t.Errorf("%s: the batch differs from the answer: %+v", action, p)
	}
	return p
}

// do prepares an action, checks that nothing happened and executes the batch as the Safe
func (w *world) do(project, action string, params map[string]any) prepared {
	w.t.Helper()
	before := w.must("", "cast", "block-number", "--rpc-url", w.url)
	p := w.prepare(project, action, params)
	if after := w.must("", "cast", "block-number", "--rpc-url", w.url); after != before {
		w.t.Errorf("%s sent a transaction", action)
	}
	for i, tx := range p.Batch.Transactions {
		if p.Calls[i].Trial == "fails" || tx.Value != "0" {
			w.t.Errorf("%s: %+v", action, p)
		}
		w.must("", "cast", "send", "--rpc-url", w.url, "--unlocked", "--from", p.Safe, tx.To, tx.Data)
	}
	w.used[action] = true
	return p
}

func (w *world) refuse(project, action, want string, params map[string]any) {
	w.t.Helper()
	if _, code := w.ask("prepare_transaction", map[string]any{"project": project, "action": action, "params": params}); code != want {
		w.t.Errorf("%s: %q, want %s", action, code, want)
	}
}

type in = map[string]any

func TestProgram(t *testing.T) {
	w := start(t)
	samples, _ := filepath.Abs("contracts")
	for name, args := range map[string][]string{"safe": {"Samples.sol:Safe", "2"}, "single": {"Samples.sol:Safe", "1"}, "auditor": {"Samples.sol:Auditor"}, "hostile": {"Samples.sol:Hostile"}} {
		w.at[name] = w.create(samples, args[0], args[1:]...)
	}
	w.at["quote"] = w.create(w.platform, "test/mocks/token/MockERC20.sol:MockERC20", "Test Dollar", "TUSD", "6")
	w.at["feed"] = w.create(w.platform, "test/mocks/oracle/MockAggregatorV3.sol:MockAggregatorV3", "8", "10000000000")
	safe := w.at["safe"]
	for _, s := range []string{"safe", "single"} {
		w.rpc("anvil_impersonateAccount", w.at[s])
		w.rpc("anvil_setBalance", w.at[s], "0x56bc75e2d63100000")
	}
	roles := []string{"QUOTE_TOKEN=" + w.at["quote"], "ADMIN=" + safe, "AUDITOR=" + w.at["auditor"], "COMPLIANCE_OPERATOR=" + deployer, "TREASURER=" + safe, "REDEMPTION_MANAGER=" + safe,
		"INCOME_MANAGER=" + safe, "TREASURY=" + treasury, "TOKEN_DECIMALS=18", "ADMIN_TRANSFER_DELAY=0", "AUDITOR_CHANGE_DELAY=86400", "REDEMPTION_TIMEOUT=1209600", "PURCHASE_TIMEOUT=604800"}
	fixed := w.deploy(append(slices.Clone(roles), "STRATEGY_KIND=0", "PRICER="+safe, "PURCHASE_PRICE=100000000", "REDEMPTION_PRICE=99000000")...)
	oracle := w.deploy(append(slices.Clone(roles), "STRATEGY_KIND=1", "PRICE_FEED="+w.at["feed"], "PRICE_MAX_AGE=432000", "DEALING_CUTOFF=3600")...)
	for name, a := range fixed {
		w.at[name] = a
	}
	for name, a := range oracle {
		w.at["oracle "+name] = a
	}

	dir := t.TempDir()
	program := filepath.Join(dir, "rwa")
	w.must("../..", "go", "build", "-o", program, "./cmd/rwa")
	config := filepath.Join(dir, "rwa.yaml")
	project := func(name, token, distributor string) string {
		return fmt.Sprintf("    - {name: %s, network: \"31337\", token: \"%s\", safes: [\"%s\", \"%s\"], incomeDistributor: \"%s\"}\n", name, token, w.at["single"], safe, distributor)
	}
	settings := "networks: {31337: \"${E2E_NODE}\"}\nlimits: {callsPerMinute: 10000}\nprepareTransactions:\n  enabled: true\n  projects:\n" +
		project("gold", w.at["token"], w.at["incomeDistributor"]) + project("bills", w.at["oracle token"], w.at["oracle incomeDistributor"]) +
		project("mixed", w.at["token"], w.at["oracle incomeDistributor"]) + project("foreign", w.at["hostile"], w.at["incomeDistributor"]) +
		fmt.Sprintf("    - {name: plain, network: \"31337\", token: \"%s\", safes: [\"%s\"]}\n", w.at["token"], safe) +
		fmt.Sprintf("    - {name: wallet, network: \"31337\", token: \"%s\", safes: [\"%s\"]}\n", w.at["token"], deployer)
	if err := os.WriteFile(config, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "mcp", "--config", config)
	cmd.Env = append(os.Environ(), "E2E_NODE="+w.url)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	w.session = session

	t.Run("inspect", func(t *testing.T) { w.inspect(t) })
	w.supply("")
	w.supply("oracle ")
	w.actions()
	w.redemptions()
	w.governance()
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == "prepare_transaction" })
	_, list, _ := strings.Cut(tools.Tools[i].Description, "parameters: ")
	for _, a := range strings.Split(strings.TrimSuffix(list, "."), "; ") {
		if name, _, _ := strings.Cut(a, " "); !w.used[name] {
			t.Errorf("no test executes %s", name)
		}
	}
	if len(w.used) != 21 {
		t.Errorf("%d actions were executed", len(w.used))
	}
}

func (w *world) inspect(t *testing.T) {
	out, code := w.ask("inspect_token", in{"network": "31337", "token": w.at["token"], "includeEvidence": true})
	if code != "" {
		t.Fatal(code)
	}
	raw, _ := json.Marshal(out["report"].(map[string]any)["data"])
	if err := schema.ValidateReport(raw); err != nil {
		t.Error(err)
	}
	if !strings.Contains(string(raw), "devlab-rwa-platform") || !strings.Contains(string(raw), "auditor_signature") {
		t.Error("the platform was not recognized")
	}
	short, _ := w.ask("inspect_token", in{"network": "31337", "token": w.at["token"]})
	if less, _ := json.Marshal(short); strings.Contains(string(less), "\"evidence\"") || len(less)*2 > len(raw) {
		t.Errorf("the short report has %d bytes, the full one %d", len(less), len(raw))
	}
	for tool, hidden := range map[string]string{"inspect_token": "report", "get_disclosure": "link"} {
		out, code := w.ask(tool, in{"network": "31337", "token": w.at["hostile"]})
		if code != "" {
			t.Fatal(tool, code)
		}
		if b := out[hidden].(map[string]any); b["untrusted"] != true {
			t.Errorf("%s: the block has no mark", tool)
		}
		delete(out, hidden)
		if raw, _ := json.Marshal(out); strings.Contains(string(raw), "SYSTEM") {
			t.Errorf("%s: text of the token is outside the block: %s", tool, raw)
		}
	}
	if out, _ := w.ask("get_disclosure", in{"network": "31337", "token": w.at["token"]}); out["status"] != "none" {
		t.Error(out)
	}
}

// supply mints a thousand tokens to the vault and lets the investor hold them
func (w *world) supply(p string) {
	w.t.Helper()
	until := fmt.Sprint(w.now().AddDate(1, 0, 0).Unix())
	digest := w.call(p+"supplyController", "profileDigest()(bytes32)")
	tuple := fmt.Sprintf("(%s,%s,0x%064x,0x%064x,1000000000000000000000,1,%s,%s)", w.at["auditor"], digest, 1, 2, until, w.at[p+"vault"])
	w.send(deployer, p+"supplyController", "mint((address,bytes32,bytes32,bytes32,uint256,uint256,uint64,address),bytes)", tuple, "0x00")
	for _, a := range []string{investor, other} {
		w.send(deployer, p+"compliance", "setStatus(address,uint8,uint64)", a, "1", until)
	}
	w.send(deployer, "quote", "mint(address,uint256)", investor, "100000000000")
	w.send(deployer, "quote", "mint(address,uint256)", w.at["safe"], "100000000000")
	w.send(investor, "quote", "approve(address,uint256)", w.at[p+"vault"], "100000000000")
}

const million = "1000000000000000000" // one token

func (w *world) actions() {
	w.do("gold", "set_purchase_price", in{"price": "105.5"})
	w.expect("strategy", "purchasePricePerWholeToken()(uint256)", "105500000")
	if p := w.prepare("gold", "set_purchase_price", in{"price": "10.55"}); !strings.Contains(strings.Join(p.Warnings, " "), "more than 10%") {
		w.t.Error("no warning about a wrong decimal point")
	}
	w.do("gold", "set_redemption_price", in{"price": "104"})
	w.do("gold", "set_minimum_purchase", in{"amount": "100"})
	w.expect("vault", "minPurchaseQuote()(uint256)", "100000000")
	until := fmt.Sprint(w.now().AddDate(0, 1, 0).Unix())
	w.send(investor, "vault", "buy(uint256,uint256,address,uint64)", "20"+million[1:], "100000000000", investor, until)

	w.do("gold", "set_frozen_tokens", in{"account": investor, "amount": "2.5"})
	w.expect("token", "getFrozenTokens(address)(uint256)", "2500000000000000000", investor)
	if p := w.do("gold", "set_frozen_tokens", in{"account": investor, "amount": "0"}); !strings.Contains(p.Summary, "which is 2.5,") {
		w.t.Error(p.Summary)
	}
	w.do("gold", "forced_transfer", in{"account": investor, "to": other, "amount": "3"})
	w.expect("token", "balanceOf(address)(uint256)", "3000000000000000000", other)

	w.do("gold", "withdraw_proceeds", in{"amount": "1000.25"})
	w.expect("quote", "balanceOf(address)(uint256)", "1000250000", treasury)
	if p := w.prepare("gold", "withdraw_proceeds", in{"amount": "999999"}); p.Calls[0].Trial != "fails" || len(p.Warnings) == 0 {
		w.t.Error("a refused call has no warning")
	}
	w.do("gold", "set_disclosure_uri", in{"uri": "https://example.com/disclosure.json"})
	w.expect("token", "disclosureURI()(string)", "https://example.com/disclosure.json")
	w.do("gold", "set_disclosure_uri", in{"uri": ""})
	w.expect("token", "disclosureURI()(string)", "")

	w.refuse("gold", "set_disclosure_uri", "bad_arguments", in{"uri": "javascript:alert(1)"})
	w.refuse("gold", "forced_transfer", "bad_arguments", in{"account": investor, "to": other, "amount": "0"})
	w.refuse("gold", "forced_transfer", "bad_address", in{"account": investor, "to": "0x0000000000000000000000000000000000000000", "amount": "1"})
	w.refuse("gold", "mint", "bad_arguments", in{})
	w.refuse("silver", "pause", "unknown_project", in{})
	w.refuse("mixed", "pause", "not_a_platform_project", in{})
	w.refuse("foreign", "pause", "not_a_platform_project", in{})
	w.refuse("wallet", "pause", "no_role", in{})
	w.refuse("bills", "set_purchase_price", "not_supported", in{"price": "1"})
	w.refuse("bills", "grant_role", "not_supported", in{"role": "PRICER_ROLE", "account": other})
	if p := w.prepare("bills", "begin_admin_transfer", in{"account": other}); len(p.Calls) != 6 || p.Calls[0].Trial != "passes" {
		w.t.Errorf("%+v", p)
	}
	w.refuse("plain", "begin_admin_transfer", "not_configured", in{"account": other})
	w.refuse("plain", "extend_claim_deadline", "not_configured", in{"id": "0", "deadline": "2030-01-01T00:00:00Z"})
}

func (w *world) redemptions() {
	until := fmt.Sprint(w.now().AddDate(0, 1, 0).Unix())
	w.send(investor, "token", "approve(address,uint256)", w.at["redemptionEscrow"], "100"+million[1:])
	for range 3 {
		w.send(investor, "redemptionEscrow", "requestRedemption(uint256,uint256,uint64)", million, "0", until)
	}
	const status = "getRedemption(uint256)((address,uint256,uint256,uint64,uint8,address,uint80,uint256))"
	is := func(contract, id, want string) {
		w.t.Helper()
		if f := strings.Split(w.must("", "cast", "call", "--rpc-url", w.url, w.at[contract], status, id), ", "); f[4] != want {
			w.t.Errorf("request %s has status %s, want %s", id, f[4], want)
		}
	}
	before := w.call("quote", "balanceOf(address)(uint256)", investor)
	w.do("gold", "fund_redemption", in{"id": "0", "claim": false})
	is("redemptionEscrow", "0", "2")
	w.expect("quote", "balanceOf(address)(uint256)", before, investor)
	w.do("gold", "fund_redemption", in{"id": "1"})
	is("redemptionEscrow", "1", "3")
	w.do("gold", "reject_redemption", in{"id": "2", "reason": "documents are missing"})
	is("redemptionEscrow", "2", "4")
	for _, id := range []string{"1", "2", "77"} {
		w.refuse("gold", "fund_redemption", "nothing_to_do", in{"id": id})
	}

	// With a feed the price comes from the round after the request
	next := func() {
		w.wait("7200")
		w.send(deployer, "feed", "setAnswer(int256)", "10125000000")
	}
	w.send(investor, "oracle vault", "requestPurchase(uint256,uint256,address,uint64)", "10"+million[1:], "2000000000", investor, until)
	next()
	w.send(other, "oracle vault", "settlePurchase(uint256)", "0")
	w.send(investor, "oracle token", "approve(address,uint256)", w.at["oracle redemptionEscrow"], million)
	w.send(investor, "oracle redemptionEscrow", "requestRedemption(uint256,uint256,uint64)", million, "0", until)
	w.refuse("bills", "fund_redemption", "not_ready", in{"id": "0"})
	next()
	if p := w.do("bills", "fund_redemption", in{"id": "0", "claim": true}); !strings.Contains(p.Summary, "Pay 101.25 payment tokens") {
		w.t.Error(p.Summary)
	}
	is("oracle redemptionEscrow", "0", "3")

	w.send(investor, "oracle vault", "requestPurchase(uint256,uint256,address,uint64)", million, "2000000000", investor, until)
	if p := w.prepare("bills", "reject_purchase", in{"id": "1"}); p.Calls[0].Trial != "fails" {
		w.t.Error("a purchase can be rejected without a pause")
	}
	w.do("bills", "pause", in{})
	w.expect("oracle token", "paused()(bool)", "true")
	w.do("bills", "reject_purchase", in{"id": "1"})
	w.do("bills", "unpause", in{})
	w.expect("oracle token", "paused()(bool)", "false")
}

func (w *world) governance() {
	end := w.now().AddDate(0, 0, 20).Format(time.RFC3339)
	income := in{"amount": "250.5", "recordBlock": "3", "deadline": end, "merkleRoot": fmt.Sprintf("0x%064x", 11), "snapshotUri": "https://example.com/snapshot.json", "snapshotSha256": fmt.Sprintf("0x%064x", 12)}
	w.do("gold", "create_income_distribution", income)
	w.expect("quote", "balanceOf(address)(uint256)", "250500000", w.at["incomeDistributor"])
	w.refuse("gold", "create_income_distribution", "already_done", income)
	income["merkleRoot"], income["snapshotSha256"], income["deadline"] = fmt.Sprintf("0x%064x", 13), fmt.Sprintf("0x%064x", 14), w.now().AddDate(0, 0, 6).Format(time.RFC3339)
	w.refuse("gold", "create_income_distribution", "bad_arguments", income)
	w.do("gold", "extend_claim_deadline", in{"id": "0", "deadline": w.now().AddDate(0, 0, 40).Format(time.RFC3339)})
	w.refuse("gold", "extend_claim_deadline", "bad_arguments", in{"id": "0", "deadline": end})
	if p := w.prepare("gold", "extend_claim_deadline", in{"id": "0", "deadline": "2072-01-01T00:00:00Z"}); !strings.Contains(strings.Join(p.Warnings, " "), "Check the year") {
		w.t.Error("no warning about a far deadline")
	}
	w.refuse("gold", "extend_claim_deadline", "not_found", in{"id": "1", "deadline": end})

	hash := w.must("", "cast", "keccak", "TREASURER_ROLE")
	w.do("gold", "grant_role", in{"role": "TREASURER_ROLE", "account": other})
	for _, c := range []string{"vault", "redemptionEscrow"} {
		w.expect(c, "hasRole(bytes32,address)(bool)", "true", hash, other)
	}
	w.refuse("gold", "grant_role", "nothing_to_do", in{"role": "TREASURER_ROLE", "account": other})
	w.refuse("gold", "revoke_role", "nothing_to_do", in{"role": "TREASURER_ROLE", "account": investor})
	w.do("gold", "revoke_role", in{"role": "TREASURER_ROLE", "account": other})
	for _, c := range []string{"vault", "redemptionEscrow"} {
		w.expect(c, "hasRole(bytes32,address)(bool)", "false", hash, other)
	}
	w.refuse("gold", "grant_role", "not_supported", in{"role": "DEFAULT_ADMIN_ROLE", "account": other})

	w.refuse("gold", "accept_auditor_change", "nothing_to_do", in{})
	w.do("gold", "schedule_auditor_change", in{"account": other})
	w.do("gold", "cancel_auditor_change", in{})
	w.do("gold", "schedule_auditor_change", in{"account": other})
	if p := w.prepare("gold", "accept_auditor_change", in{}); p.Calls[0].Trial != "fails" {
		w.t.Error("the auditor can be changed before the delay")
	}
	w.wait("86401")
	w.do("gold", "accept_auditor_change", in{})
	w.expect("supplyController", "auditor()(address)", other)

	w.refuse("gold", "accept_admin_transfer", "no_role", in{})
	w.do("gold", "begin_admin_transfer", in{"account": w.at["single"]})
	w.wait("2")
	if p := w.do("gold", "accept_admin_transfer", in{}); !strings.EqualFold(p.Safe, w.at["single"]) || len(p.Calls) != 7 || !strings.Contains(strings.Join(p.Warnings, " "), "only one signature") {
		w.t.Errorf("%+v", p)
	}
	for _, c := range []string{"token", "compliance", "supplyController", "vault", "redemptionEscrow", "strategy", "incomeDistributor"} {
		w.expect(c, "defaultAdmin()(address)", w.at["single"])
	}
}
