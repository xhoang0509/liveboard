package mock

import (
	"context"
	"encoding/json"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"liveboard/internal/hub"
	"liveboard/internal/market"
)

// Generator sinh dữ liệu giả có cùng shape với dữ liệu thật, dùng khi
// mạng không tới được Binance (vd. Cloudflare Gateway của công ty).
// Chỉ bật bằng flag -mock.

var bases = []string{
	"BTC", "ETH", "SOL", "BNB", "XRP", "DOGE", "ADA", "AVAX", "LINK", "TON",
	"DOT", "TRX", "LTC", "SHIB", "UNI", "ATOM", "NEAR", "APT", "ARB", "OP",
	"FIL", "INJ", "SUI", "SEI", "PEPE", "WIF", "BONK", "TIA", "RUNE", "AAVE",
	"ETC", "XLM", "ALGO", "VET", "ICP", "HBAR", "GRT", "SAND", "AXS", "CRV",
	"MKR", "SNX", "COMP", "DYDX", "ENA", "JUP", "PYTH", "ORDI", "WLD", "FET",
}

var known = map[string]float64{
	"BTC": 96400, "ETH": 3320, "SOL": 198, "BNB": 702, "XRP": 2.31, "DOGE": 0.382,
	"ADA": 0.94, "AVAX": 41.2, "LINK": 24.6, "TON": 5.42, "DOT": 8.1, "TRX": 0.243,
	"LTC": 128, "SHIB": 0.0000241, "UNI": 13.8, "ATOM": 8.9, "NEAR": 5.6, "SUI": 3.42,
	"PEPE": 0.0000187, "WIF": 2.71, "BONK": 0.0000321, "AAVE": 312, "MKR": 2180,
}

var intervalSec = map[string]int{
	"1m": 60, "5m": 300, "15m": 900, "1h": 3600, "4h": 14400, "1d": 86400,
}

type sim struct {
	price    float64
	open     float64
	high     float64
	low      float64
	quoteVol float64
}

type Generator struct {
	mu       sync.Mutex
	rnd      *rand.Rand
	sims     map[string]*sim
	order    []string
	candles  map[string]*market.Candle // key: sym|iv
	nextID   int64
	lastBook int64
}

func New() *Generator {
	g := &Generator{
		rnd:     rand.New(rand.NewSource(time.Now().UnixNano())),
		sims:    make(map[string]*sim),
		candles: make(map[string]*market.Candle),
	}
	for _, b := range bases {
		sym := b + "USDT"
		p := known[b]
		if p == 0 {
			p = 0.4 + g.rnd.Float64()*180
		}
		g.sims[sym] = &sim{
			price:    p,
			open:     p * (0.94 + g.rnd.Float64()*0.12),
			high:     p,
			low:      p,
			quoteVol: 2e6 + g.rnd.Float64()*9e8,
		}
		g.order = append(g.order, sym)
	}
	return g
}

func (g *Generator) ensure(sym string) *sim {
	if s, ok := g.sims[sym]; ok {
		return s
	}
	base, _ := market.SplitSymbol(sym)
	p := known[base]
	if p == 0 {
		p = 0.4 + g.rnd.Float64()*180
	}
	s := &sim{price: p, open: p * (0.95 + g.rnd.Float64()*0.1), high: p, low: p, quoteVol: 1e6 + g.rnd.Float64()*5e8}
	g.sims[sym] = s
	g.order = append(g.order, sym)
	return s
}

func (g *Generator) step(s *sim, vol float64) {
	drift := (g.rnd.Float64() - 0.5) * vol
	s.price = math.Max(s.price*(1+drift), 1e-9)
	s.high = math.Max(s.high, s.price)
	s.low = math.Min(s.low, s.price)
}

func (g *Generator) tickers() []market.Ticker {
	g.mu.Lock()
	defer g.mu.Unlock()

	out := make([]market.Ticker, 0, len(g.order))
	for _, sym := range g.order {
		// Chỉ ~1/3 symbol thay đổi mỗi nhịp, giống hành vi !miniTicker@arr.
		if g.rnd.Float64() > 0.34 {
			continue
		}
		s := g.sims[sym]
		g.step(s, 0.0016)
		base, quote := market.SplitSymbol(sym)
		out = append(out, market.Ticker{
			Sym:      sym,
			Base:     base,
			Quote:    quote,
			Last:     s.price,
			Open:     s.open,
			High:     s.high,
			Low:      s.low,
			QuoteVol: s.quoteVol * (1 + g.rnd.Float64()*0.0004),
			Chg:      (s.price - s.open) / s.open * 100,
			TS:       time.Now().UnixMilli(),
		})
	}
	return out
}

func (g *Generator) Klines(sym, iv string, limit int) []market.Candle {
	if limit <= 0 {
		limit = 400
	}
	sec := intervalSec[iv]
	if sec == 0 {
		sec = 60
	}
	rnd := rand.New(rand.NewSource(int64(hash(sym + iv))))
	base, _ := market.SplitSymbol(sym)
	price := known[base]
	if price == 0 {
		price = 0.4 + rnd.Float64()*180
	}
	price *= 0.85 + rnd.Float64()*0.3

	now := time.Now().Unix()
	start := now/int64(sec)*int64(sec) - int64(limit-1)*int64(sec)

	out := make([]market.Candle, 0, limit)
	for i := 0; i < limit; i++ {
		open := price
		close := open * (1 + (rnd.Float64()-0.48)*0.024)
		high := math.Max(open, close) * (1 + rnd.Float64()*0.006)
		low := math.Min(open, close) * (1 - rnd.Float64()*0.006)
		out = append(out, market.Candle{
			Time:   start + int64(i*sec),
			Open:   open,
			High:   high,
			Low:    low,
			Close:  close,
			Volume: (0.4 + rnd.Float64()) * 1e5,
		})
		price = close
	}

	// Neo nến cuối vào giá hiện tại để chart không nhảy khi bật mock.
	g.mu.Lock()
	s := g.ensure(sym)
	cur := s.price
	g.mu.Unlock()

	last := &out[len(out)-1]
	last.Close = cur
	last.High = math.Max(last.High, cur)
	last.Low = math.Min(last.Low, cur)
	return out
}

// Run đẩy ticker vào store (flush loop của server sẽ broadcast) và đẩy
// book/trade/kline trực tiếp cho các client đang focus symbol đó.
func (g *Generator) Run(ctx context.Context, store *market.Store, h *hub.Hub) {
	tickT := time.NewTicker(300 * time.Millisecond)
	focusT := time.NewTicker(220 * time.Millisecond)
	defer tickT.Stop()
	defer focusT.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tickT.C:
			for _, t := range g.tickers() {
				store.Upsert(t)
			}
		case <-focusT.C:
			g.pumpFocus(h)
		}
	}
}

func (g *Generator) pumpFocus(h *hub.Hub) {
	focuses := h.Focuses()
	if len(focuses) == 0 {
		return
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	for _, f := range focuses {
		sym := strings.ToUpper(f.Sym)
		s := g.ensure(sym)
		g.step(s, 0.0012)

		// --- kline
		iv := f.IV
		if iv == "" {
			iv = "1m"
		}
		sec := int64(intervalSec[iv])
		if sec == 0 {
			sec = 60
		}
		now := time.Now().Unix()
		slot := now / sec * sec
		key := sym + "|" + iv
		cur := g.candles[key]

		if cur == nil || cur.Time < slot {
			cur = &market.Candle{Time: slot, Open: s.price, High: s.price, Low: s.price, Close: s.price, Volume: 0}
			g.candles[key] = cur
		}
		cur.Close = s.price
		cur.High = math.Max(cur.High, s.price)
		cur.Low = math.Min(cur.Low, s.price)
		cur.Volume += g.rnd.Float64() * 18

		h.BroadcastFocus(f, encode("kline", map[string]any{
			"symbol":   sym,
			"interval": iv,
			"candle":   cur,
		}))

		// --- book (giá tăng dần theo từng level để UI vẽ đúng thứ tự)
		bids := make([][2]float64, 0, 20)
		asks := make([][2]float64, 0, 20)
		off := 0.0
		for i := 0; i < 20; i++ {
			off += s.price * (0.00008 + g.rnd.Float64()*0.00022)
			bids = append(bids, [2]float64{s.price - off, 0.2 + g.rnd.Float64()*6})
			asks = append(asks, [2]float64{s.price + off, 0.2 + g.rnd.Float64()*6})
		}
		h.BroadcastSymbol(sym, encode("book", map[string]any{
			"symbol": sym,
			"bids":   bids,
			"asks":   asks,
		}))

		// --- trade
		if g.rnd.Float64() < 0.75 {
			g.nextID++
			h.BroadcastSymbol(sym, encode("trade", map[string]any{
				"symbol": sym,
				"id":     g.nextID,
				"price":  s.price * (1 + (g.rnd.Float64()-0.5)*0.0004),
				"qty":    0.001 + g.rnd.Float64()*3,
				"ts":     time.Now().UnixMilli(),
				"maker":  g.rnd.Float64() > 0.5,
			}))
		}
	}
}

type envelope struct {
	T    string `json:"t"`
	Data any    `json:"data"`
}

func encode(t string, v any) []byte {
	b, err := json.Marshal(envelope{T: t, Data: v})
	if err != nil {
		return nil
	}
	return b
}

func hash(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h = h * 16777619
	}
	return h
}
