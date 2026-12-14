package chain

import (
	"encoding/json"
	"os"
	"testing"
)

func TestParseEVMBlockFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/eth_block.json")
	if err != nil {
		t.Fatal(err)
	}
	var hdr rawHeader
	if err := json.Unmarshal(raw, &hdr); err != nil {
		t.Fatal(err)
	}

	blk := parseEVMBlock("eth", hdr)

	if blk.Height == 0 {
		t.Fatal("height = 0")
	}
	if blk.TS == 0 {
		t.Fatal("timestamp = 0")
	}
	if blk.TxCount != len(hdr.Transactions) {
		t.Fatalf("txCount = %d, want %d", blk.TxCount, len(hdr.Transactions))
	}
	if blk.VolumeNative <= 0 {
		t.Fatalf("volume = %v", blk.VolumeNative)
	}
	if blk.ActiveAddr <= 0 {
		t.Fatalf("activeAddr = %d", blk.ActiveAddr)
	}
	if len(blk.Txs) == 0 {
		t.Fatal("không có tx nào để phân tích whale")
	}
	for _, tx := range blk.Txs {
		if tx.Amount <= 0 {
			t.Fatalf("tx %s amount = %v", tx.Hash, tx.Amount)
		}
		if tx.Hash == "" || tx.From == "" {
			t.Fatalf("tx thiếu hash/from: %+v", tx)
		}
	}
}

func TestParseBTCBlockFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/btc_block.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Header rawBlock         `json:"header"`
		Pages  [][]rawEsploraTx `json:"pages"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}

	blk := parseBTCBlock(f.Header, f.Pages)
	if blk.Height == 0 || blk.TS == 0 {
		t.Fatalf("header không parse được: %+v", blk)
	}
	if blk.VolumeNative <= 0 {
		t.Fatalf("adjusted volume = %v", blk.VolumeNative)
	}
	if blk.FeesNative <= 0 {
		t.Fatalf("fees = %v", blk.FeesNative)
	}

	var rawVol float64
	for _, page := range f.Pages {
		for _, tx := range page {
			for _, v := range tx.Vout {
				if v.Type != "op_return" {
					rawVol += float64(v.Value) / 1e8
				}
			}
		}
	}
	if blk.VolumeNative >= rawVol {
		t.Fatalf("adjusted (%v) phải nhỏ hơn raw (%v) — change output chưa bị loại",
			blk.VolumeNative, rawVol)
	}
	t.Logf("raw=%.4f BTC adjusted=%.4f BTC (giảm %.1f%%)",
		rawVol, blk.VolumeNative, 100*(1-blk.VolumeNative/rawVol))
}

// TestAdjustedVolumeChangeOutput là test chính xác cho heuristic change:
// output quay lại địa chỉ input phải bị loại, OP_RETURN phải bị loại.
func TestAdjustedVolumeChangeOutput(t *testing.T) {
	tx := rawEsploraTx{
		TxID: "abc",
		Vin: []rawVin{
			{Prevout: &rawVout{Addr: "alice", Value: 100_000_000}},
		},
		Vout: []rawVout{
			{Addr: "bob", Value: 30_000_000},
			{Addr: "alice", Value: 69_900_000, Type: "witness_v0_keyhash"}, // change
			{Addr: "", Value: 0, Type: "op_return"},                        // OP_RETURN
		},
		Fee: 100_000,
	}

	got := adjustedVolume(tx)
	want := 0.3 // chỉ 30,000,000 sat = 0.3 BTC
	if diff := got - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("adjustedVolume = %v, want %v", got, want)
	}
}

func TestHexHelpers(t *testing.T) {
	if n := hexToInt64("0x10"); n != 16 {
		t.Fatalf("hexToInt64 = %d", n)
	}
	if f := hexToFloat("0xde0b6b3a7640000"); f != 1e18 {
		t.Fatalf("hexToFloat = %v", f)
	}
	if s := hexOf(0x84cd2d); s != "0x84cd2d" {
		t.Fatalf("hexOf = %s", s)
	}
}

func TestDormantDays(t *testing.T) {
	// 144 block/ngày: cách nhau 144*400 block = 400 ngày.
	if got := dormantDays(1_000_000, 1_000_000-144*400); got != 400 {
		t.Fatalf("dormantDays = %v, want 400", got)
	}
	if got := dormantDays(100, 0); got != 0 {
		t.Fatalf("prevHeight=0 (chưa confirm) phải ra 0, got %v", got)
	}
	if got := dormantDays(100, 100); got != 0 {
		t.Fatalf("cùng block phải ra 0, got %v", got)
	}
}

func TestParseBTCBlockPrevTxID(t *testing.T) {
	tx := rawEsploraTx{
		TxID: "child",
		Vin:  []rawVin{{TxID: "parent", Prevout: &rawVout{Addr: "alice", Value: 100_000_000}}},
		Vout: []rawVout{{Addr: "bob", Value: 99_000_000}},
	}
	if got := firstInputTxID(tx); got != "parent" {
		t.Fatalf("firstInputTxID = %q, want parent", got)
	}
}
