package stablecoin

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"
)

// fakeSampler trả cung theo kịch bản để test toán delta mà không cần mạng.
type fakeSampler struct {
	values map[string][]float64 // symbol -> các giá trị kế tiếp
	idx    map[string]int
	tokens map[string]string // address -> symbol
}

func (f *fakeSampler) TotalSupply(_ context.Context, token string, _ int) (float64, error) {
	sym := f.tokens[token]
	i := f.idx[sym]
	if i >= len(f.values[sym]) {
		i = len(f.values[sym]) - 1
	}
	f.idx[sym] = i + 1
	return f.values[sym][i], nil
}

func newFake(values map[string][]float64) *fakeSampler {
	return &fakeSampler{
		values: values,
		idx:    map[string]int{},
		tokens: map[string]string{
			"0xdac17f958d2ee523a2206206994597c13d831ec7": "USDT",
			"0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48": "USDC",
		},
	}
}

func newTracker(f *fakeSampler) *Tracker {
	return &Tracker{
		src:     f,
		tokens:  []Token{{Symbol: "USDT", Address: "0xdac17f958d2ee523a2206206994597c13d831ec7", Decimals: 6}},
		http:    nil,
		samples: make(map[string][]sample),
		llama:   make(map[string]llamaInfo),
		lastErr: make(map[string]string),
	}
}

func TestMintAndBurnEvents(t *testing.T) {
	f := newFake(map[string][]float64{"USDT": {
		100_000_000_000, // baseline
		100_100_000_000, // mint 100M
		100_099_000_000, // burn 1M
		100_099_000_050, // +50 → dưới ngưỡng, không báo
	}})
	trk := newTracker(f)

	var got []Event
	trk.OnEvent(func(ev Event) { got = append(got, ev) })

	trk.readAll(context.Background()) // baseline: chưa có mẫu trước → không event
	trk.readAll(context.Background()) // mint
	trk.readAll(context.Background()) // burn
	trk.readAll(context.Background()) // nhiễu

	if len(got) != 2 {
		t.Fatalf("số event = %d, want 2 (%+v)", len(got), got)
	}
	if got[0].Amount != 100_000_000 || got[0].USD <= 0 {
		t.Fatalf("mint sai: %+v", got[0])
	}
	if got[1].Amount != -1_000_000 {
		t.Fatalf("burn sai: %+v", got[1])
	}
	if got[0].TS == 0 || got[0].Supply <= 0 {
		t.Fatalf("event thiếu ts/supply: %+v", got[0])
	}
}

func TestSmallDeltaIgnored(t *testing.T) {
	f := newFake(map[string][]float64{"USDT": {1e11, 1e11 + 1_000}})
	trk := newTracker(f)
	var n int
	trk.OnEvent(func(Event) { n++ })
	trk.readAll(context.Background())
	trk.readAll(context.Background())
	if n != 0 {
		t.Fatalf("delta 1k USD không được tạo event, got %d", n)
	}
	// Nhưng vẫn phải ghi mẫu để tính change1h.
	if got := trk.Snapshot(); len(got) != 1 || got[0].Supply != 1e11+1_000 {
		t.Fatalf("snapshot sai: %+v", got)
	}
}

func TestChange1hUsesClosestSample(t *testing.T) {
	trk := newTracker(newFake(map[string][]float64{"USDT": {1}}))
	now := time.Now().UnixMilli()

	// 2 giờ trước: 100 tỉ; 30 phút trước: 101 tỉ; bây giờ: 101.5 tỉ.
	trk.samples["USDT"] = []sample{
		{ts: now - 2*3_600_000, supply: 100e9},
		{ts: now - 30*60_000, supply: 101e9},
		{ts: now, supply: 101.5e9},
	}

	got := trk.Snapshot()
	if len(got) != 1 {
		t.Fatalf("snapshot = %+v", got)
	}
	// So với mốc <= now-1h ⇒ 100 tỉ, nên change = 1.5 tỉ.
	if math.Abs(got[0].Change1h-1.5e9) > 1 {
		t.Fatalf("change1h = %v, want 1.5e9", got[0].Change1h)
	}
}

func TestLlamaFixtureDeltas(t *testing.T) {
	raw, err := os.ReadFile("testdata/llama.json")
	if err != nil {
		t.Fatal(err)
	}
	var body llamaResp
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}

	trk := &Tracker{
		tokens:  DefaultTokens,
		samples: map[string][]sample{"USDT": {{ts: time.Now().UnixMilli(), supply: 1e11}}},
		llama:   map[string]llamaInfo{},
		lastErr: map[string]string{},
	}
	trk.applyLlama(body)

	coins := trk.Snapshot()
	if len(coins) != 2 {
		t.Fatalf("coins = %d", len(coins))
	}
	bySym := map[string]Supply{}
	for _, c := range coins {
		bySym[c.Symbol] = c
	}
	usdt := bySym["USDT"]
	if usdt.Total <= 0 {
		t.Fatalf("USDT total = %v", usdt.Total)
	}
	// Fixture được chụp cùng ngày: 24h phải là số âm (đã kiểm tra lúc capture).
	if usdt.Change24h >= 0 {
		t.Fatalf("USDT change24h = %v, kỳ vọng âm theo fixture", usdt.Change24h)
	}
	if usdt.Change24h == usdt.Change7d {
		t.Fatalf("change24h và change7d không được trùng nhau")
	}
	if usdt.Price <= 0 || usdt.Price > 1.05 {
		t.Fatalf("price USDT = %v", usdt.Price)
	}
	if usdt.Source != "onchain+defillama" {
		t.Fatalf("source = %s", usdt.Source)
	}
	// Cung on-chain trong test là 100 tỉ < tổng thật ⇒ không được cảnh báo sai.
	if h := trk.Health(); len(h) != 0 {
		t.Fatalf("health lạ: %v", h)
	}
}

func TestSampleRingBounded(t *testing.T) {
	trk := newTracker(newFake(map[string][]float64{"USDT": {1}}))
	for i := 0; i < maxSamples+50; i++ {
		trk.observe("USDT", float64(1e9+i), int64(i))
	}
	if n := len(trk.samples["USDT"]); n != maxSamples {
		t.Fatalf("ring = %d, want %d", n, maxSamples)
	}
	// Mẫu cũ nhất phải bị cắt, không phải mẫu mới.
	last := trk.samples["USDT"][len(trk.samples["USDT"])-1]
	if last.ts != int64(maxSamples+49) {
		t.Fatalf("mẫu cuối ts = %d", last.ts)
	}
}
