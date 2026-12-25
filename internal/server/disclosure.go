package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/devlab-rwa/rwa-disclosure/pkg/disclosure"
	"github.com/devlab-rwa/rwa-inspect/pkg/collect"
	"github.com/devlab-rwa/rwa-inspect/pkg/engine"
	"github.com/devlab-rwa/rwa-mcp/internal/cli/inspect"
	"github.com/ethereum/go-ethereum/common"
	"github.com/google/jsonschema-go/jsonschema"
)

type disclosureIn struct {
	Network string `json:"network" jsonschema:"name of the network, such as ethereum or base, or its chain ID"`
	Token   string `json:"token" jsonschema:"address of the token"`
}

type check struct {
	State  string `json:"state" jsonschema:"confirmed, not_found or undetermined"`
	Reason string `json:"reason"`
}

type disclosureOut struct {
	Network      string `json:"network"`
	ChainID      uint64 `json:"chainId"`
	Token        string `json:"token"`
	Block        uint64 `json:"block"`
	Status       string `json:"status" jsonschema:"found: a valid document about this token; invalid: the document breaks the format or is about another token; not_downloaded: there is a link but no document; none: the token has no link"`
	Signed       bool   `json:"signed" jsonschema:"the document has a signature; see signature for the check"`
	Signature    *check `json:"signature,omitempty" jsonschema:"whether the named signer signed the document"`
	Authority    *check `json:"authority,omitempty" jsonschema:"whether the signer controls the token"`
	Explanation  string `json:"explanation"`
	Link         *Block `json:"link,omitempty"`
	DocumentHash string `json:"documentHash,omitempty" jsonschema:"SHA-256 of the downloaded file"`
	Document     *Block `json:"document,omitempty"`
}

type validateIn struct {
	Document any `json:"document" jsonschema:"the disclosure or the signed file, as a JSON object or as its text"`
}

type validateOut struct {
	Valid       bool   `json:"valid"`
	Signed      bool   `json:"signed"`
	Signature   *check `json:"signature,omitempty" jsonschema:"checked without a network, so a signature of a contract stays undetermined"`
	ContentHash string `json:"contentHash,omitempty" jsonschema:"hash the issuer signs"`
	Report      *Block `json:"report"`
}

var documentSchema = object("Problems of the document, and the document itself in the rwa-disclosure format when it is valid", map[string]*jsonschema.Schema{
	"problems": text("What breaks the format"), "contentHash": text("Hash the issuer signs"), "disclosure": object("Statements of the issuer", nil),
})

func (s *Server) addDisclosure() {
	add(s, "get_disclosure", "Get the issuer's disclosure",
		"Reads the disclosure link of a token, downloads the document over https and checks its format, its signature and whether the signer "+
			"controls the token. It does not check whether the statements are true.",
		map[string]*jsonschema.Schema{"link": object("Link that the token gives", map[string]*jsonschema.Schema{"uri": text("Address of the document")}), "document": documentSchema},
		s.getDisclosure)
	add(s, "validate_disclosure", "Validate a disclosure",
		"Checks a disclosure document against the rwa-disclosure format, without a network. It does not check whether the statements are true.",
		map[string]*jsonschema.Schema{"report": object("Result of the check", map[string]*jsonschema.Schema{
			"problems": text("What breaks the format"), "subject": object("Token the document is about", nil)})},
		s.validateDisclosure)
}

// parse reads a signed or an unsigned document
func parse(raw []byte) (*disclosure.Document, *disclosure.Signed, error) {
	var form struct {
		Proof json.RawMessage `json:"proof"`
	}
	if json.Unmarshal(raw, &form) == nil && form.Proof != nil {
		signed, err := disclosure.ParseSigned(raw)
		if err != nil {
			return nil, nil, err
		}
		return signed.Document, signed, nil
	}
	doc, err := disclosure.Parse(raw)
	return doc, nil, err
}

func outcome(c disclosure.Check) *check { return &check{string(c.State), c.Reason} }

func (s *Server) getDisclosure(ctx context.Context, in disclosureIn) (out disclosureOut, err error) {
	token, err := address("token", in.Token)
	if err != nil {
		return out, err
	}
	n, err := s.node(in.Network)
	if err != nil {
		return out, err
	}
	r, head, err := n.at(ctx)
	if err != nil {
		return out, err
	}
	out = disclosureOut{Network: inspect.Name(n.chainID), ChainID: n.chainID, Token: token.Hex(), Block: head.Number}
	code, _ := r.Code(token)
	reply := r.Call(token, "disclosureURI()")
	if err := r.Err(); err != nil {
		return out, err
	}
	if len(code) == 0 {
		return out, engine.ErrNoContract
	}
	uri := ""
	if reply.OK() && len(reply.Output) >= 64 {
		uri, _ = collect.AsString(reply.Output)
	}
	if uri == "" {
		out.Status, out.Explanation = "none", "The token gives no disclosure link. The issuer can publish a document in another place."
		return out, nil
	}
	if out.Link, err = block("chain", map[string]string{"uri": limit(uri, 2000)}); err != nil {
		return out, err
	}
	if !s.config.Download() {
		out.Status, out.Explanation = "not_downloaded", "Downloads are turned off in the settings of this server."
		return out, nil
	}
	raw, err := s.fetch(ctx, uri)
	if err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		// Messages of Fetch are fixed texts
		out.Status, out.Explanation = "not_downloaded", "The document was not downloaded: "+err.Error()+"."
		return out, nil
	}
	sum := sha256.Sum256(raw)
	out.DocumentHash = "sha256:" + hex.EncodeToString(sum[:])
	doc, signed, err := parse(raw)
	if err != nil {
		out.Status, out.Explanation = "invalid", "The document breaks the rwa-disclosure format, so nothing in it was checked."
		out.Document, err = block("document", map[string]string{"problems": limit(err.Error(), 5000)})
		return out, err
	}
	d := doc.Disclosure
	if out.Document, err = block("document", map[string]any{"contentHash": doc.ContentHashString(), "disclosure": json.RawMessage(doc.Canonical())}); err != nil {
		return out, err
	}
	out.Signed = signed != nil
	if d.Subject.ChainID != n.chainID || common.HexToAddress(d.Subject.Token) != token {
		out.Status, out.Explanation = "invalid", "The document is about another token. Its signature was not checked."
		return out, nil
	}
	out.Status = "found"
	if signed == nil {
		out.Explanation = "The document is not signed: anyone who controls the link can change it."
		return out, nil
	}
	backend, err := disclosure.NewHTTPBackend(n.endpoint)
	if err != nil {
		return out, err
	}
	res, err := signed.Verify(ctx, backend)
	if err != nil {
		return out, err
	}
	out.Signature, out.Authority = outcome(res.Signature), outcome(res.Authority)
	switch {
	case res.Signature.State != disclosure.Confirmed:
		out.Explanation = "The signature is not confirmed, so the document cannot be attributed to the signer."
	case res.Authority.State != disclosure.Confirmed:
		out.Explanation = "The signature is valid, but it is not confirmed that the signer controls the token."
	default:
		out.Explanation = "The document is signed by an address that controls the token. Whether the statements are true was not checked."
	}
	return out, nil
}

func (s *Server) validateDisclosure(ctx context.Context, in validateIn) (out validateOut, err error) {
	// Decoding would lose a key that is there twice
	var given struct{ Document json.RawMessage }
	arguments, _ := ctx.Value(rawArguments{}).(json.RawMessage)
	if err := json.Unmarshal(arguments, &given); err != nil {
		return out, err
	}
	raw := []byte(given.Document)
	if text, ok := in.Document.(string); ok {
		raw = []byte(text)
	}
	if len(raw) > disclosure.MaxFileBytes {
		return out, failure("too_large", "The document is larger than 1 MiB.", "The format does not allow larger documents.")
	}
	doc, signed, err := parse(raw)
	if err != nil {
		out.Report, err = block("document", map[string]string{"problems": limit(err.Error(), 5000)})
		return out, err
	}
	out.Valid, out.Signed, out.ContentHash = true, signed != nil, doc.ContentHashString()
	if signed != nil {
		res, err := signed.Verify(ctx, nil)
		if err != nil {
			return out, err
		}
		out.Signature = outcome(res.Signature)
	}
	out.Report, err = block("document", map[string]any{"subject": doc.Disclosure.Subject})
	return out, err
}
