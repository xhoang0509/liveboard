package onchain

import (
	"context"
	"sync"
	"time"

	"liveboard/internal/analytics"
	"liveboard/internal/btcmetrics"
	"liveboard/internal/chain"
	"liveboard/internal/perp"
	"liveboard/internal/reserve"
	"liveboard/internal/stablecoin"
)

type Health struct {
	Chain       string `json:"chain"`
	Symbol      string `json:"symbol"`
	Status      string `json:"status"` // live | stale | down
	LastBlockTS int64  `json:"lastBlockTs"`
	LastSeen    int64  `json:"lastSeen"`
	Height      int64  `json:"height"`
	Error       string `json:"error,omitempty"`
}

type Emit struct {
	Stats  func(analytics.Stats)
	Whale  func(analytics.Whale)
	Supply func(stablecoin.Supply)
	Mint   func(stablecoin.Event)
}

// Service là chỗ duy nhất nối adapter → tracker → ra ngoài. Server không
// cần biết chain nào đang chạy.
type Service struct {
	tracker *analytics.Tracker
	stable  *stablecoin.Tracker
	reserve *reserve.Tracker
	perpt   *perp.Tracker
	btclt   *btcmetrics.Tracker
	emit    Emit

	mu     sync.RWMutex
	health map[string]*Health
	tick   int
}

func New(t *analytics.Tracker, emit Emit) *Service {
	return &Service{tracker: t, emit: emit, health: make(map[string]*Health)}
}

func (s *Service) Tracker() *analytics.Tracker { return s.tracker }

// SetStablecoin gắn nguồn stablecoin. Tách khỏi New để replay/test có thể
// chạy mà không cần RPC riêng cho token.
func (s *Service) SetStablecoin(t *stablecoin.Tracker) { s.stable = t }

func (s *Service) Stablecoin() *stablecoin.Tracker { return s.stable }

// SetReserve gắn nguồn reserve của sàn (v1: ETH).
func (s *Service) SetReserve(t *reserve.Tracker) { s.reserve = t }

func (s *Service) Reserve() *reserve.Tracker { return s.reserve }

// SetPerp gắn nguồn perp (Bybit-ge REST).
func (s *Service) SetPerp(t *perp.Tracker) { s.perpt = t }

func (s *Service) Perp() *perp.Tracker { return s.perpt }

// SetBTCMetrics gắn bộ metrics dài hạn BTC (tab Tích sản).
func (s *Service) SetBTCMetrics(t *btcmetrics.Tracker) { s.btclt = t }

func (s *Service) BTCMetrics() *btcmetrics.Tracker { return s.btclt }

func (s *Service) Start(ctx context.Context, sources []chain.Source) {
	for _, src := range sources {
		s.tracker.Register(src)

		s.mu.Lock()
		s.health[src.Chain()] = &Health{Chain: src.Chain(), Symbol: src.Symbol(), Status: "connecting"}
		s.mu.Unlock()

		go s.consume(ctx, src)
	}
	if s.stable != nil {
		s.stable.Start(ctx)
	}
	if s.reserve != nil {
		s.reserve.Start(ctx)
	}
	if s.perpt != nil {
		s.perpt.Start(ctx)
	}
	if s.btclt != nil {
		s.btclt.Start(ctx)
	}
	go s.statsLoop(ctx)
}

func (s *Service) consume(ctx context.Context, src chain.Source) {
	ch := src.Run(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case b, ok := <-ch:
			if !ok {
				s.setStatus(src.Chain(), "down", "adapter dừng")
				return
			}
			whales := s.tracker.Observe(b)
			s.markSeen(src.Chain(), b)

			for _, w := range whales {
				if s.emit.Whale != nil {
					s.emit.Whale(w)
				}
			}
		}
	}
}

func (s *Service) markSeen(c string, b chain.Block) {
	now := time.Now().UnixMilli()
	s.mu.Lock()
	h := s.health[c]
	if h == nil {
		s.mu.Unlock()
		return
	}
	h.LastSeen = now
	if b.TS > 0 {
		h.LastBlockTS = b.TS
	}
	if b.Height > h.Height {
		h.Height = b.Height
	}
	h.Status = "live"
	h.Error = ""
	s.mu.Unlock()
}

func (s *Service) setStatus(c, status, errMsg string) {
	s.mu.Lock()
	if h := s.health[c]; h != nil {
		h.Status = status
		h.Error = errMsg
	}
	s.mu.Unlock()
}

// statsLoop phát snapshot 1s/lần: đây là nhịp đủ nhanh để thấy số nhảy,
// đủ chậm để không đánh sập client.
func (s *Service) statsLoop(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, c := range s.tracker.Chains() {
			if s.emit.Stats == nil {
				continue
			}
			if st, ok := s.tracker.Snapshot(c); ok {
				s.emit.Stats(st)
			}
		}
		s.emitStable()
		s.evaluateStaleness()
	}
}

// evaluateStaleness biến "im lặng" thành trạng thái hiển thị được. Đây là
// kiểu lỗi tệ nhất của dashboard on-chain: vẫn vẽ nhưng dữ liệu đã cũ.
// emitStable chỉ phát mỗi 5 nhịp: cung stablecoin đổi theo phút, đẩy 1s/lần
// chỉ làm client vẽ lại vô ích.
func (s *Service) emitStable() {
	if s.stable == nil || s.emit.Supply == nil {
		return
	}
	s.tick++
	if s.tick%5 != 0 {
		return
	}
	for _, sp := range s.stable.Snapshot() {
		s.emit.Supply(sp)
	}
}

func (s *Service) evaluateStaleness() {
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.health {
		if h.LastSeen == 0 {
			continue
		}
		age := now - h.LastSeen
		switch {
		case age > 5*60*1000:
			h.Status = "down"
		case age > 90*1000:
			h.Status = "stale"
		default:
			h.Status = "live"
		}
	}
}

func (s *Service) Health() []Health {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Health, 0, len(s.health))
	for _, h := range s.health {
		out = append(out, *h)
	}
	// thứ tự ổn định để UI không nhảy
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Chain < out[i].Chain {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// Sources dựng danh sách adapter mặc định; tách khỏi Start để test/replay
// truyền bộ khác.
func Sources() []chain.Source {
	return []chain.Source{
		chain.NewEthereum(),
		chain.NewBTC(),
	}
}

// ReplaySources dùng block đã capture, không gọi mạng.
func ReplaySources() []chain.Source {
	return []chain.Source{
		chain.NewReplayETH(),
		chain.NewReplayBTC(),
	}
}
