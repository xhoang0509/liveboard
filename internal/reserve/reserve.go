package reserve

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"

	"liveboard/internal/labels"
)

// Reserve là số dư cộng dồn của các ví đã label thuộc một entity trên một
// chain, kèm biến động 1h/24h. Đo bằng số dư ví chứ không bằng từng tx:
// transfer nội bộ giữa các ví của cùng một sàn (hot → cold) sẽ bị triệt tiêu
// đúng cách khi cộng theo entity, thay vì bị đếm nhầm thành outflow.
//
// Giới hạn phải nói rõ: đây chỉ là các ví ĐÃ LABEL trong seed, không phải
// toàn bộ reserve của sàn. Con số tuyệt đối vì vậy luôn nhỏ hơn reserve thật.
type Reserve struct {
	Chain         string  `json:"chain"`
	Symbol        string  `json:"symbol"`
	Entity        string  `json:"entity"`
	Wallets       int     `json:"wallets"`
	BalanceNative float64 `json:"balanceNative"`
	Delta1h       float64 `json:"delta1h"`
	Delta24h      float64 `json:"delta24h"`
	Has1h         bool    `json:"has1h"`
	Has24h        bool    `json:"has24h"`
	TS            int64   `json:"ts"`
}

type sampler interface {
	Balance(ctx context.Context, addr string) (float64, error)
}

type sample struct {
	ts       int64
	byEntity map[string]float64
}

type walletGroup struct {
	chain  string
	symbol string
	entity string
	addrs  []string
}

type Tracker struct {
	src    sampler
	groups []walletGroup
	poll   time.Duration

	mu         sync.RWMutex
	samples    []sample
	lastErr    map[string]string
	lastByAddr map[string]float64
}

const (
	// 8 ngày ở nhịp 1 phút, giống stablecoin.
	maxSamples  = 8 * 24 * 60
	chainSymbol = "ETH"
)

// NewTracker gom các label kind=exchange|custody theo (chain, entity).
// Hiện chỉ hỗ trợ chain EVM mà sampler đọc được (ETH); chain khác sẽ được
// thêm khi có BalanceReader tương ứng.
func NewTracker(src sampler, lbls []labels.Label) *Tracker {
	byKey := make(map[string]*walletGroup)
	for _, l := range lbls {
		if l.Kind != "exchange" && l.Kind != "custody" {
			continue
		}
		if l.Chain != "eth" {
			continue
		}
		key := l.Chain + "|" + l.Entity
		g, ok := byKey[key]
		if !ok {
			g = &walletGroup{chain: l.Chain, symbol: chainSymbol, entity: l.Entity}
			byKey[key] = g
		}
		g.addrs = append(g.addrs, l.Addr)
	}

	groups := make([]walletGroup, 0, len(byKey))
	for _, g := range byKey {
		sort.Strings(g.addrs)
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].entity < groups[j].entity })

	return &Tracker{
		src:        src,
		groups:     groups,
		poll:       time.Minute,
		lastErr:    make(map[string]string),
		lastByAddr: make(map[string]float64),
	}
}

func (t *Tracker) Start(ctx context.Context) {
	go func() {
		t.pollRound(ctx, time.Now().UnixMilli())
		tk := time.NewTicker(t.poll)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				t.pollRound(ctx, time.Now().UnixMilli())
			}
		}
	}()
}

// pollRound đọc toàn bộ ví một lần và ghi một mẫu tổng theo entity.
// Ví lỗi được bỏ qua trong mẫu này (đếm bằng số dư gần nhất nếu có) để một
// endpoint chết không làm số dư tụt giả tạo.
func (t *Tracker) pollRound(ctx context.Context, ts int64) {
	sums := make(map[string]float64, len(t.groups))
	anyOK := false

	for _, g := range t.groups {
		for _, addr := range g.addrs {
			bal, err := t.src.Balance(ctx, addr)
			if err != nil {
				t.mu.Lock()
				t.lastErr[addr] = err.Error()
				if last, ok := t.lastByAddr[addr]; ok {
					sums[g.entity] += last
				}
				t.mu.Unlock()
				log.Printf("[reserve] %s %s: %v", g.entity, addr, err)
				continue
			}
			t.mu.Lock()
			delete(t.lastErr, addr)
			t.lastByAddr[addr] = bal
			t.mu.Unlock()
			sums[g.entity] += bal
			anyOK = true
		}
	}
	if !anyOK {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.samples = append(t.samples, sample{ts: ts, byEntity: sums})
	if len(t.samples) > maxSamples {
		t.samples = t.samples[len(t.samples)-maxSamples:]
	}
}

func (at sample) entitySum(entity string) float64 { return at.byEntity[entity] }

// atOrBefore trả mẫu gần nhất không muộn hơn ts.
func (t *Tracker) atOrBefore(ts int64) (sample, bool) {
	for i := len(t.samples) - 1; i >= 0; i-- {
		if t.samples[i].ts <= ts {
			return t.samples[i], true
		}
	}
	return sample{}, false
}

func (t *Tracker) Snapshot() []Reserve {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if len(t.samples) == 0 {
		return nil
	}
	cur := t.samples[len(t.samples)-1]
	s1h, has1h := t.atOrBefore(cur.ts - 3_600_000)
	s24h, has24h := t.atOrBefore(cur.ts - 24*3_600_000)

	out := make([]Reserve, 0, len(t.groups))
	for _, g := range t.groups {
		r := Reserve{
			Chain:         g.chain,
			Symbol:        g.symbol,
			Entity:        g.entity,
			Wallets:       len(g.addrs),
			BalanceNative: cur.entitySum(g.entity),
			TS:            cur.ts,
			Has1h:         has1h,
			Has24h:        has24h,
		}
		if has1h {
			r.Delta1h = r.BalanceNative - s1h.entitySum(g.entity)
		}
		if has24h {
			r.Delta24h = r.BalanceNative - s24h.entitySum(g.entity)
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BalanceNative > out[j].BalanceNative })
	return out
}

// Health trả lỗi gần nhất theo địa chỉ (rỗng = mọi ví đều đọc được).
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

// Groups cho biết số ví đang theo dõi (để log/UI ghi rõ phạm vi).
func (t *Tracker) Groups() int { return len(t.groups) }
