package stablecoin

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"sync"
	"time"
)

// Token là stablecoin đọc trực tiếp trên Ethereum. decimals hardcode theo
// hợp đồng (USDT/USDC đều 6) và được kiểm tra lại bằng sanity check với
// tổng cung DefiLlama — nếu lệch thì log cảnh báo, không âm thầm hiển thị sai.
type Token struct {
	Symbol   string
	Address  string
	Decimals int
}

var DefaultTokens = []Token{
	{Symbol: "USDT", Address: "0xdac17f958d2ee523a2206206994597c13d831ec7", Decimals: 6},
	{Symbol: "USDC", Address: "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48", Decimals: 6},
}

// Supply là một dòng trong strip stablecoin: phần on-chain (Ethereum) đọc
// trực tiếp, phần tổng hợp mọi chain lấy từ DefiLlama.
//
// Tách hai nguồn là cố ý: mint/burn chỉ thấy được trên chain mình đọc, còn
// "tổng cung USDT" phải gồm cả Tron — nơi phần lớn USDT nằm. Gộp chúng thành
// một con số sẽ khiến người xem hiểu sai là mint/burn toàn cầu.
type Supply struct {
	Symbol string `json:"symbol"`
	Chain  string `json:"chain"` // chain đọc trực tiếp = "ethereum"
	TS     int64  `json:"ts"`

	Supply   float64 `json:"supply"`   // on-chain, Ethereum
	Change1h float64 `json:"change1h"` // on-chain, Ethereum

	Total     float64 `json:"total"` // mọi chain
	Change24h float64 `json:"change24h"`
	Change7d  float64 `json:"change7d"`

	Price   float64 `json:"price"`
	Updated int64   `json:"updated"` // lần cuối DefiLlama trả lời (0 = chưa có)
	Source  string  `json:"source"`
}

// Event là một lần cung thay đổi: dương = mint, âm = burn.
//
// Không có hash: totalSupply() chỉ cho biết tổng đã đổi, không cho biết tx nào.
// Thà thiếu hash còn hơn gắn hash của tx gần nhất rồi đoán sai.
type Event struct {
	Symbol string  `json:"symbol"`
	Chain  string  `json:"chain"`
	TS     int64   `json:"ts"`
	Amount float64 `json:"amount"` // +mint / -burn, đơn vị token
	USD    float64 `json:"usd"`
	Supply float64 `json:"supply"`
	Source string  `json:"source"` // "totalSupply"
}

type sampler interface {
	TotalSupply(ctx context.Context, token string, decimals int) (float64, error)
}

type sample struct {
	ts     int64
	supply float64
}

type llamaInfo struct {
	total   float64
	prevDay float64
	prevWk  float64
	price   float64
	ts      int64
}

type Tracker struct {
	src    sampler
	tokens []Token
	http   *http.Client

	poll      time.Duration
	llamaPoll time.Duration

	mu      sync.RWMutex
	samples map[string][]sample
	llama   map[string]llamaInfo
	recent  []Event
	lastErr map[string]string

	onEvent func(Event)
}

const (
	maxSamples   = 8 * 24 * 60 // 8 ngày ở nhịp 1 phút
	recentEvents = 100
	// Mint/burn nhỏ hơn 100k USD không đáng đưa lên feed; USDT mint thường
	// 1 tỉ, còn thay đổi lẻ thường chỉ là chuyển giữa các chain.
	minEventUSD = 100_000
)

func NewTracker(src sampler, tokens []Token) *Tracker {
	if len(tokens) == 0 {
		tokens = DefaultTokens
	}
	return &Tracker{
		src:       src,
		tokens:    tokens,
		http:      &http.Client{Timeout: 20 * time.Second},
		poll:      time.Minute,
		llamaPoll: 10 * time.Minute,
		samples:   make(map[string][]sample, len(tokens)),
		llama:     make(map[string]llamaInfo, len(tokens)),
		lastErr:   make(map[string]string, len(tokens)),
	}
}

// OnEvent đặt callback cho mint/burn. Gọi đúng một lần cho mỗi thay đổi
// cung phát hiện được — không lặp lại, để feed không bị nhân bản.
func (t *Tracker) OnEvent(fn func(Event)) { t.onEvent = fn }

// Start chạy hai nhịp độc lập: on-chain 1 phút (mint/burn), DefiLlama 10 phút
// (tổng cung mọi chain). Tách ra để DefiLlama chậm/chết không làm mất feed.
func (t *Tracker) Start(ctx context.Context) {
	go t.pollSupply(ctx)
	go func() {
		// DefiLlama một lần ngay khi khởi động, không chờ 10 phút.
		t.refreshLlama(ctx)
		tk := time.NewTicker(t.llamaPoll)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				t.refreshLlama(ctx)
			}
		}
	}()
}

func (t *Tracker) pollSupply(ctx context.Context) {
	t.readAll(ctx)
	tk := time.NewTicker(t.poll)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			t.readAll(ctx)
		}
	}
}

func (t *Tracker) readAll(ctx context.Context) {
	for _, tok := range t.tokens {
		supply, err := t.src.TotalSupply(ctx, tok.Address, tok.Decimals)
		if err != nil {
			t.mu.Lock()
			t.lastErr[tok.Symbol] = err.Error()
			t.mu.Unlock()
			log.Printf("[stablecoin] %s totalSupply: %v", tok.Symbol, err)
			continue
		}
		if ev, ok := t.observe(tok.Symbol, supply, time.Now().UnixMilli()); ok && t.onEvent != nil {
			t.onEvent(ev)
		}
	}
}

// observe trả về event nếu cung vừa đổi đủ lớn. Callback được gọi ở ngoài
// lock để broadcast chậm không chặn vòng poll.
func (t *Tracker) observe(symbol string, supply float64, ts int64) (Event, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var out Event
	var fired bool

	delete(t.lastErr, symbol)
	hist := t.samples[symbol]

	// So với mẫu trước để bắt mint/burn ngay trong 1 phút.
	if n := len(hist); n > 0 {
		delta := supply - hist[n-1].supply
		if math.Abs(delta) >= 1 { // bỏ qua nhiễu số thực
			if math.Abs(delta) >= minEventUSD {
				out = Event{
					Symbol: symbol,
					Chain:  "ethereum",
					TS:     ts,
					Amount: delta,
					USD:    delta,
					Supply: supply,
					Source: "totalSupply",
				}
				t.recent = append(t.recent, out)
				if len(t.recent) > recentEvents {
					t.recent = t.recent[len(t.recent)-recentEvents:]
				}
				fired = true
			}
		}
	}

	hist = append(hist, sample{ts: ts, supply: supply})
	if len(hist) > maxSamples {
		hist = hist[len(hist)-maxSamples:]
	}
	t.samples[symbol] = hist
	return out, fired
}

/* ---------------------------------------------------------------- DefiLlama */

type llamaCoin struct {
	Symbol      string  `json:"symbol"`
	Price       float64 `json:"price"`
	Circulating struct {
		PeggedUSD float64 `json:"peggedUSD"`
	} `json:"circulating"`
	PrevDay struct {
		PeggedUSD float64 `json:"peggedUSD"`
	} `json:"circulatingPrevDay"`
	PrevWeek struct {
		PeggedUSD float64 `json:"peggedUSD"`
	} `json:"circulatingPrevWeek"`
}

type llamaResp struct {
	PeggedAssets []llamaCoin `json:"peggedAssets"`
}

func (t *Tracker) refreshLlama(ctx context.Context) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://stablecoins.llama.fi/stablecoins?includePrices=true", nil)
	if err != nil {
		return
	}
	resp, err := t.http.Do(req)
	if err != nil {
		log.Printf("[stablecoin] defillama: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		log.Printf("[stablecoin] defillama http %d", resp.StatusCode)
		return
	}
	var body llamaResp
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		log.Printf("[stablecoin] defillama decode: %v", err)
		return
	}
	t.applyLlama(body)
}

// applyLlama tách khỏi HTTP để test được bằng fixture.
func (t *Tracker) applyLlama(body llamaResp) {
	now := time.Now().UnixMilli()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range body.PeggedAssets {
		if !t.wanted(c.Symbol) {
			continue
		}
		t.llama[c.Symbol] = llamaInfo{
			total:   c.Circulating.PeggedUSD,
			prevDay: c.PrevDay.PeggedUSD,
			prevWk:  c.PrevWeek.PeggedUSD,
			price:   c.Price,
			ts:      now,
		}
	}
	t.verify()
}

func (t *Tracker) wanted(symbol string) bool {
	for _, tok := range t.tokens {
		if tok.Symbol == symbol {
			return true
		}
	}
	return false
}

// verify bắt lỗi decimals sai: cung on-chain không thể vượt tổng cung toàn cầu
// quá vài phần trăm (một phần USDT nằm trên Tron, nhưng ETH không thể nhiều
// hơn tổng). Nếu vượt, gần như chắc chắn đang đọc sai đơn vị.
func (t *Tracker) verify() {
	for _, tok := range t.tokens {
		info, ok := t.llama[tok.Symbol]
		if !ok || info.total <= 0 {
			continue
		}
		hist := t.samples[tok.Symbol]
		if len(hist) == 0 {
			continue
		}
		eth := hist[len(hist)-1].supply
		if eth > info.total*1.05 {
			log.Printf("[stablecoin] %s: cung on-chain %.0f > tổng %.0f — kiểm tra lại decimals",
				tok.Symbol, eth, info.total)
		}
	}
}

/* ---------------------------------------------------------------- read side */

func (t *Tracker) Snapshot() []Supply {
	t.mu.RLock()
	defer t.mu.RUnlock()

	out := make([]Supply, 0, len(t.tokens))
	for _, tok := range t.tokens {
		hist := t.samples[tok.Symbol]
		s := Supply{Symbol: tok.Symbol, Chain: "ethereum", Source: "onchain"}
		if n := len(hist); n > 0 {
			s.TS = hist[n-1].ts
			s.Supply = hist[n-1].supply
			// Chỉ tính khi thật sự có mẫu cách đây >= 1h. Nếu không, change
			// sẽ bằng toàn bộ cung — đúng kiểu con số khiến người xem mất
			// niềm tin vào board.
			if prev, ok := atOrBefore(hist, s.TS-3_600_000); ok {
				s.Change1h = s.Supply - prev
			}
		}
		if info, ok := t.llama[tok.Symbol]; ok {
			s.Total = info.total
			s.Change24h = info.total - info.prevDay
			s.Change7d = info.total - info.prevWk
			s.Price = info.price
			s.Updated = info.ts
			s.Source = "onchain+defillama"
		}
		if s.Price <= 0 {
			s.Price = 1
		}
		out = append(out, s)
	}
	return out
}

// atOrBefore trả cung tại mốc gần nhất <= ts; ok=false khi chưa đủ dữ liệu.
func atOrBefore(hist []sample, ts int64) (float64, bool) {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].ts <= ts {
			return hist[i].supply, true
		}
	}
	return 0, false
}

func (t *Tracker) Recent(limit int) []Event {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if limit <= 0 || limit > len(t.recent) {
		limit = len(t.recent)
	}
	out := make([]Event, 0, limit)
	for i := len(t.recent) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, t.recent[i])
	}
	return out
}

// Health cho biết nguồn nào đang lỗi, để UI không hiển thị số cũ như số mới.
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

// Sum24h là tổng thay đổi 24h của các stablecoin đang theo dõi (mọi chain).
func (t *Tracker) Sum24h() float64 {
	var sum float64
	for _, s := range t.Snapshot() {
		sum += s.Change24h
	}
	return sum
}
