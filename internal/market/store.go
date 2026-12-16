package market

import (
	"strings"
	"sync"
)

// Ticker là dữ liệu đã chuẩn hoá, không phụ thuộc sàn.
type Ticker struct {
	Sym      string  `json:"sym"`
	Base     string  `json:"base"`
	Quote    string  `json:"quote"`
	Last     float64 `json:"last"`
	Open     float64 `json:"open"`
	High     float64 `json:"high"`
	Low      float64 `json:"low"`
	QuoteVol float64 `json:"quoteVol"`
	Chg      float64 `json:"chg"`
	TS       int64   `json:"ts"`
}

type Candle struct {
	Time   int64   `json:"time"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume float64 `json:"volume"`
}

type Level struct {
	Price float64 `json:"price"`
	Qty   float64 `json:"qty"`
}

// Store giữ snapshot mới nhất + tập symbol đã thay đổi kể từ lần flush trước.
// Đây là chỗ coalescing xảy ra: 1 giây Binance bắn vài trăm update,
// nhưng client chỉ nhận 1 batch mỗi ~120ms.
type Store struct {
	mu    sync.RWMutex
	items map[string]*Ticker
	dirty map[string]struct{}
}

func NewStore() *Store {
	return &Store{
		items: make(map[string]*Ticker, 2048),
		dirty: make(map[string]struct{}, 2048),
	}
}

// Upsert luôn tạo struct mới để pointer đã phát ra ngoài không bị mutate.
func (s *Store) Upsert(t Ticker) {
	s.mu.Lock()
	s.items[t.Sym] = &t
	s.dirty[t.Sym] = struct{}{}
	s.mu.Unlock()
}

// DrainDirty trả về các ticker thay đổi và reset tập dirty.
func (s *Store) DrainDirty() []*Ticker {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.dirty) == 0 {
		return nil
	}
	out := make([]*Ticker, 0, len(s.dirty))
	for sym := range s.dirty {
		if t, ok := s.items[sym]; ok {
			out = append(out, t)
		}
		delete(s.dirty, sym)
	}
	return out
}

func (s *Store) Snapshot() []*Ticker {
	s.mu.RLock()
	out := make([]*Ticker, 0, len(s.items))
	for _, t := range s.items {
		out = append(out, t)
	}
	s.mu.RUnlock()
	return out
}

func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.items)
}

// Symbols trả danh sách symbol hiện có, dùng cho job nền (crawl giá tham chiếu).
func (s *Store) Symbols() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.items))
	for sym := range s.items {
		out = append(out, sym)
	}
	return out
}

// Price trả giá gần nhất theo USDT. Nhận cả "BTC" và "BTCUSDT" để phía
// on-chain không phải biết quy ước đặt tên của sàn.
func (s *Store) Price(sym string) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if t, ok := s.items[sym]; ok && t.Last > 0 {
		return t.Last
	}
	if t, ok := s.items[sym+"USDT"]; ok {
		return t.Last
	}
	return 0
}

var quotes = []string{"USDT", "FDUSD", "USDC", "TUSD", "BUSD", "BTC", "ETH", "BNB", "TRY", "EUR", "BRL", "JPY"}

// SplitSymbol tách BTCUSDT -> BTC / USDT.
func SplitSymbol(sym string) (base, quote string) {
	for _, q := range quotes {
		if strings.HasSuffix(sym, q) && len(sym) > len(q) {
			return strings.TrimSuffix(sym, q), q
		}
	}
	return sym, ""
}
