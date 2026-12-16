// Package perf giữ giá tham chiếu nhiều kỳ hạn (7d/30d/90d/180d/1y) cho từng
// cặp, để frontend tự nhân với giá realtime: pct = last/ref - 1.
//
// Chỉ nến ngày mới phải tải, và giá tham chiếu chỉ đổi một lần mỗi ngày, nên
// steady state gần như không tốn request: crawl lúc khởi động rồi refresh khi
// sang ngày UTC mới.
package perf

import (
	"context"
	"log"
	"sync"
	"time"

	"liveboard/internal/market"
)

// Period là one lookback period, measured in calendar days (not in bars, so a
// month is 30 days even when the exchange skipped a candle).
type Period struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Days  int    `json:"days"`
}

var Periods = []Period{
	{Key: "7d", Label: "7d", Days: 7},
	{Key: "30d", Label: "30d", Days: 30},
	{Key: "90d", Label: "90d", Days: 90},
	{Key: "180d", Label: "180d", Days: 180},
	{Key: "1y", Label: "1y", Days: 365},
}

const (
	// 400 nến ngày phủ hơn một năm lịch, đủ cho kỳ hạn dài nhất.
	candleLimit = 400
	// ~8 req/s: nằm dưới hạn công khai của cả Binance và Bybit.
	crawlPause = 120 * time.Millisecond
	// Nhịp kiểm tra sang ngày mới; crawl thật chỉ chạy khi ngày UTC đổi.
	checkEvery = 10 * time.Minute
	// Khi crawl đầu chưa có cặp nào (store còn rỗng lúc khởi động), thử lại
	// sớm thay vì chờ sang ngày UTC.
	retryEvery = 30 * time.Second
	// Lỗi liên tiếp tối đa được log đầy đủ trước khi chuyển sang log thưa.
	logBurst = 5
)

// KlinesFunc lấy nến lịch sử từ nguồn đang chọn.
type KlinesFunc func(ctx context.Context, symbol, interval string, limit int) ([]market.Candle, error)

type Tracker struct {
	kl      KlinesFunc
	symbols func() []string

	mu   sync.RWMutex
	refs map[string]map[string]float64
	asOf time.Time
	day  string

	embargo sync.Mutex
}

func New(kl KlinesFunc, symbols func() []string) *Tracker {
	return &Tracker{
		kl:      kl,
		symbols: symbols,
		refs:    map[string]map[string]float64{},
	}
}

// Run crawls once and then refreshes when the UTC day rolls over. While there
// is no data yet (first crawl ran before the exchange sent its tickers) it
// retries quickly instead of waiting for the next UTC day.
func (t *Tracker) Run(ctx context.Context) {
	for {
		if t.needsCrawl() {
			t.crawl(ctx)
		}
		wait := checkEvery
		if !t.ready() {
			wait = retryEvery
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// needsCrawl is true when there is nothing to serve yet, or when the UTC day
// has changed since the last successful crawl.
func (t *Tracker) needsCrawl() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.refs) == 0 || t.day != today()
}

func (t *Tracker) ready() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.day != "" && len(t.refs) > 0
}

// Snapshot returns a copy of the reference closes plus freshness metadata.
func (t *Tracker) Snapshot() (map[string]map[string]float64, time.Time, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make(map[string]map[string]float64, len(t.refs))
	for sym, m := range t.refs {
		cp := make(map[string]float64, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out[sym] = cp
	}
	return out, t.asOf, t.day != "" && len(t.refs) > 0
}

func (t *Tracker) crawl(ctx context.Context) {
	t.embargo.Lock()
	defer t.embargo.Unlock()

	syms := t.symbols()
	if len(syms) == 0 {
		log.Printf("[perf] chưa có cặp nào để crawl")
		return
	}

	start := time.Now()
	now := time.Now()
	next := make(map[string]map[string]float64, len(syms))
	fails := 0
	ok := 0

	for i, sym := range syms {
		if ctx.Err() != nil {
			return
		}
		cs, err := t.kl(ctx, sym, "1d", candleLimit)
		if err != nil {
			fails++
			if fails <= logBurst || fails%25 == 0 {
				log.Printf("[perf] %s: %v", sym, err)
			}
		} else {
			fails = 0
			if m := refsFrom(cs, now); len(m) > 0 {
				next[sym] = m
				ok++
			}
		}
		if i%50 == 49 {
			log.Printf("[perf] crawl %d/%d cặp (%d có dữ liệu)", i+1, len(syms), ok)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(crawlPause):
		}
	}

	if len(next) == 0 {
		// Giữ nguyên dữ liệu cũ (nếu có) và không đánh dấu ngày đã crawl xong,
		// để vòng Run thử lại sớm.
		log.Printf("[perf] crawl không lấy được cặp nào (%d lỗi), thử lại sau %s", fails, retryEvery)
		return
	}

	t.mu.Lock()
	t.refs = next
	t.asOf = now
	t.day = today()
	t.mu.Unlock()

	log.Printf("[perf] sẵn sàng: %d/%d cặp có giá tham chiếu, %s",
		len(next), len(syms), time.Since(start).Round(time.Second))
}

// refsFrom picks, for each period, the close of the newest daily candle whose
// open time is at or before the lookback cutoff. Missing periods stay absent:
// a pair listed two months ago has no 1y reference, and the UI must show "—"
// instead of pretending 0%.
func refsFrom(cs []market.Candle, now time.Time) map[string]float64 {
	if len(cs) == 0 {
		return nil
	}
	out := make(map[string]float64, len(Periods))
	for _, p := range Periods {
		cut := now.AddDate(0, 0, -p.Days).Unix()
		for i := len(cs) - 1; i >= 0; i-- {
			if cs[i].Time <= cut && cs[i].Close > 0 {
				out[p.Key] = cs[i].Close
				break
			}
		}
	}
	return out
}

func today() string {
	return time.Now().UTC().Format("2006-01-02")
}
