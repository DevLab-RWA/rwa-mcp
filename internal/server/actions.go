package server

import (
	"crypto/sha256"
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/devlab-rwa/rwa-inspect/pkg/collect"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// Roles of rwa-platform-evm
const (
	admin             = "DEFAULT_ADMIN_ROLE"
	pauser            = "PAUSER_ROLE"
	pricer            = "PRICER_ROLE"
	treasurer         = "TREASURER_ROLE"
	redemptionManager = "REDEMPTION_MANAGER_ROLE"
	compliance        = "COMPLIANCE_ROLE"
	incomeManager     = "INCOME_MANAGER_ROLE"

	anyone        = "none, anyone may do it"
	incomingAdmin = "incoming admin"
)

func roleHash(role string) common.Hash {
	if role == admin {
		return common.Hash{}
	}
	return crypto.Keccak256Hash([]byte(role))
}

// action is one thing the platform console can export for a Safe
type action struct {
	name   string
	role   string
	params string // names; a question mark marks an optional one
	build  func(p *project, in params) (title, summary string, calls []call, err error)
}

var actions = []action{
	{"pause", pauser, "", func(*project, params) (string, string, []call, error) {
		return "Pause trading", "Pause the token: transfers, purchases, mints and burns stop until it is unpaused.", one("token", "pause()"), nil
	}},
	{"unpause", pauser, "", func(*project, params) (string, string, []call, error) {
		return "Unpause trading", "Unpause the token: transfers, purchases, mints and burns work again.", one("token", "unpause()"), nil
	}},
	{"set_purchase_price", pricer, "price", price("Set purchase price", "purchase", "setPurchasePrice(uint256)", "purchasePricePerWholeToken()")},
	{"set_redemption_price", pricer, "price", price("Set redemption price", "redemption", "setRedemptionPrice(uint256)", "redemptionPricePerWholeToken()")},
	{"set_minimum_purchase", admin, "amount", func(p *project, in params) (string, string, []call, error) {
		n, err := units("amount", in.Amount, p.quoteDecimals)
		c := call{contract: "vault", function: "setMinPurchaseQuote(uint256)"}.with("newMinimum", n, in.Amount+" whole payment tokens")
		return "Set minimum purchase", "Set the smallest purchase to " + in.Amount + " payment tokens.", []call{c}, err
	}},
	{"set_frozen_tokens", admin, "account, amount", func(p *project, in params) (string, string, []call, error) {
		who, err := address("account", in.Account)
		if err != nil {
			return "", "", nil, err
		}
		n, err := units("amount", in.Amount, p.decimals)
		present := "an unknown amount"
		if now, ok := p.number("token", "getFrozenTokens(address)", who); ok {
			present = decimal(now, p.decimals)
			p.state["frozenNow"] = present
		}
		c := call{contract: "token", function: "setFrozenTokens(address,uint256)"}.with("account", who, "holder").with("amount", n, in.Amount+" whole tokens")
		return "Set frozen tokens", fmt.Sprintf("Set the frozen amount of %s to exactly %s tokens. This replaces the present amount, which is %s, and is not added to it; 0 removes the freeze.", who, in.Amount, present), []call{c}, err
	}},
	{"forced_transfer", admin, "account, to, amount", func(p *project, in params) (string, string, []call, error) {
		from, err := address("account", in.Account)
		if err != nil {
			return "", "", nil, err
		}
		to, err := address("to", in.To)
		if err != nil {
			return "", "", nil, err
		}
		n, err := positive("amount", in.Amount, p.decimals)
		p.warnings = append(p.warnings, "This takes tokens from the holder without their consent. Check the legal ground first.")
		c := call{contract: "token", function: "forcedTransfer(address,address,uint256)"}.with("from", from, "holder who loses the tokens").with("to", to, "receiver").with("amount", n, in.Amount+" whole tokens")
		return "Forced transfer", fmt.Sprintf("Move %s tokens from %s to %s without the consent of the holder.", in.Amount, from, to), []call{c}, err
	}},
	{"grant_role", admin, "role, account", role("Grant", "grantRole(bytes32,address)")},
	{"revoke_role", admin, "role, account", role("Revoke", "revokeRole(bytes32,address)")},
	{"begin_admin_transfer", admin, "account", func(p *project, in params) (string, string, []call, error) {
		next, err := address("account", in.Account)
		if err != nil {
			return "", "", nil, err
		}
		targets, err := p.governed()
		var calls []call
		for _, t := range targets {
			calls = append(calls, call{contract: t, function: "beginDefaultAdminTransfer(address)"}.with("newAdmin", next, "future admin"))
		}
		p.warnings = append(p.warnings, "The new admin gets every right of the admin, including the change of the auditor. Make sure that somebody controls the address on this network.")
		return "Begin admin transfer", fmt.Sprintf("Start the transfer of the admin role to %s on %d contracts. The new admin has to accept it on each of them after the delay.", next, len(targets)), calls, err
	}},
	{"accept_admin_transfer", incomingAdmin, "", func(p *project, _ params) (string, string, []call, error) {
		targets, err := p.governed()
		var calls []call
		for _, t := range targets {
			calls = append(calls, call{contract: t, function: "acceptDefaultAdminTransfer()"})
		}
		return "Accept admin role", fmt.Sprintf("Accept the admin role on %d contracts.", len(targets)), calls, err
	}},
	{"schedule_auditor_change", admin, "account", func(p *project, in params) (string, string, []call, error) {
		next, err := address("account", in.Account)
		if err != nil {
			return "", "", nil, err
		}
		delay, _ := p.number("supplyController", "auditorChangeDelay()")
		p.state["auditorNow"] = p.read("supplyController", "auditor()").Hex()
		if pending := p.read("supplyController", "pendingAuditor()"); pending != (common.Address{}) {
			p.warnings = append(p.warnings, "Another change of the auditor is already announced. This one replaces it and the delay starts again.")
			p.state["pendingAuditor"] = pending.Hex()
		}
		p.warnings = append(p.warnings, "The auditor approves every mint and burn. The new one must be independent of the issuer.")
		c := call{contract: "supplyController", function: "scheduleAuditorChange(address)"}.with("newAuditor", next, "future auditor")
		return "Schedule auditor change", fmt.Sprintf("Announce %s as the new auditor. The change can be accepted after %s seconds.", next, show(delay)), []call{c}, nil
	}},
	{"accept_auditor_change", anyone, "", func(p *project, _ params) (string, string, []call, error) {
		next := p.read("supplyController", "pendingAuditor()")
		if next == (common.Address{}) {
			return "", "", nil, failure("nothing_to_do", "No change of the auditor is announced.", "Use schedule_auditor_change first.")
		}
		return "Accept auditor change", fmt.Sprintf("Finish the change of the auditor to %s.", next), one("supplyController", "acceptAuditorChange()"), nil
	}},
	{"cancel_auditor_change", admin, "", func(p *project, _ params) (string, string, []call, error) {
		next := p.read("supplyController", "pendingAuditor()")
		if next == (common.Address{}) {
			return "", "", nil, failure("nothing_to_do", "No change of the auditor is announced.", "There is nothing to cancel.")
		}
		return "Cancel auditor change", fmt.Sprintf("Cancel the change of the auditor to %s. The present auditor stays.", next), one("supplyController", "cancelAuditorChange()"), nil
	}},
	{"set_disclosure_uri", admin, "uri", func(_ *project, in params) (string, string, []call, error) {
		uri := *in.URI
		c := call{contract: "token", function: "setDisclosureURI(string)"}.with("uri", uri, "link to the disclosure")
		if uri == "" {
			return "Withdraw disclosure URI", "Remove the disclosure link from the token.", []call{c}, nil
		}
		if len(uri) > 2000 || !link.MatchString(uri) {
			return "", "", nil, failure("bad_arguments", "uri is not a link.", "Start it with https:// or ipfs://, without spaces and with ASCII characters only.")
		}
		return "Set disclosure URI", "Set the disclosure link of the token to " + uri + ".", []call{c}, nil
	}},
	{"withdraw_proceeds", treasurer, "amount", func(p *project, in params) (string, string, []call, error) {
		n, err := positive("amount", in.Amount, p.quoteDecimals)
		treasury := p.read("vault", "treasury()")
		p.state["treasury"] = treasury.Hex()
		c := call{contract: "vault", function: "withdrawProceeds(uint256)"}.with("amount", n, in.Amount+" whole payment tokens")
		return "Withdraw proceeds", fmt.Sprintf("Move %s payment tokens from the vault to the treasury %s.", in.Amount, treasury), []call{c}, err
	}},
	{"reject_purchase", treasurer, "id", func(_ *project, in params) (string, string, []call, error) {
		id, err := number("id", in.ID)
		c := call{contract: "vault", function: "rejectPurchase(uint256)"}.with("id", id, "purchase order")
		return "Reject purchase order", "Reject purchase order " + in.ID + " and return the whole deposit to the buyer. The contract allows this only while the project is paused.", []call{c}, err
	}},
	{"fund_redemption", treasurer, "id, claim?", fundRedemption},
	{"reject_redemption", redemptionManager, "id, reason", func(_ *project, in params) (string, string, []call, error) {
		id, err := number("id", in.ID)
		if err != nil {
			return "", "", nil, err
		}
		code, meaning := [32]byte(sha256.Sum256([]byte(in.Reason))), "SHA-256 of the reason"
		if words.MatchString(in.Reason) {
			code, meaning = common.HexToHash(in.Reason), "reason code"
		}
		c := call{contract: "redemptionEscrow", function: "rejectRedemption(uint256,bytes32)"}.with("id", id, "redemption request").with("reasonCode", code, meaning)
		return "Reject redemption", "Reject redemption request " + in.ID + " and return the tokens to the holder.", []call{c}, nil
	}},
	{"create_income_distribution", incomeManager, "amount, recordBlock, deadline, merkleRoot, snapshotUri, snapshotSha256", createDistribution},
	{"extend_claim_deadline", incomeManager, "id, deadline", func(p *project, in params) (string, string, []call, error) {
		if err := p.income(); err != nil {
			return "", "", nil, err
		}
		id, err := number("id", in.ID)
		if err != nil {
			return "", "", nil, err
		}
		end, err := deadline(in.Deadline)
		if err != nil {
			return "", "", nil, err
		}
		if next, ok := p.number("incomeDistributor", "nextId()"); !ok || id.Cmp(next) >= 0 {
			return "", "", nil, failure("not_found", "There is no such distribution.", "Check the number.")
		}
		now, ok := p.distribution(id.Uint64())
		if !ok {
			return "", "", nil, failure("not_found", "The distribution cannot be read.", "Check the number.")
		}
		p.state["deadlineNow"] = moments(now.deadline)
		if end <= now.deadline {
			return "", "", nil, failure("bad_arguments", "The new deadline is not later than the present one.", "Give a time after "+moments(now.deadline)+".")
		}
		p.farDeadline(end)
		c := call{contract: "incomeDistributor", function: "extendClaimDeadline(uint256,uint64)"}.with("id", id, "distribution").with("newDeadline", end, moments(end))
		return "Extend claim deadline", "Let holders claim the income of distribution " + in.ID + " until " + moments(end) + ". A deadline can only move to a later time.", []call{c}, nil
	}},
}

var (
	link  = regexp.MustCompile("^(https|ipfs)://[!-~]+$")
	words = regexp.MustCompile("^0x[0-9a-fA-F]{64}$")
	whole = regexp.MustCompile("^(0|[1-9][0-9]{0,76})$")
	money = regexp.MustCompile("^(0|[1-9][0-9]{0,59})(\\.[0-9]+)?$")
)

func find(name string) (action, error) {
	var names []string
	for _, a := range actions {
		if a.name == name {
			return a, nil
		}
		names = append(names, a.name)
	}
	return action{}, failure("bad_arguments", "The action is unknown.", "Actions: "+strings.Join(names, ", ")+".")
}

// check wants exactly the parameters of the action, so that none is silently ignored
func (a action) check(in params) error {
	allowed := strings.FieldsFunc(a.params, func(r rune) bool { return r == ',' || r == ' ' })
	v := reflect.ValueOf(in)
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		given := !v.Field(i).IsZero()
		switch {
		case given && !slices.Contains(allowed, name) && !slices.Contains(allowed, name+"?"):
			return failure("bad_arguments", a.name+" has no parameter "+name+".", "Parameters: "+a.list()+".")
		case !given && slices.Contains(allowed, name):
			return failure("bad_arguments", a.name+" needs the parameter "+name+".", "Parameters: "+a.list()+".")
		}
	}
	return nil
}

func (a action) list() string {
	if a.params == "" {
		return "none"
	}
	return a.params
}

func one(contract, function string) []call { return []call{{contract: contract, function: function}} }

func show(n *big.Int) string {
	if n == nil {
		return "an unknown number of"
	}
	return n.String()
}

func number(field, s string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(s, 10)
	if !whole.MatchString(s) || !ok || n.BitLen() > 256 {
		return new(big.Int), failure("bad_arguments", field+" is not a whole number.", "Write digits only, such as 12.")
	}
	return n, nil
}

// units turns whole tokens into the smallest units without rounding
func units(field, s string, decimals uint8) (*big.Int, error) {
	bad := func(why string) (*big.Int, error) {
		return new(big.Int), failure("bad_arguments", field+" "+why, "Write whole tokens as a decimal with a dot, such as 1250.5.")
	}
	if !money.MatchString(s) {
		return bad("is not a decimal number.")
	}
	head, tail, _ := strings.Cut(s, ".")
	if len(tail) > int(decimals) {
		return bad(fmt.Sprintf("has more than %d digits after the dot.", decimals))
	}
	n, _ := new(big.Int).SetString(head+tail+strings.Repeat("0", int(decimals)-len(tail)), 10)
	if n.BitLen() > 256 {
		return bad("is too large.")
	}
	return n, nil
}

func positive(field, s string, decimals uint8) (*big.Int, error) {
	n, err := units(field, s, decimals)
	if err == nil && n.Sign() == 0 {
		err = failure("bad_arguments", field+" must be above zero.", "Give the amount in whole tokens.")
	}
	return n, err
}

// decimal shows smallest units as whole tokens
func decimal(n *big.Int, decimals uint8) string {
	s := n.String()
	if missing := int(decimals) + 1 - len(s); missing > 0 {
		s = strings.Repeat("0", missing) + s
	}
	head, tail := s[:len(s)-int(decimals)], strings.TrimRight(s[len(s)-int(decimals):], "0")
	if tail == "" {
		return head
	}
	return head + "." + tail
}

func deadline(s string) (uint64, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.Unix() <= 0 {
		return 0, failure("bad_time", "deadline is not a time.", "Write it with the time zone, such as 2027-03-31T00:00:00Z.")
	}
	return uint64(t.Unix()), nil
}

type distribution struct {
	root, digest [32]byte
	deadline     uint64
}

func (p *project) distribution(id uint64) (d distribution, ok bool) {
	reply := p.r.Call(p.at["incomeDistributor"], "getDistribution(uint256)", id)
	if !reply.OK() || len(reply.Output) != 7*32 {
		return d, false
	}
	d.deadline, ok = collect.AsUint64(reply.Output[4*32 : 5*32])
	d.root, d.digest = [32]byte(reply.Output[:32]), [32]byte(reply.Output[5*32:6*32])
	return d, ok
}

func (p *project) farDeadline(end uint64) {
	if end > p.head.Time+366*24*3600 {
		p.warnings = append(p.warnings, "The deadline is more than a year away. It can never be moved back, and income that nobody claims stays in the contract until then. Check the year.")
	}
}

func moments(unix uint64) string { return time.Unix(int64(unix), 0).UTC().Format(time.RFC3339) }

func hash(field, s string) ([32]byte, error) {
	if !words.MatchString(s) || common.HexToHash(s) == (common.Hash{}) {
		return [32]byte{}, failure("bad_arguments", field+" is not a hash.", "Give 0x and 64 hexadecimal digits.")
	}
	return common.HexToHash(s), nil
}

func price(title, kind, setter, getter string) func(*project, params) (string, string, []call, error) {
	return func(p *project, in params) (string, string, []call, error) {
		if !p.fixed {
			return "", "", nil, failure("not_supported", "This project takes its price from a feed, so nobody sets it by hand.", "There is no price to change.")
		}
		n, err := positive("price", in.Price, p.quoteDecimals)
		if now, ok := p.number("strategy", getter); ok {
			p.state[kind+"PriceNow"] = decimal(now, p.quoteDecimals)
			if err == nil && (new(big.Int).Mul(n, big.NewInt(10)).Cmp(new(big.Int).Mul(now, big.NewInt(9))) < 0 || new(big.Int).Mul(n, big.NewInt(10)).Cmp(new(big.Int).Mul(now, big.NewInt(11))) > 0) {
				p.warnings = append(p.warnings, "The new price differs from the present one by more than 10%. Check the decimal point.")
			}
		}
		c := call{contract: "strategy", function: setter}.with("newPrice", n, in.Price+" whole payment tokens for one whole token")
		return title, fmt.Sprintf("Set the %s price of one token to %s payment tokens.", kind, in.Price), []call{c}, err
	}
}

var roleTargets = map[string][]string{
	pauser: {"token"}, pricer: {"strategy"}, treasurer: {"vault", "redemptionEscrow"}, redemptionManager: {"redemptionEscrow"},
	compliance: {"compliance"}, incomeManager: {"incomeDistributor"},
}

func role(verb, function string) func(*project, params) (string, string, []call, error) {
	return func(p *project, in params) (string, string, []call, error) {
		who, err := address("account", in.Account)
		if err != nil {
			return "", "", nil, err
		}
		targets := roleTargets[in.Role]
		switch {
		case in.Role == admin:
			return "", "", nil, failure("not_supported", "The admin role is not granted or revoked directly.", "Use begin_admin_transfer.")
		case targets == nil:
			return "", "", nil, failure("bad_arguments", "The role is unknown.", "Roles: PAUSER_ROLE, PRICER_ROLE, TREASURER_ROLE, REDEMPTION_MANAGER_ROLE, COMPLIANCE_ROLE, INCOME_MANAGER_ROLE.")
		case in.Role == pricer && !p.fixed:
			return "", "", nil, failure("not_supported", "This project takes its price from a feed and has no pricer.", "There is no such role to change.")
		case in.Role == incomeManager:
			if err := p.income(); err != nil {
				return "", "", nil, err
			}
		}
		var calls []call
		done := 0
		for _, t := range targets {
			if p.holds(in.Role, who, []string{t}) == (verb == "Grant") {
				done++
			}
			calls = append(calls, call{contract: t, function: function}.with("role", [32]byte(roleHash(in.Role)), in.Role).with("account", who, ""))
		}
		state := map[string]string{"Grant": "already has", "Revoke": "does not have"}[verb]
		if done == len(targets) {
			return "", "", nil, failure("nothing_to_do", "The account "+state+" this role.", "Check the address and the role.")
		} else if done > 0 {
			p.warnings = append(p.warnings, "On a part of the contracts the account "+state+" this role.")
		}
		word := map[string]string{"Grant": "Give %s to %s on %d contract(s).", "Revoke": "Take %s from %s on %d contract(s)."}[verb]
		return verb + " " + in.Role, fmt.Sprintf(word, in.Role, who, len(targets)), calls, nil
	}
}

// income needs the distributor from the settings, because no other contract points to it
func (p *project) income() error {
	if p.at["incomeDistributor"] == (common.Address{}) {
		return failure("not_configured", "The settings do not name the income distributor of this project.", "The owner of this server has to set incomeDistributor. The deployment prints its address.")
	}
	return nil
}

// governed lists the contracts that have an admin
func (p *project) governed() ([]string, error) {
	list := []string{"token", "compliance", "supplyController", "vault", "redemptionEscrow"}
	if p.fixed {
		list = append(list, "strategy")
	}
	return append(list, "incomeDistributor"), p.income()
}

func approve(p *project, spender string, amount *big.Int) call {
	return call{contract: "paymentToken", function: "approve(address,uint256)"}.with("spender", p.at[spender], spender+" of the project").with("amount", amount, decimal(amount, p.quoteDecimals)+" whole payment tokens")
}

func fundRedemption(p *project, in params) (string, string, []call, error) {
	id, err := number("id", in.ID)
	if err != nil {
		return "", "", nil, err
	}
	reply := p.r.Call(p.at["redemptionEscrow"], "getRedemption(uint256)", common.BigToHash(id))
	const pending = 1
	if !reply.OK() || len(reply.Output) != 8*32 {
		return "", "", nil, failure("not_found", "The redemption request cannot be read.", "Check the number.")
	}
	word := func(i int) []byte { return reply.Output[32*i : 32*i+32] }
	if status, _ := collect.AsUint64(word(4)); status != pending {
		return "", "", nil, failure("nothing_to_do", "This redemption request does not wait for payment.", "It does not exist, is paid already, or was rejected or cancelled.")
	}
	holder, tokens, amount := common.BytesToAddress(word(0)), new(big.Int).SetBytes(word(1)), new(big.Int).SetBytes(word(2))
	if common.BytesToAddress(word(5)) != (common.Address{}) {
		var ok bool
		if amount, ok = p.number("redemptionEscrow", "previewFunding(uint256)", common.BigToHash(id)); !ok {
			return "", "", nil, failure("not_ready", "The contract gives no price for this request now.",
				"The price round may not be there yet, the price may be below the minimum of the holder, or the time to pay may be over.")
		}
	}
	p.state["holder"], p.state["tokens"], p.state["payment"] = holder.Hex(), decimal(tokens, p.decimals), decimal(amount, p.quoteDecimals)
	fund := call{contract: "redemptionEscrow", function: "fundRedemption(uint256)", after: true}.with("id", id, "redemption request")
	calls := []call{approve(p, "redemptionEscrow", amount), fund}
	title, summary := "Fund redemption", fmt.Sprintf("Pay %s payment tokens for redemption request %s: %s returns %s tokens.", decimal(amount, p.quoteDecimals), in.ID, holder, decimal(tokens, p.decimals))
	if in.Claim == nil || *in.Claim {
		claim := call{contract: "redemptionEscrow", function: "claimRedemption(uint256)", after: true}.with("id", id, "redemption request")
		title, summary, calls = "Fund and claim redemption", summary+" The money goes to the holder in the same batch.", append(calls, claim)
	} else {
		summary += " The money waits in the escrow until the holder claims it."
		p.warnings = append(p.warnings, "If the holder cannot receive the payment token, the money stays in the escrow. With the claim in the same batch the payment would be undone.")
	}
	p.need = amount
	return title, summary, calls, nil
}

const (
	claimWindow = 7 * 24 * 3600
	slack       = 120
	scanned     = 500
)

func createDistribution(p *project, in params) (string, string, []call, error) {
	fail := func(err error) (string, string, []call, error) { return "", "", nil, err }
	if err := p.income(); err != nil {
		return fail(err)
	}
	total, err := positive("amount", in.Amount, p.quoteDecimals)
	if err != nil {
		return fail(err)
	}
	record, err := strconv.ParseUint(in.RecordBlock, 10, 64)
	if err != nil || record == 0 || record >= p.head.Number {
		return fail(failure("bad_arguments", "recordBlock must be a past block.", "Take it from the income snapshot."))
	}
	end, err := deadline(in.Deadline)
	if err != nil {
		return fail(err)
	}
	if end < p.head.Time+claimWindow+slack {
		return fail(failure("bad_arguments", "deadline is too close.", "Holders need at least 7 days after the batch is executed."))
	}
	root, err := hash("merkleRoot", in.MerkleRoot)
	if err != nil {
		return fail(err)
	}
	digest, err := hash("snapshotSha256", in.SnapshotSHA256)
	if err != nil {
		return fail(err)
	}
	if len(in.SnapshotURI) > 2000 || !link.MatchString(in.SnapshotURI) {
		return fail(failure("bad_arguments", "snapshotUri is not a link.", "Start it with https:// or ipfs://, without spaces."))
	}
	next, ok := p.number("incomeDistributor", "nextId()")
	if !ok || !next.IsUint64() {
		return fail(failure("not_a_platform_project", "The income distributor does not answer.", "The owner of this server has to check incomeDistributor in the settings."))
	}
	first := uint64(0)
	if next.Uint64() > scanned {
		first = next.Uint64() - scanned
		p.warnings = append(p.warnings, fmt.Sprintf("Only the last %d distributions were compared with this snapshot. Make sure that no older one pays it.", scanned))
	}
	for id := first; id < next.Uint64(); id++ {
		d, ok := p.distribution(id)
		if !ok {
			return fail(failure("not_a_platform_project", "The income distributor does not answer.", "The owner of this server has to check incomeDistributor in the settings."))
		}
		if d.root == root || d.digest == digest {
			return fail(failure("already_done", fmt.Sprintf("Distribution %d already pays this snapshot.", id), "Creating it again would pay the income twice."))
		}
	}
	p.farDeadline(end)
	p.warnings = append(p.warnings, "Execute only one batch for this snapshot. The contract accepts the same snapshot again and would pay twice.",
		"The snapshot was not checked. Compare the amount, the Merkle root and the hash with the distribution that the console prepared.")
	p.need = total
	create := call{contract: "incomeDistributor", function: "createDistribution(bytes32,uint256,uint64,uint64,string,bytes32)", after: true}.
		with("merkleRoot", root, "from the snapshot").with("total", total, in.Amount+" whole payment tokens").with("recordBlock", record, "block of the snapshot").
		with("claimDeadline", end, moments(end)).with("snapshotURI", in.SnapshotURI, "").with("snapshotSha256", digest, "")
	return "Create income distribution", fmt.Sprintf("Pay %s payment tokens of income to the holders at block %d. They can claim it until %s.", in.Amount, record, moments(end)),
		[]call{approve(p, "incomeDistributor", total), create}, nil
}
