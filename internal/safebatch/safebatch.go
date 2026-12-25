// Package safebatch writes files for the Safe Transaction Builder the way the rwa-platform-evm console does
package safebatch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

// Batch is a file in the Transaction Builder format 1.0
type Batch struct {
	Version      string        `json:"version"`
	ChainID      string        `json:"chainId"`
	CreatedAt    int64         `json:"createdAt"`
	Meta         Meta          `json:"meta"`
	Transactions []Transaction `json:"transactions"`
}

// Meta names the batch and holds its checksum
type Meta struct {
	Name                   string `json:"name"`
	Description            string `json:"description"`
	CreatedFromSafeAddress string `json:"createdFromSafeAddress"`
	Checksum               string `json:"checksum,omitempty"`
}

// Transaction is one call without value
type Transaction struct {
	To    string `json:"to"`
	Value string `json:"value"`
	Data  string `json:"data"`
}

// Call is a contract and its call data
type Call struct {
	To   common.Address
	Data []byte
}

// New builds a batch with its checksum
func New(chainID uint64, safe common.Address, name string, calls []Call, now time.Time) (*Batch, error) {
	b := &Batch{
		Version: "1.0", ChainID: strconv.FormatUint(chainID, 10), CreatedAt: now.UnixMilli(),
		Meta: Meta{
			Name:                   name,
			Description:            fmt.Sprintf("%s: %d transaction(s) for Safe %s on chain %d", name, len(calls), safe, chainID),
			CreatedFromSafeAddress: safe.Hex(),
		},
	}
	for _, c := range calls {
		b.Transactions = append(b.Transactions, Transaction{c.To.Hex(), "0", hexutil.Encode(c.Data)})
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	b.Meta.Checksum, err = Checksum(raw)
	return b, err
}

var other = regexp.MustCompile("[^a-z0-9]+")

// FileName is the name the console gives to the file
func (b *Batch) FileName() string {
	return fmt.Sprintf("safe-batch-chain%s-%s-%d.json", b.ChainID, other.ReplaceAllString(strings.ToLower(b.Meta.Name), "-"), b.CreatedAt)
}

// Checksum is the hash that the Transaction Builder compares on import
func Checksum(batch []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(batch))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	if meta, ok := v["meta"].(map[string]any); ok {
		meta["name"] = nil
		delete(meta, "checksum")
	}
	var out bytes.Buffer
	if err := serialize(&out, v); err != nil {
		return "", err
	}
	return crypto.Keccak256Hash(out.Bytes()).Hex(), nil
}

func serialize(out *bytes.Buffer, v any) error {
	switch v := v.(type) {
	case []any:
		out.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := serialize(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
		return nil
	case map[string]any:
		keys := slices.Sorted(maps.Keys(v))
		out.WriteByte('{')
		if err := plain(out, keys); err != nil {
			return err
		}
		for _, k := range keys {
			if err := serialize(out, v[k]); err != nil {
				return err
			}
			out.WriteByte(',')
		}
		out.WriteByte('}')
		return nil
	}
	return plain(out, v)
}

func plain(out *bytes.Buffer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	out.Truncate(out.Len() - 1) // the newline
	return nil
}
