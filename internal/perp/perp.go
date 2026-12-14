package perp

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Snapshot là trạng thái perp tại một thời điểm lấy mẫu.
//
// Nguồn là Bybit Georgia (api.bybitgeorgia.ge) vì đây là instance perp tới
// được từ mạng này mà không cần key — xem spike OC-917 trong
// docs/spike-results.md. Binance USDM bị chặn (303) nên không dùng được.
type Snapshot struct {
	Symbol          string  `json:"symbol"`
	Base            string  `json:"base"`
	TS              int64   `json:"ts"`
	MarkPrice       float64 `json:"markPrice"`
	IndexPrice      float64 `json:"indexPrice"`
	FundingRate     float64 `json:"fundingRate"` // theo chu kỳ funding (thường 8h)
	NextFundingTime int64   `json:"nextFundingTime"`
	OpenInterest    float64 `json:"openInterest"` // đơn vị base coin
	DeltaOI1hPct    float64 `json:"deltaOi1hPct"`
	HasOI1h         bool    `json:"hasOi1h"`
}

type sample struct {
	ts int64
	oi float64
}

type Tracker struct {
	base    string
	symbols []string
	http    *http.Client
	poll    time.Duration

	mu      sync.RWMutex
	current map[string]Snapshot
	hist    map[string][]sample
	lastErr map[string]string
}

const maxSamples = 48 * 60 // 48h ở nhịp 1 phút

func NewTracker() *Tracker {
	return &Tracker{
		base:    "https://api.bybitgeorgia.ge",
		symbols: []string{"BTCUSDT", "ETHUSDT"},
		http:    &http.Client{Timeout: 15 * time.Second},
		poll:    time.Minute,
		current: make(map[string]Snapshot),
		hist:    make(map[string][]sample),
		lastErr: make(map[string]string),
	}
}

func (t *Tracker) Start(ctx context.Context) {
	go func() {
		t.pollAll(ctx, time.Now().UnixMilli())
		tk := time.NewTicker(t.poll)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				t.pollAll(ctx, time.Now().UnixMilli())
			}
		}
	}()
}

func (t *Tracker) pollAll(ctx context.Context, ts int64) {
	for _, sym := range t.symbols {
		snap, err := t.fetchOne(ctx, sym)
		if err != nil {
			t.mu.Lock()
			t.lastErr[sym] = err.Error()
			t.mu.Unlock()
			log.Printf("[perp] %s: %v", sym, err)
			continue
		}
		snap.TS = ts
		t.mu.Lock()
		delete(t.lastErr, sym)
		t.current[sym] = snap
		h := append(t.hist[sym], sample{ts: ts, oi: snap.OpenInterest})
		if len(h) > maxSamples {
			h = h[len(h)-maxSamples:]
		}
		t.hist[sym] = h
		t.mu.Unlock()
	}
}

type tickersResp struct {
	RetCode int    `json:"retCode"`
	RetMsg  string `json:"retMsg"`
	Result  struct {
		List []struct {
			Symbol          string `json:"symbol"`
			MarkPrice       string `json:"markPrice"`
			IndexPrice      string `json:"indexPrice"`
			FundingRate     string `json:"fundingRate"`
			NextFundingTime string `json:"nextFundingTime"`
			OpenInterest    string `json:"openInterest"`
		} `json:"list"`
	} `json:"result"`
}

func (t *Tracker) fetchOne(ctx context.Context, symbol string) (Snapshot, error) {
	url := fmt.Sprintf("%s/v5/market/tickers?category=linear&symbol=%s", t.base, symbol)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Snapshot{}, err
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Snapshot{}, fmt.Errorf("http %d", resp.StatusCode)
	}
	var body tickersResp
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Snapshot{}, err
	}
	if body.RetCode != 0 || len(body.Result.List) == 0 {
		return Snapshot{}, fmt.Errorf("bybit ret=%d %s", body.RetCode, body.RetMsg)
	}
	row := body.Result.List[0]
	nextFunding, _ := strconv.ParseInt(row.NextFundingTime, 10, 64)
	return Snapshot{
		Symbol:          symbol,
		Base:            strings.TrimSuffix(symbol, "USDT"),
		MarkPrice:       parseF(row.MarkPrice),
		IndexPrice:      parseF(row.IndexPrice),
		FundingRate:     parseF(row.FundingRate),
		NextFundingTime: nextFunding,
		OpenInterest:    parseF(row.OpenInterest),
	}, nil
}

func parseF(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func (t *Tracker) Snapshot() []Perp {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]Perp, 0, len(t.current))
	for _, snap := range t.current {
		out = append(out, t.withDelta(snap))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out
}

// Perp là alias đọc cho rõ ở tầng server (tránh nhầm với Snapshot nội bộ đã
// biến đổi theo thời gian).
type Perp = Snapshot

func (t *Tracker) withDelta(snap Snapshot) Perp {
	out := snap
	h := t.hist[snap.Symbol]
	if len(h) == 0 {
		return out
	}
	cut := snap.TS - 3_600_000
	for i := len(h) - 1; i >= 0; i-- {
		if h[i].ts <= cut {
			if h[i].oi > 0 {
				out.DeltaOI1hPct = (snap.OpenInterest - h[i].oi) / h[i].oi * 100
				out.HasOI1h = true
			}
			break
		}
	}
	return out
}

func (t *Tracker) Health() map[string]string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.lastErr) == 0 {
		return nil
	}
	out := make(map[string]string, len(t.lastErr))
	for k, v := range t.lastErr {
		out[k] = v
	}
	return out
}
