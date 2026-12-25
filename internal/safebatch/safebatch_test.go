package safebatch

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
)

// The vector is from the tests of @morpho-labs/gnosis-tx-builder 2.0.0
func TestReferenceChecksum(t *testing.T) {
	const batch = `{"version":"1.0","chainId":"1","createdAt":1665179771184,"meta":{"name":"Transactions Batch",
"checksum":"0x0e8bc7db05f5d3272681a16a52c08de6f1400b8afd76d332e771e5473bcca49e","description":"Created from @morpho-labs/gnosis-tx-builder",
"txBuilderVersion":"1.10.0","createdFromSafeAddress":"0x0000000000000000000000000000000000000000","createdFromOwnerAddress":""},
"transactions":[{"to":"0x0000000000000000000000000000000000000000","value":"1000000000000000000","data":"0x"}]}`
	got, err := Checksum([]byte(batch))
	if err != nil || got != "0x0e8bc7db05f5d3272681a16a52c08de6f1400b8afd76d332e771e5473bcca49e" {
		t.Fatal(got, err)
	}
}

func TestNew(t *testing.T) {
	safe := common.HexToAddress("0x9a7F3dfDEeBb51eAbBbA3c8eCCf8cF2a983A1C72")
	b, err := New(31337, safe, "Pause trading", []Call{{common.HexToAddress("0xaa"), []byte{0x84, 0x56, 0xcb, 0x59}}}, time.UnixMilli(1))
	if err != nil {
		t.Fatal(err)
	}
	if b.FileName() != "safe-batch-chain31337-pause-trading-1.json" {
		t.Error(b.FileName())
	}
	want := b.Meta.Checksum
	b.Meta.Name = "Renamed"
	raw, _ := json.Marshal(b)
	if got, _ := Checksum(raw); got != want {
		t.Error("another name changes the checksum")
	}
	b.Transactions[0].Value = "1"
	raw, _ = json.Marshal(b)
	if got, _ := Checksum(raw); got == want {
		t.Error("another value keeps the checksum")
	}
}
