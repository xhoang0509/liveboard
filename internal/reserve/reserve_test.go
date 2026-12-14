package reserve

import (
	"context"
	"errors"
	"testing"

	"liveboard/internal/labels"
)

// fakeSampler trả số dư theo kịch bản từng địa chỉ: mỗi lần gọi lấy phần tử
// kế tiếp trong hàng đợi của địa chỉ đó.
type fakeSampler struct {
	seq map[string][]float64
	idx map[string]int
	err map[string]error
}

func (f *fakeSampler) Balance(_ context.Context, addr string) (float64, error) {
	if e, ok := f.err[addr]; ok {
		return 0, e
	}
	if f.idx == nil {
		f.idx = make(map[string]int)
	}
	q := f.seq[addr]
	if len(q) == 0 {
		return 0, nil
	}
	i := f.idx[addr]
	if i >= len(q) {
		i = len(q) - 1
	}
	f.idx[addr] = i + 1
	return q[i], nil
}

func testLabels() []labels.Label {
	return []labels.Label{
		{Addr: "0xb1", Chain: "eth", Entity: "binance", Kind: "exchange"},
		{Addr: "0xb2", Chain: "eth", Entity: "binance", Kind: "exchange"},
		{Addr: "0xc1", Chain: "eth", Entity: "coinbase", Kind: "exchange"},
		{Addr: "0xrouter", Chain: "eth", Entity: "uniswap", Kind: "defi"},  // không theo dõi
		{Addr: "0xbsc", Chain: "bsc", Entity: "binance", Kind: "exchange"}, // chưa hỗ trợ
	}
}

func TestReserveSumsByEntityAndDelta(t *testing.T) {
	f := &fakeSampler{seq: map[string][]float64{
		"0xb1": {100, 80},
		"0xb2": {50, 40},
		"0xc1": {10, 10},
	}}
	trk := NewTracker(f, testLabels())
	if trk.Groups() != 2 {
		t.Fatalf("groups = %d, want 2 (binance + coinbase)", trk.Groups())
	}

	const hour = int64(3_600_000)
	trk.pollRound(context.Background(), 1_700_000_000_000)
	trk.pollRound(context.Background(), 1_700_000_000_000+2*hour)

	snap := trk.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	// Sắp xếp theo số dư giảm dần: binance 150 -> 120 đứng trước coinbase 10.
	bin := snap[0]
	if bin.Entity != "binance" || bin.BalanceNative != 120 || bin.Wallets != 2 {
		t.Fatalf("binance sai: %+v", bin)
	}
	if !bin.Has1h {
		t.Fatalf("phải có mốc 1h sau 2 giờ dữ liệu: %+v", bin)
	}
	// Mốc <= now-1h gần nhất là mẫu đầu (150) ⇒ delta = 120-150 = -30.
	if bin.Delta1h != -30 {
		t.Fatalf("delta1h = %v, want -30", bin.Delta1h)
	}
	if bin.Has24h {
		t.Fatalf("chưa đủ 24h không được báo has24h")
	}
	// Coinbase không đổi.
	if snap[1].Entity != "coinbase" || snap[1].Delta1h != 0 {
		t.Fatalf("coinbase sai: %+v", snap[1])
	}
}

func TestReserveKeepsLastBalanceOnError(t *testing.T) {
	f := &fakeSampler{
		seq: map[string][]float64{"0xb1": {100}, "0xb2": {50}, "0xc1": {7}},
		err: map[string]error{},
	}
	trk := NewTracker(f, testLabels())
	trk.pollRound(context.Background(), 1000)

	// Vòng 2: 0xb2 lỗi ⇒ dùng số dư cũ 50 thay vì tụt về 0.
	f.err["0xb2"] = errors.New("rpc down")
	f.seq["0xb1"] = []float64{90}
	trk.pollRound(context.Background(), 2000)

	snap := trk.Snapshot()
	if len(snap) == 0 || snap[0].BalanceNative != 140 {
		t.Fatalf("binance phải giữ 90+50=140, got %+v", snap)
	}
	if h := trk.Health(); h["0xb2"] == "" {
		t.Fatalf("health phải ghi lỗi 0xb2: %v", h)
	}
}

func TestReserveEmptyBeforeFirstPoll(t *testing.T) {
	trk := NewTracker(&fakeSampler{seq: map[string][]float64{}}, testLabels())
	if snap := trk.Snapshot(); len(snap) != 0 {
		t.Fatalf("chưa poll không được có snapshot: %+v", snap)
	}
}
