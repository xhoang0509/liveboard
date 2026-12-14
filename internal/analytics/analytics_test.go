package analytics

import (
	"context"
	"testing"
	"time"

	"liveboard/internal/chain"
	"liveboard/internal/labels"
)

type fakeSource struct {
	c, s  string
	floor float64
}

func (f fakeSource) Chain() string     { return f.c }
func (f fakeSource) Symbol() string    { return f.s }
func (f fakeSource) FloorUSD() float64 { return f.floor }
func (f fakeSource) Run(context.Context) <-chan chain.Block {
	return make(chan chain.Block)
}

func newTestTracker() *Tracker {
	l := labels.From([]labels.Label{
		{Addr: "0xexchange", Chain: "eth", Name: "Binance 14", Entity: "binance", Kind: "exchange", Confidence: 0.9},
		{Addr: "0xrouter", Chain: "eth", Name: "Uniswap V2", Entity: "uniswap", Kind: "defi", Confidence: 0.99},
	})
	t := NewTracker(l, func(sym string) float64 { return 1000 }) // 1 ETH = $1000
	t.Register(fakeSource{c: "eth", s: "ETH", floor: 1_000_000})
	return t
}

func TestWhaleOnlyAboveFloor(t *testing.T) {
	trk := newTestTracker()
	blk := chain.Block{
		Chain: "eth", Height: 1, TS: 1_700_000_000_000, TxCount: 10, VolumeNative: 3000,
		Txs: []chain.Tx{
			{Hash: "small", From: "0xa", To: "0xb", Amount: 10},   // $10k
			{Hash: "large", From: "0xa", To: "0xb", Amount: 2000}, // $2M
		},
	}

	got := trk.Observe(blk)
	if len(got) != 1 {
		t.Fatalf("số whale = %d, want 1 (%+v)", len(got), got)
	}
	if got[0].Hash != "large" {
		t.Fatalf("whale sai: %s", got[0].Hash)
	}
	if got[0].USD != 2_000_000 {
		t.Fatalf("usd = %v", got[0].USD)
	}
	if got[0].Kind != "transfer" {
		t.Fatalf("kind = %s", got[0].Kind)
	}
}

func TestWhaleDedupe(t *testing.T) {
	trk := newTestTracker()
	blk := chain.Block{
		Chain: "eth", Height: 1, TS: 1_700_000_000_000, TxCount: 1,
		Txs: []chain.Tx{{Hash: "same", From: "0xa", To: "0xb", Amount: 5000}},
	}
	if n := len(trk.Observe(blk)); n != 1 {
		t.Fatalf("lần đầu phải có 1 whale, got %d", n)
	}
	// Cùng hash (mempool rồi confirm) không được báo lại.
	if n := len(trk.Observe(blk)); n != 0 {
		t.Fatalf("lần hai phải dedupe, got %d", n)
	}
}

func TestClassifyDirection(t *testing.T) {
	cases := []struct {
		name string
		w    Whale
		want string
		conf float64
	}{
		{
			name: "vào sàn",
			w:    Whale{To: Peer{Kind: "exchange", Confidence: 0.9}},
			want: "exchange_in", conf: 0.9,
		},
		{
			name: "ra khỏi sàn",
			w:    Whale{From: Peer{Kind: "exchange", Confidence: 0.85}},
			want: "exchange_out", conf: 0.85,
		},
		{
			name: "vào defi",
			w:    Whale{To: Peer{Kind: "defi", Confidence: 0.99}},
			want: "defi_in", conf: 0.99,
		},
		{
			name: "không nhãn",
			w:    Whale{From: Peer{Addr: "0xa"}, To: Peer{Addr: "0xb"}},
			want: "transfer", conf: 1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k, conf := classify(c.w)
			if k != c.want {
				t.Fatalf("kind = %s, want %s", k, c.want)
			}
			if conf != c.conf {
				t.Fatalf("confidence = %v, want %v", conf, c.conf)
			}
		})
	}
}

func TestNetFlowDirection(t *testing.T) {
	trk := newTestTracker()
	ts := int64(1_700_000_000_000)

	// 100 ETH đi từ ví thường vào sàn -> inflow.
	trk.Observe(chain.Block{
		Chain: "eth", Height: 1, TS: ts, TxCount: 1,
		Txs: []chain.Tx{{Hash: "in", From: "0xuser", To: "0xexchange", Amount: 100, TS: ts}},
	})
	// 40 ETH rời sàn -> outflow.
	trk.Observe(chain.Block{
		Chain: "eth", Height: 2, TS: ts + 12_000, TxCount: 1,
		Txs: []chain.Tx{{Hash: "out", From: "0xexchange", To: "0xuser", Amount: 40, TS: ts + 12_000}},
	})

	flows := trk.Flows("eth")
	if len(flows) != 1 {
		t.Fatalf("flows = %d (%+v)", len(flows), flows)
	}
	f := flows[0]
	if f.Entity != "binance" {
		t.Fatalf("entity = %s", f.Entity)
	}
	if f.Inflow != 100 || f.Outflow != 40 {
		t.Fatalf("in=%v out=%v", f.Inflow, f.Outflow)
	}
	if f.Net != 60 {
		t.Fatalf("net = %v, want 60 (dương = chảy vào sàn)", f.Net)
	}
}

func TestStatsWindows(t *testing.T) {
	trk := newTestTracker()
	now := nowMillis()
	for i := int64(0); i < 5; i++ {
		trk.Observe(chain.Block{
			Chain: "eth", Height: i + 1, TS: now - (4-i)*12_000,
			TxCount: 100, VolumeNative: 50, ActiveAddr: 120, GasGwei: 3,
		})
	}
	st, ok := trk.Snapshot("eth")
	if !ok {
		t.Fatal("không có snapshot")
	}
	if st.TxCount1h != 500 {
		t.Fatalf("txCount1h = %d, want 500", st.TxCount1h)
	}
	if st.VolumeUSD1h != 250_000 { // 5 block * 50 ETH * $1000
		t.Fatalf("volumeUsd1h = %v", st.VolumeUSD1h)
	}
	if st.TxPerSec <= 0 {
		t.Fatalf("txPerSec = %v", st.TxPerSec)
	}
}

func TestMedianAndPercentile(t *testing.T) {
	xs := []float64{1, 2, 3, 4, 100}
	med, ok := median(xs)
	if !ok || med != 3 {
		t.Fatalf("median = %v", med)
	}

	big := make([]float64, 100)
	for i := range big {
		big[i] = float64(i + 1)
	}
	p99, ok := percentile(big, 0.99)
	if !ok {
		t.Fatal("percentile fail")
	}
	if p99 != 99 {
		t.Fatalf("p99 = %v, want 99", p99)
	}
	// percentile cần >= 100 mẫu để tránh nhiễu trên dữ liệu mỏng.
	if _, ok := percentile([]float64{1, 2, 3}, 0.99); ok {
		t.Fatal("percentile phải từ chối khi < 100 mẫu")
	}
}

func nowMillis() int64 { return time.Now().UnixMilli() }

func TestWhaleDormantFlag(t *testing.T) {
	trk := newTestTracker()
	ts := int64(1_700_000_000_000)
	blk := chain.Block{
		Chain: "btc", Height: 800000, TS: ts, TxCount: 1, VolumeNative: 3000,
		Txs: []chain.Tx{
			{Hash: "old", From: "0xa", To: "0xb", Amount: 3000, TS: ts, InputAgeDays: 800},
			{Hash: "new", From: "0xa", To: "0xb", Amount: 3000, TS: ts, InputAgeDays: 30},
		},
	}
	// price fake của tracker là 1000 USD/đơn vị nên 3000 đơn vị = 3M USD (vượt sàn).
	got := trk.Observe(blk)
	if len(got) != 2 {
		t.Fatalf("whales = %d (%+v)", len(got), got)
	}
	if got[0].Hash != "old" || got[0].DormantDays != 800 {
		t.Fatalf("tx cũ phải có dormantDays=800: %+v", got[0])
	}
	if got[1].DormantDays != 0 {
		t.Fatalf("tx mới (<365 ngày) không được gắn dormant: %+v", got[1])
	}
}
