package btcmetrics

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"sync"
	"time"

	"liveboard/internal/market"
)

// Point là một nến tuần kèm đường hồi quy log và dải ±2σ (đã đổi ra giá).
type Point struct {
	TS    int64   `json:"ts"`
	Close float64 `json:"close"`
	Reg   float64 `json:"reg"`
	Upper float64 `json:"upper"`
	Lower float64 `json:"lower"`
}

// Metrics là toàn bộ bức tranh dài hạn của BTC cho tab Tích sản.
// Score chuẩn hoá 0–100 từ các thành phần; Multiplier là hệ số nhân số tiền
// mua tuần (0.5×–3×, không bao giờ 0: giá cao vẫn mua ít, giá thấp mua nhiều).
type Metrics struct {
	Symbol         string   `json:"symbol"`
	TS             int64    `json:"ts"`
	Price          float64  `json:"price"`
	MayerMultiple  float64  `json:"mayerMultiple"`
	MayerApprox    bool     `json:"mayerApprox"`
	Vs200WMA       float64  `json:"vs200WMA"` // giá / MA200 tuần
	ATH            float64  `json:"ath"`
	ATHTime        int64    `json:"athTime"`
	DrawdownATHPct float64  `json:"drawdownAthPct"` // số dương: giá thấp hơn đỉnh bao nhiêu %
	LogZ           float64  `json:"logZ"`           // z của log giá so với hồi quy
	Puell          *float64 `json:"puell,omitempty"`
	Score          int      `json:"score"`
	ScoreMax       int      `json:"scoreMax"`
	Multiplier     float64  `json:"multiplier"`
	WeeklyCount    int      `json:"weeklyCount"`
	Series         []Point  `json:"series"`
}

type FetchFunc func(ctx context.Context) ([]market.Candle, error)
type PuellFunc func(ctx context.Context) (float64, error)

// Sink là nơi ghi nến + indicator xuống lưu trữ (SQLite). Tách interface để
// tracker không phụ thuộc trực tiếp vào storage và test được bằng fake.
type Sink interface {
	SaveCandles(ctx context.Context, symbol, interval string, candles []market.Candle) error
	SaveMetrics(ctx context.Context, m *Metrics) error
}

type Tracker struct {
	weekly FetchFunc
	daily  FetchFunc
	puell  PuellFunc
	sink   Sink
	poll   time.Duration

	mu      sync.RWMutex
	current *Metrics
	lastErr string
}

func NewTracker(weekly, daily FetchFunc, puell PuellFunc) *Tracker {
	return &Tracker{
		weekly: weekly,
		daily:  daily,
		puell:  puell,
		poll:   time.Hour,
	}
}

// SetSink gắn nơi lưu trữ. Lỗi ghi chỉ log, không làm hỏng vòng poll.
func (t *Tracker) SetSink(s Sink) { t.sink = s }

// Restore nạp snapshot cũ nhất còn trong DB làm giá trị hiện tại tạm thời,
// để UI có số ngay cả khi lần poll đầu chưa xong hoặc nguồn đang lỗi.
func (t *Tracker) Restore(m *Metrics) {
	if m == nil {
		return
	}
	t.mu.Lock()
	if t.current == nil {
		t.current = m
	}
	t.mu.Unlock()
}

func (t *Tracker) Start(ctx context.Context) {
	go func() {
		t.refresh(ctx)
		tk := time.NewTicker(t.poll)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				t.refresh(ctx)
			}
		}
	}()
}

func (t *Tracker) refresh(ctx context.Context) {
	if t.weekly == nil {
		return
	}
	weekly, err := t.weekly(ctx)
	if err != nil {
		t.mu.Lock()
		t.lastErr = err.Error()
		t.mu.Unlock()
		log.Printf("[btcmetrics] weekly: %v", err)
		return
	}
	var daily []market.Candle
	if t.daily != nil {
		daily, _ = t.daily(ctx) // thiếu daily chỉ làm Mayer thành xấp xỉ
	}
	if t.sink != nil {
		if err := t.sink.SaveCandles(ctx, "BTCUSDT", "1w", weekly); err != nil {
			log.Printf("[btcmetrics] lưu nến tuần: %v", err)
		}
		if len(daily) > 0 {
			if err := t.sink.SaveCandles(ctx, "BTCUSDT", "1d", daily); err != nil {
				log.Printf("[btcmetrics] lưu nến ngày: %v", err)
			}
		}
	}
	var puell *float64
	if t.puell != nil {
		if v, err := t.puell(ctx); err == nil {
			puell = &v
		} else {
			log.Printf("[btcmetrics] puell: %v", err)
		}
	}
	m, err := Compute(weekly, daily, puell, time.Now().UnixMilli())
	if err != nil {
		t.mu.Lock()
		t.lastErr = err.Error()
		t.mu.Unlock()
		log.Printf("[btcmetrics] compute: %v", err)
		return
	}
	t.mu.Lock()
	t.current = &m
	t.lastErr = ""
	t.mu.Unlock()
	if t.sink != nil {
		if err := t.sink.SaveMetrics(ctx, &m); err != nil {
			log.Printf("[btcmetrics] lưu indicator: %v", err)
		}
	}
}

func (t *Tracker) Current() *Metrics {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.current
}

func (t *Tracker) Health() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.lastErr
}

// Compute là hàm thuần để test được mà không cần mạng.
func Compute(weekly, daily []market.Candle, puell *float64, ts int64) (Metrics, error) {
	w := append([]market.Candle(nil), weekly...)
	sort.Slice(w, func(i, j int) bool { return w[i].Time < w[j].Time })
	if len(w) < 52 {
		return Metrics{}, fmt.Errorf("cần ít nhất 52 nến tuần, có %d", len(w))
	}

	d := append([]market.Candle(nil), daily...)
	sort.Slice(d, func(i, j int) bool { return d[i].Time < d[j].Time })

	price := w[len(w)-1].Close
	if len(d) > 0 {
		price = d[len(d)-1].Close
	}

	// ATH theo giá đóng nến tuần cao nhất (high).
	ath := 0.0
	var athTime int64
	for _, c := range w {
		if c.High > ath {
			ath = c.High
			athTime = c.Time
		}
	}
	drawdown := 0.0
	if ath > 0 {
		drawdown = (ath - price) / ath * 100
	}

	// 200WMA: đúng nghĩa 200 tuần; thiếu thì lấy toàn bộ có được.
	n200 := 200
	if len(w) < n200 {
		n200 = len(w)
	}
	ma200w := meanClose(w[len(w)-n200:])
	vs200 := 0.0
	if ma200w > 0 {
		vs200 = price / ma200w
	}

	// Mayer Multiple: ưu tiên MA200 ngày từ nến ngày; thiếu thì xấp xỉ bằng
	// MA ~29 tuần (≈203 ngày) từ nến tuần và đánh dấu MayerApprox.
	mayer := 0.0
	approx := false
	if len(d) >= 50 {
		n := 200
		if len(d) < n {
			n = len(d)
		}
		if ma := meanClose(d[len(d)-n:]); ma > 0 {
			mayer = price / ma
		}
	}
	if mayer == 0 {
		n := 29
		if len(w) < n {
			n = len(w)
		}
		if ma := meanClose(w[len(w)-n:]); ma > 0 {
			mayer = price / ma
			approx = true
		}
	}

	// Hồi quy log: ln(close) ~ a + b*t (t = chỉ số tuần).
	series, logZ := logSeries(w)

	m := Metrics{
		Symbol:         "BTCUSDT",
		TS:             ts,
		Price:          price,
		MayerMultiple:  mayer,
		MayerApprox:    approx,
		Vs200WMA:       vs200,
		ATH:            ath,
		ATHTime:        athTime,
		DrawdownATHPct: drawdown,
		LogZ:           logZ,
		Puell:          puell,
		WeeklyCount:    len(w),
		Series:         series,
	}
	m.Score, m.ScoreMax, m.Multiplier = ComputeScore(mayer, vs200, drawdown, logZ, puell)
	return m, nil
}

func meanClose(cs []market.Candle) float64 {
	if len(cs) == 0 {
		return 0
	}
	sum := 0.0
	for _, c := range cs {
		sum += c.Close
	}
	return sum / float64(len(cs))
}

func logSeries(w []market.Candle) ([]Point, float64) {
	n := float64(len(w))
	var sx, sy, sxx, sxy float64
	ys := make([]float64, len(w))
	for i, c := range w {
		y := math.Log(math.Max(c.Close, 1e-9))
		ys[i] = y
		x := float64(i)
		sx += x
		sy += y
		sxx += x * x
		sxy += x * y
	}
	denom := n*sxx - sx*sx
	slope, intercept := 0.0, sy/n
	if math.Abs(denom) > 1e-12 {
		slope = (n*sxy - sx*sy) / denom
		intercept = (sy - slope*sx) / n
	}

	var ss float64
	pred := make([]float64, len(w))
	for i := range w {
		pred[i] = intercept + slope*float64(i)
		r := ys[i] - pred[i]
		ss += r * r
	}
	sigma := math.Sqrt(ss / n)
	if sigma < 1e-9 {
		sigma = 1e-9
	}

	series := make([]Point, len(w))
	for i, c := range w {
		series[i] = Point{
			TS:    c.Time * 1000,
			Close: c.Close,
			Reg:   math.Exp(pred[i]),
			Upper: math.Exp(pred[i] + 2*sigma),
			Lower: math.Exp(pred[i] - 2*sigma),
		}
	}
	last := len(w) - 1
	return series, (ys[last] - pred[last]) / sigma
}

/* --------------------------------------------------------------------- score */

// ComputeScore chấm điểm tích lũy 0–100. Thiếu Puell thì chuẩn hoá trên 80
// điểm thành phần giá; có Puell thì đủ 100. Multiplier không bao giờ bằng 0.
func ComputeScore(mayer, vs200, drawdownPct, logZ float64, puell *float64) (score, max int, multiplier float64) {
	raw := mayerPoints(mayer) + vs200Points(vs200) + drawdownPoints(drawdownPct) + logPoints(logZ)
	max = 80
	if puell != nil {
		raw += puellPoints(*puell)
		max = 100
	}
	score = int(math.Round(float64(raw) / float64(max) * 100))
	switch {
	case score >= 75:
		multiplier = 3
	case score >= 60:
		multiplier = 2
	case score >= 40:
		multiplier = 1
	default:
		multiplier = 0.5
	}
	return score, max, multiplier
}

func mayerPoints(m float64) int {
	switch {
	case m <= 0:
		return 0
	case m < 0.7:
		return 25
	case m < 0.9:
		return 20
	case m < 1.1:
		return 15
	case m < 1.4:
		return 8
	case m < 1.8:
		return 4
	default:
		return 0
	}
}

func vs200Points(v float64) int {
	switch {
	case v <= 0:
		return 0
	case v < 0.9:
		return 25
	case v < 1.1:
		return 20
	case v < 1.3:
		return 12
	case v < 1.6:
		return 6
	default:
		return 0
	}
}

func drawdownPoints(dd float64) int {
	switch {
	case dd >= 70:
		return 20
	case dd >= 50:
		return 16
	case dd >= 30:
		return 10
	case dd >= 15:
		return 5
	default:
		return 0
	}
}

func logPoints(z float64) int {
	switch {
	case z <= -2:
		return 10
	case z <= -1:
		return 8
	case z <= 0:
		return 5
	case z <= 1:
		return 2
	default:
		return 0
	}
}

func puellPoints(p float64) int {
	switch {
	case p <= 0.5:
		return 20
	case p <= 0.8:
		return 14
	case p <= 1.2:
		return 8
	case p <= 2:
		return 3
	default:
		return 0
	}
}
