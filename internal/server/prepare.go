package server

import (
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/devlab-rwa/rwa-inspect/pkg/collect"
	"github.com/devlab-rwa/rwa-mcp/internal/cli/inspect"
	"github.com/devlab-rwa/rwa-mcp/internal/config"
	"github.com/devlab-rwa/rwa-mcp/internal/safebatch"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/google/jsonschema-go/jsonschema"
)

type prepareIn struct {
	Project string `json:"project" jsonschema:"name of the project in the settings of this server"`
	Action  string `json:"action" jsonschema:"what to prepare"`
	Params  params `json:"params,omitempty" jsonschema:"only the parameters of the action, see the description of the tool"`
}

type params struct {
	ID             string  `json:"id,omitempty" jsonschema:"number of the redemption request, purchase order or distribution"`
	Amount         string  `json:"amount,omitempty" jsonschema:"amount in whole tokens as a decimal, such as 1250.5; never in smallest units"`
	Price          string  `json:"price,omitempty" jsonschema:"price of one whole token in whole payment tokens, such as 101.25"`
	Account        string  `json:"account,omitempty" jsonschema:"address the action is about: holder, role holder, new admin or new auditor"`
	To             string  `json:"to,omitempty" jsonschema:"address that receives the tokens of a forced transfer"`
	Role           string  `json:"role,omitempty" jsonschema:"PAUSER_ROLE, PRICER_ROLE, TREASURER_ROLE, REDEMPTION_MANAGER_ROLE, COMPLIANCE_ROLE or INCOME_MANAGER_ROLE"`
	URI            *string `json:"uri,omitempty" jsonschema:"disclosure link that starts with https:// or ipfs://; an empty text withdraws the link"`
	Reason         string  `json:"reason,omitempty" jsonschema:"reason code of a rejection: a text, which is stored as its SHA-256, or 32 bytes in hex"`
	Claim          *bool   `json:"claim,omitempty" jsonschema:"false leaves the money in the escrow until the holder claims it; by default the same batch pays the holder"`
	Deadline       string  `json:"deadline,omitempty" jsonschema:"end of the claim period, such as 2027-03-31T00:00:00Z"`
	RecordBlock    string  `json:"recordBlock,omitempty" jsonschema:"block of the income snapshot"`
	MerkleRoot     string  `json:"merkleRoot,omitempty" jsonschema:"Merkle root of the income snapshot"`
	SnapshotURI    string  `json:"snapshotUri,omitempty" jsonschema:"link to the income snapshot"`
	SnapshotSHA256 string  `json:"snapshotSha256,omitempty" jsonschema:"SHA-256 of the income snapshot, 32 bytes in hex"`
}

type argument struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Value   string `json:"value"`
	Meaning string `json:"meaning,omitempty"`
}

type preparedCall struct {
	Contract  string     `json:"contract" jsonschema:"part of the project"`
	Address   string     `json:"address"`
	Function  string     `json:"function"`
	Arguments []argument `json:"arguments"`
	Trial     string     `json:"trial" jsonschema:"result of a simulated call from the Safe now: passes, fails or not_tried"`
}

type prepareOut struct {
	Project  string           `json:"project"`
	Network  string           `json:"network"`
	ChainID  uint64           `json:"chainId"`
	Block    uint64           `json:"block"`
	Safe     string           `json:"safe" jsonschema:"the Safe that has to execute the batch"`
	Role     string           `json:"role" jsonschema:"role that allows the Safe to do it"`
	Summary  string           `json:"summary"`
	Warnings []string         `json:"warnings"`
	Calls    []preparedCall   `json:"calls"`
	FileName string           `json:"fileName"`
	Batch    *safebatch.Batch `json:"batch" jsonschema:"unsigned file for the Transaction Builder of Safe"`
	State    *Block           `json:"state"`
}

func (s *Server) addPrepare() {
	var lines []string
	for _, a := range actions {
		line := a.name
		if a.params != "" {
			line += " (" + a.params + ")"
		}
		lines = append(lines, line)
	}
	add(s, "prepare_transaction", "Prepare a transaction for a Safe",
		"Builds an unsigned Transaction Builder batch for a rwa-platform-evm project from the settings of this server, and explains every call. "+
			"It signs nothing and sends nothing: owners of the Safe import the file, review it and sign. Always show the summary, the calls and the warnings to the user. "+
			"Projects: "+strings.Join(s.config.ProjectNames(), ", ")+". Actions with their parameters: "+strings.Join(lines, "; ")+".",
		map[string]*jsonschema.Schema{"state": object("What the contracts say now", nil)}, s.prepare)
}

// project is a deployed project with its contracts
type project struct {
	*config.Project
	r             *collect.Reader
	head          collect.Header
	at            map[string]common.Address
	fixed         bool // prices are set by hand
	decimals      uint8
	quoteDecimals uint8
	state         map[string]any
	warnings      []string
	need          *big.Int // payment tokens the Safe has to own
}

type call struct {
	contract  string
	function  string
	arguments []argument
	values    []any
	// after marks a call that needs the calls before it
	after bool
}

func (c call) encode() ([]byte, error) {
	name, list, _ := strings.Cut(strings.TrimSuffix(c.function, ")"), "(")
	var types abi.Arguments
	for _, t := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' }) {
		typ, err := abi.NewType(t, "", nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		types = append(types, abi.Argument{Type: typ})
	}
	data, err := types.Pack(c.values...)
	return append(crypto.Keccak256([]byte(c.function))[:4], data...), err
}

// with adds an argument
func (c call) with(name string, value any, meaning string) call {
	var typ, shown string
	switch v := value.(type) {
	case common.Address:
		typ, shown = "address", v.Hex()
	case *big.Int:
		typ, shown = "uint256", v.String()
	case uint64:
		typ, shown = "uint64", strconv.FormatUint(v, 10)
	case [32]byte:
		typ, shown = "bytes32", hexutil.Encode(v[:])
	case string:
		typ, shown = "string", v
	}
	c.arguments = append(c.arguments, argument{name, typ, shown, meaning})
	c.values = append(c.values, value)
	return c
}

func (s *Server) open(ctx context.Context, name string) (*project, error) {
	c := s.config.Project(name)
	if c == nil {
		return nil, failure("unknown_project", "There is no such project in the settings.", "Projects: "+strings.Join(s.config.ProjectNames(), ", ")+".")
	}
	n, err := s.node(strconv.FormatUint(c.ChainID, 10))
	if err != nil {
		return nil, err
	}
	r, head, err := n.at(ctx)
	if err != nil {
		return nil, err
	}
	p := &project{Project: c, r: r, head: head, at: map[string]common.Address{"token": c.TokenAddress}, state: map[string]any{}}
	ok := p.link()
	if err := r.Err(); err != nil {
		return nil, err
	}
	if !ok {
		return nil, failure("not_a_platform_project", "The contracts of this project do not look like rwa-platform-evm v4.0.0.",
			"The owner of this server has to check the token, the network and incomeDistributor in the settings.")
	}
	return p, nil
}

func (p *project) read(contract, getter string) common.Address {
	a, _, _ := p.r.Address(p.at[contract], getter)
	return a
}

func (p *project) number(contract, signature string, args ...any) (*big.Int, bool) {
	reply := p.r.Call(p.at[contract], signature, args...)
	if !reply.OK() {
		return nil, false
	}
	return collect.AsUint(reply.Output)
}

// link finds the contracts; each one must point back
func (p *project) link() bool {
	follow := func(name, from, getter string, back map[string]string) bool {
		a := p.read(from, getter)
		p.at[name] = a
		if a == (common.Address{}) {
			return false
		}
		for getter, want := range back {
			if p.read(name, getter) != p.at[want] {
				return false
			}
		}
		return true
	}
	if !follow("supplyController", "token", "supplyController()", map[string]string{"token()": "token"}) ||
		!follow("compliance", "token", "compliance()", nil) ||
		!follow("vault", "supplyController", "vault()", map[string]string{"token()": "token"}) ||
		!follow("redemptionEscrow", "token", "redemptionEscrow()", map[string]string{"token()": "token", "vault()": "vault"}) ||
		!follow("strategy", "vault", "strategy()", nil) ||
		!follow("paymentToken", "vault", "quoteToken()", nil) ||
		p.read("redemptionEscrow", "quoteToken()") != p.at["paymentToken"] {
		return false
	}
	if _, ok := p.number("supplyController", "auditorChangeDelay()"); !ok {
		return false
	}
	// Only this strategy has a pricer; the one with a feed answers the same price getters
	if reply := p.r.Call(p.at["strategy"], "PRICER_ROLE()"); reply.OK() {
		p.fixed = common.BytesToHash(reply.Output) == roleHash(pricer)
	}
	if p.Distributor != (common.Address{}) {
		p.at["incomeDistributor"] = p.Distributor
		if p.read("incomeDistributor", "token()") != p.at["token"] || p.read("incomeDistributor", "vault()") != p.at["vault"] ||
			p.read("incomeDistributor", "quoteToken()") != p.at["paymentToken"] {
			return false
		}
	}
	for contract, to := range map[string]*uint8{"token": &p.decimals, "paymentToken": &p.quoteDecimals} {
		n, ok := p.number(contract, "decimals()")
		if !ok || !n.IsUint64() || n.Uint64() > 36 {
			return false
		}
		*to = uint8(n.Uint64())
	}
	p.state["paymentToken"], p.state["tokenDecimals"], p.state["paymentTokenDecimals"] = p.at["paymentToken"].Hex(), p.decimals, p.quoteDecimals
	return true
}

func (p *project) holds(role string, account common.Address, targets []string) bool {
	for _, t := range targets {
		reply := p.r.Call(p.at[t], "hasRole(bytes32,address)", roleHash(role), account)
		if yes, ok := collect.AsBool(reply.Output); !reply.OK() || !ok || !yes {
			return false
		}
	}
	return true
}

// safe picks the Safe from the settings that may do the action
func (p *project) safe(a action, calls []call) (common.Address, error) {
	var targets []string
	for _, c := range calls {
		if c.contract != "paymentToken" {
			targets = append(targets, c.contract)
		}
	}
	for _, safe := range p.SafeAddresses {
		switch a.role {
		case anyone:
		case incomingAdmin:
			ready := true
			for _, t := range targets {
				reply := p.r.Call(p.at[t], "pendingDefaultAdmin()")
				ready = ready && reply.OK() && len(reply.Output) == 64 && common.BytesToAddress(reply.Output[:32]) == safe
			}
			if !ready {
				continue
			}
		default:
			if !p.holds(a.role, safe, targets) {
				continue
			}
		}
		threshold := p.r.Call(safe, "getThreshold()")
		if n, ok := collect.AsUint64(threshold.Output); !threshold.OK() || !ok || n == 0 {
			return safe, failure("not_a_safe", fmt.Sprintf("%s from the settings is not a Safe.", safe), "The owner of this server has to correct safes in the settings.")
		} else if n == 1 {
			p.warnings = append(p.warnings, "This Safe needs only one signature.")
		}
		return safe, p.r.Err()
	}
	if err := p.r.Err(); err != nil {
		return common.Address{}, err
	}
	return common.Address{}, failure("no_role", "No Safe in the settings has the needed role: "+a.role+".", "Check with inspect_token who has the role. The owner of this server can add a Safe to the settings.")
}

func (s *Server) prepare(ctx context.Context, in prepareIn) (out prepareOut, err error) {
	a, err := find(in.Action)
	if err != nil {
		return out, err
	}
	if err := a.check(in.Params); err != nil {
		return out, err
	}
	p, err := s.open(ctx, in.Project)
	if err != nil {
		return out, err
	}
	title, summary, calls, err := a.build(p, in.Params)
	if nodeErr := p.r.Err(); nodeErr != nil {
		return out, nodeErr
	} else if err != nil {
		return out, err
	}
	safe, err := p.safe(a, calls)
	if err != nil {
		return out, err
	}
	out = prepareOut{Project: p.Name, Network: inspect.Name(p.ChainID), ChainID: p.ChainID, Block: p.head.Number, Safe: safe.Hex(), Role: a.role, Summary: summary}
	var batch []safebatch.Call
	fails := false
	for _, c := range calls {
		data, err := c.encode()
		if err != nil {
			return out, err
		}
		to, trial := p.at[c.contract], "not_tried"
		if !c.after {
			if trial = "passes"; p.r.CallFrom(safe, to, data).Reverted {
				trial, fails = "fails", true
			}
		}
		batch = append(batch, safebatch.Call{To: to, Data: data})
		if c.arguments == nil {
			c.arguments = []argument{}
		}
		out.Calls = append(out.Calls, preparedCall{c.contract, to.Hex(), c.function, c.arguments, trial})
	}
	if p.need != nil {
		if own, ok := p.number("paymentToken", "balanceOf(address)", safe); !ok || own.Cmp(p.need) < 0 {
			p.warnings = append(p.warnings, "The Safe does not have enough payment tokens for this now.")
		}
	}
	if err := p.r.Err(); err != nil {
		return out, err
	}
	if paused, _ := p.number("token", "paused()"); paused != nil && paused.Sign() != 0 {
		p.state["paused"] = true
		if len(calls) > 1 && calls[1].after {
			p.warnings = append(p.warnings, "The project is paused, so the contract refuses this batch until it is unpaused.")
		}
	}
	if err := p.r.Err(); err != nil {
		return out, err
	}
	if fails {
		p.warnings = append(p.warnings, "The contract refuses this call now. A delay may not be over, the project may be paused or not paused, or a value may be wrong. Find out why before anyone signs.")
	}
	out.Warnings = append([]string{}, p.warnings...)
	if out.Batch, err = safebatch.New(p.ChainID, safe, title, batch, time.Now()); err != nil {
		return out, err
	}
	out.FileName = out.Batch.FileName()
	out.State, err = block("chain", p.state)
	return out, err
}
