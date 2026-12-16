package perf

import (
	"context"
	"testing"
	"time"

	"liveboard/internal/market"
)

// daily builds one candle per day ending "now", newest last.
func daily(now time.Time, closes []float64) []market.Candle {
	out := make([]market.Candle, 0, len(closes))
	start := now.AddDate(0, 0, -len(closes)+1)
	for i, c := range closes {
		out = append(out, market.Candle{
			Time:  start.AddDate(0, 0, i).Unix(),
			Close: c,
		})
	}
	return out
}

func TestRefsFromUsesCalendarLookback(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	// 400 ngày, giá tăng dần 1..400 -> close của ngày D là D.
	closes := make([]float64, 400)
	for i := range closes {
		closes[i] = float64(i + 1)
	}
	cs := daily(now, closes)

	refs := refsFrom(cs, now)
	if len(refs) != len(Periods) {
		t.Fatalf("muốn %d kỳ hạn, có %d", len(Periods), len(refs))
	}

	// Ngày có open-time <= now-7d là nến 7 ngày trước: close = 400-7.
	if got, want := refs["7d"], 393.0; got != want {
		t.Errorf("7d = %v, muốn %v", got, want)
	}
	if got, want := refs["1y"], 35.0; got != want { // 400 - 365
		t.Errorf("1y = %v, muốn %v", got, want)
	}
}

func TestRefsFromSkipsPeriodsWithoutHistory(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cs := daily(now, []float64{10, 11, 12, 13, 14}) // cặp mới list 5 ngày

	refs := refsFrom(cs, now)
	if _, ok := refs["1y"]; ok {
		t.Fatal("cặp 5 ngày không được có giá tham chiếu 1y")
	}
	if _, ok := refs["7d"]; ok {
		t.Fatal("cặp 5 ngày không được có giá tham chiếu 7d")
	}
}

func TestRefsFromEmpty(t *testing.T) {
	if refs := refsFrom(nil, time.Now()); refs != nil {
		t.Fatalf("muốn nil, có %v", refs)
	}
}

func TestSnapshotCopiesMap(t *testing.T) {
	tr := New(func(context.Context, string, string, int) ([]market.Candle, error) {
		return nil, nil
	}, func() []string { return nil })
	tr.refs = map[string]map[string]float64{"BTCUSDT": {"7d": 1}}
	tr.day = "2026-12-16"

	snap, _, ready := tr.Snapshot()
	if !ready {
		t.Fatal("phải báo ready")
	}
	snap["BTCUSDT"]["7d"] = 999
	again, _, _ := tr.Snapshot()
	if again["BTCUSDT"]["7d"] != 1 {
		t.Fatal("Snapshot phải trả bản copy, không lộ map nội bộ")
	}
}

func TestNeedsCrawlUntilFirstData(t *testing.T) {
	var syms []string
	tr := New(func(context.Context, string, string, int) ([]market.Candle, error) {
		return nil, nil
	}, func() []string { return syms })

	if tr.ready() || !tr.needsCrawl() {
		t.Fatal("tracker mới phải ở trạng thái cần crawl, chưa ready")
	}

	// Crawl lúc store còn rỗng: không được đánh dấu là đã xong việc.
	tr.crawl(context.Background())
	if tr.ready() || !tr.needsCrawl() {
		t.Fatal("crawl rỗng không được coi là hoàn tất")
	}
}
