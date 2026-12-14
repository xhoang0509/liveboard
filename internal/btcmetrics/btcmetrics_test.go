package btcmetrics

import (
	"testing"

	"liveboard/internal/market"
)

func weeklyCandles(closes []float64) []market.Candle {
	out := make([]market.Candle, len(closes))
	for i, c := range closes {
		out[i] = market.Candle{Time: int64(1609459200 + i*604800), Open: c, High: c * 1.02, Low: c * 0.98, Close: c, Volume: 1}
	}
	return out
}

func TestComputeCrashZoneScoresHigh(t *testing.T) {
	// 220 tuần tăng 100 → 1000, rồi sập còn 200 ở tuần cuối.
	closes := make([]float64, 0, 260)
	for i := 0; i < 220; i++ {
		closes = append(closes, 100+float64(i)*4)
	}
	for i := 0; i < 39; i++ {
		closes = append(closes, 980-float64(i)*20)
	}
	closes = append(closes, 200)

	m, err := Compute(weeklyCandles(closes), nil, nil, 123)
	if err != nil {
		t.Fatal(err)
	}
	if m.Price != 200 {
		t.Fatalf("price = %v, want 200", m.Price)
	}
	if m.Vs200WMA >= 1 {
		t.Fatalf("giá sau sập phải dưới 200WMA: vs=%v", m.Vs200WMA)
	}
	if m.DrawdownATHPct < 70 {
		t.Fatalf("drawdown = %v%%, want >= 70", m.DrawdownATHPct)
	}
	if m.LogZ >= 0 {
		t.Fatalf("sau sập logZ phải âm: %v", m.LogZ)
	}
	if !m.MayerApprox {
		t.Fatalf("thiếu daily thì Mayer phải đánh dấu xấp xỉ")
	}
	if m.Score < 60 || m.Multiplier < 2 {
		t.Fatalf("vùng sập phải score>=60 và multiplier>=2: score=%d mult=%v", m.Score, m.Multiplier)
	}
	if len(m.Series) != len(closes) {
		t.Fatalf("series = %d điểm, want %d", len(m.Series), len(closes))
	}
	// Dải log phải bao đúng thứ tự lower < reg < upper.
	last := m.Series[len(m.Series)-1]
	if !(last.Lower < last.Reg && last.Reg < last.Upper) {
		t.Fatalf("dải log sai thứ tự: %+v", last)
	}
}

func TestComputeScoreBuckets(t *testing.T) {
	cheap := 0.4
	score, max, mult := ComputeScore(0.6, 0.8, 75, -2.5, &cheap)
	if score != 100 || max != 100 || mult != 3 {
		t.Fatalf("rẻ toàn diện: score=%d max=%d mult=%v, want 100/100/3", score, max, mult)
	}

	score, max, mult = ComputeScore(2.5, 1.9, 5, 2.5, &cheap) // puell rẻ nhưng giá nóng
	// Mayer 0 + 200W 0 + DD 0 + Log 0 + Puell 20 = 20/100.
	if score != 20 || max != 100 || mult != 0.5 {
		t.Fatalf("nóng toàn diện: score=%d max=%d mult=%v, want 20/100/0.5", score, max, mult)
	}

	// Không có Puell: chuẩn hoá trên 80.
	score, max, mult = ComputeScore(0.6, 0.8, 75, -2.5, nil)
	if score != 100 || max != 80 || mult != 3 {
		t.Fatalf("thiếu puell: score=%d max=%d mult=%v, want 100/80/3", score, max, mult)
	}

	// Giá vừa phải: không bao giờ multiplier = 0.
	_, _, mult = ComputeScore(1.0, 1.0, 10, 0, nil)
	if mult != 1 {
		t.Fatalf("vùng bình thường phải mua 1x, got %v", mult)
	}
}

func TestComputeRejectsShortHistory(t *testing.T) {
	if _, err := Compute(weeklyCandles(make([]float64, 10)), nil, nil, 0); err == nil {
		t.Fatal("dưới 52 tuần phải báo lỗi")
	}
}
