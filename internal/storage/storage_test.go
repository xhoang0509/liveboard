package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"liveboard/internal/btcmetrics"
	"liveboard/internal/market"
)

func f64(v float64) *float64 { return &v }

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCandlesUpsertAndPrune(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)

	candles := []market.Candle{
		{Time: 1700000000, Open: 1, High: 2, Low: 1, Close: 2, Volume: 10},
		{Time: 1700604800, Open: 2, High: 3, Low: 2, Close: 3, Volume: 11},
	}
	if err := s.SaveCandles(ctx, "BTCUSDT", "1w", candles); err != nil {
		t.Fatal(err)
	}
	// Ghi lại cùng mốc với close khác: phải upsert, không nhân đôi.
	candles[0].Close = 99
	if err := s.SaveCandles(ctx, "BTCUSDT", "1w", candles[:1]); err != nil {
		t.Fatal(err)
	}
	n, err := s.CountCandles(ctx, "BTCUSDT", "1w")
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("count = %d, want 2 (upsert không nhân đôi)", n)
	}

	removed, err := s.PruneCandles(ctx, "1w", time.Unix(1700000001, 0))
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("prune removed = %d, want 1", removed)
	}
}

func TestMetricsRoundTripAndHistory(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)

	t1 := int64(1700000000000)
	t2 := t1 + 3_600_000
	m1 := &btcmetrics.Metrics{Symbol: "BTCUSDT", TS: t1, Price: 47000, MayerMultiple: 0.7, Vs200WMA: 0.8, DrawdownATHPct: 60, LogZ: -1.5, Score: 80, Multiplier: 3, Puell: f64(0.4)}
	m2 := &btcmetrics.Metrics{Symbol: "BTCUSDT", TS: t2, Price: 48000, MayerMultiple: 0.75, Vs200WMA: 0.85, DrawdownATHPct: 58, LogZ: -1.2, Score: 75, Multiplier: 2}
	if err := s.SaveMetrics(ctx, m1); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMetrics(ctx, m2); err != nil {
		t.Fatal(err)
	}

	latest, err := s.LatestMetrics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest == nil || latest.TS != t2 || latest.Price != 48000 || latest.Score != 75 || latest.Multiplier != 2 {
		t.Fatalf("latest sai: %+v", latest)
	}
	if latest.Puell != nil {
		t.Fatalf("snapshot không có puell không được bịa ra: %+v", *latest.Puell)
	}

	hist, err := s.History(ctx, time.UnixMilli(t1))
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 {
		t.Fatalf("history = %d điểm, want 2", len(hist))
	}
	if hist[0].Values["btc_puell"] != 0.4 || hist[0].Values["btc_price"] != 47000 {
		t.Fatalf("điểm đầu sai: %+v", hist[0])
	}
	if _, ok := hist[1].Values["btc_puell"]; ok {
		t.Fatalf("điểm sau không có puell nhưng lại có: %+v", hist[1])
	}

	hist2, err := s.History(ctx, time.UnixMilli(t2))
	if err != nil {
		t.Fatal(err)
	}
	if len(hist2) != 1 {
		t.Fatalf("history từ t2 = %d điểm, want 1", len(hist2))
	}
}

func TestEmptyDBLatestIsNil(t *testing.T) {
	s := openTest(t)
	m, err := s.LatestMetrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if m != nil {
		t.Fatalf("DB rỗng phải trả nil, got %+v", m)
	}
}
