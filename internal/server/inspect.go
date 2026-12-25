package server

import (
	"context"

	"github.com/devlab-rwa/rwa-inspect/pkg/engine"
	"github.com/devlab-rwa/rwa-mcp/internal/cli/inspect"
	"github.com/devlab-rwa/rwa-mcp/internal/modules"
	"github.com/google/jsonschema-go/jsonschema"
)

type inspectIn struct {
	Network         string  `json:"network" jsonschema:"name of the network, such as ethereum or base, or its chain ID"`
	Token           string  `json:"token" jsonschema:"address of the token"`
	Block           *uint64 `json:"block,omitempty" jsonschema:"block to read; the last finalized one by default"`
	IncludeEvidence bool    `json:"includeEvidence,omitempty" jsonschema:"add the chain reads behind every answer; makes the report several times longer"`
}

type inspectOut struct {
	Network string `json:"network"`
	ChainID uint64 `json:"chainId"`
	Token   string `json:"token"`
	Block   uint64 `json:"block"`
	Report  *Block `json:"report"`
}

func (s *Server) addInspect() {
	add(s, "inspect_token", "Inspect a token",
		"Shows who can mint, burn, pause, freeze, seize and upgrade a token on an EVM chain, and what stands behind these addresses: "+
			"a Safe, a timelock or a single key. Reads the chain at one block. Can take a few minutes with a free node.",
		map[string]*jsonschema.Schema{"report": object("Report in the format rwa-inspect/report/v0; evidence is left out unless you ask for it", map[string]*jsonschema.Schema{
			"subject":               object("Name, symbol, supply, block and pause state of the token", nil),
			"standards":             list("Recognized standards with a status"),
			"controls":              list("Actions with their status, holders and delay"),
			"roles":                 list("AccessControl roles with their members"),
			"upgradeability":        object("Whether and by whom the code can be replaced", nil),
			"dependencies":          list("Price feeds and other contracts the token depends on"),
			"disclosure":            object("Link to the issuer's disclosure, if the token has one", nil),
			"unrecognizedFunctions": {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "Selectors without a known name"},
			"limitations":           {Type: "array", Items: &jsonschema.Schema{Type: "string"}, Description: "What this report could not find out"},
		})}, s.inspect)
}

func (s *Server) inspect(ctx context.Context, in inspectIn) (out inspectOut, err error) {
	token, err := address("token", in.Token)
	if err != nil {
		return out, err
	}
	n, err := s.node(in.Network)
	if err != nil {
		return out, err
	}
	rep, err := engine.Inspect(ctx, n.backend, engine.Options{Token: token, ChainID: n.chainID, Block: in.Block, Version: modules.Version("rwa-inspect")})
	if err != nil {
		return out, err
	}
	var drop []string
	if !in.IncludeEvidence {
		drop = []string{"evidence"}
	}
	out = inspectOut{Network: inspect.Name(n.chainID), ChainID: n.chainID, Token: token.Hex(), Block: rep.Subject.Block}
	out.Report, err = block("chain", rep, drop...)
	return out, err
}
