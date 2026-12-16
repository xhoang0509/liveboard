package analytics

import (
	"math"
	"sort"
	"sync"
	"time"

	"liveboard/internal/chain"
	"liveboard/internal/labels"
)

// Peer là một đầu của giao dịch, kèm nhãn nếu biết.
type Peer struct {
	Addr       string  `json:"addr"`
	Label      string  `json:"label,omitempty"`
	Entity     string  `json:"entity,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

type Whale struct {
	ID         string  `json:"id"`
	Chain      string  `json:"chain"`
	TS         int64   `json:"ts"`
	Hash       string  `json:"hash"`
	Symbol     string  `json:"symbol"`
	Amount     float64 `json:"amount"`
	USD        float64 `json:"usd"`
	From       Peer    `json:"from"`
	To         Peer    `json:"to"`
	Kind       string  `json:"kind"`
	Confidence float64 `json:"confidence"`
	Pending    bool    `json:"pending"`
	// Tuổi của đồng xu đầu vào (BTC). Chỉ set khi >= 365 ngày.
	DormantDays float64 `json:"dormantDays,omitempty"`
}

type Stats struct {
	Chain           string  `json:"chain"`
	Symbol          string  `json:"symbol"`
	TS              int64   `json:"ts"`
	Height          int64   `json:"height"`
	TxPerSec        float64 `json:"txPerSec"`
	TxCount1h       int     `json:"txCount1h"`
	VolumeUSD1h     float64 `json:"volumeUsd1h"`
	VolumeUSD24h    float64 `json:"volumeUsd24h"`
	ActiveAddr      int     `json:"activeAddr"`
	GasGwei         float64 `json:"gasGwei"`
	BaseFeeGwei     float64 `json:"baseFeeGwei"`
	MempoolTx       int     `json:"mempoolTx"`
	ZVolume         float64 `json:"zVolume"`
	BaselineBuckets int     `json:"baselineBuckets"`
	TxWindowSec     int     `json:"txWindowSec"`
	FloorUSD        float64 `json:"floorUsd"`
	PriceUSD        float64 `json:"priceUsd"`
}

// Flow là netflow theo entity trong 1 giờ.
// Dấu: Net > 0 = chảy VÀO sàn = bearish.
type Flow struct {
	Chain    string  `json:"chain"`
	Hour     int64   `json:"hour"`
	Entity   string  `json:"entity"`
	Inflow   float64 `json:"inflow"`
	Outflow  float64 `json:"outflow"`
	Net      float64 `json:"net"`
	USD      float64 `json:"usd"`
	Coverage float64 `json:"coverage"`
}

type sample struct {
	ts      int64
	txCount int
	volUSD  float64
}

type amount struct {
	ts  int64
	usd float64
}

type state struct {
	chain    string
	symbol   string
	floorUSD float64

	samples  []sample
	amounts  []amount
	baseline map[int][]float64 // bucket weekday*24+hour -> vol per block (USD)
	flow     map[string]*flowHour

	height     int64
	activeAddr int
	gas        float64
	baseFee    float64
	mempool    int
	lastTS     int64
}

type flowHour struct {
	hour    int64
	inflow  float64
	outflow float64
	labeled float64 // volume có nhãn, để tính coverage
	total   float64
	seen    bool
}

type Tracker struct {
	labels *labels.Set
	price  func(symbol string) float64

	mu     sync.Mutex
	chains map[string]*state
	seen   map[string]int64
	recent []Whale
}

const (
	maxAmounts  = 20000
	recentWhale = 400
	seenTTL     = 2 * time.Hour
)

func NewTracker(l *labels.Set, price func(string) float64) *Tracker {
	return &Tracker{
		labels: l,
		price:  price,
		chains: make(map[string]*state, 4),
		seen:   make(map[string]int64, 4096),
	}
}

func (t *Tracker) Register(src chain.Source) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := src.Chain()
	if _, ok := t.chains[c]; ok {
		return
	}
	t.chains[c] = &state{
		chain:    c,
		symbol:   src.Symbol(),
		floorUSD: src.FloorUSD(),
		baseline: make(map[int][]float64),
		flow:     make(map[string]*flowHour),
	}
}

// Observe nhận một block/lần quét, cập nhật thống kê và trả về whale mới.
func (t *Tracker) Observe(b chain.Block) []Whale {
	t.mu.Lock()
	defer t.mu.Unlock()

	st, ok := t.chains[b.Chain]
	if !ok {
		st = &state{chain: b.Chain, symbol: b.Chain, floorUSD: 1_000_000,
			baseline: make(map[int][]float64), flow: make(map[string]*flowHour)}
		t.chains[b.Chain] = st
	}

	price := t.priceFn(st.symbol)
	if price <= 0 {
		price = t.priceFn(st.symbol + "USDT")
	}

	now := time.Now().UnixMilli()
	st.lastTS = now
	st.mempool = b.MempoolTx
	if b.Height > st.height {
		st.height = b.Height
	}
	if b.GasGwei > 0 {
		st.gas = b.GasGwei
	}
	if b.BaseFeeGwei > 0 {
		st.baseFee = b.BaseFeeGwei
	}
	if b.ActiveAddr > 0 {
		st.activeAddr = b.ActiveAddr
	}

	// Mempool snapshot không có txCount/volume của block: không đưa vào
	// cửa sổ thống kê, tránh làm sai tx/s. Block quét thiếu trang
	// (Incomplete, vd 429 sau retry) cũng bỏ qua mẫu volume/txCount để
	// không làm bẩn baseline — whale lấy được vẫn xử lý ở dưới.
	if b.TxCount > 0 && !b.Incomplete {
		volUSD := b.VolumeNative * price
		st.samples = append(st.samples, sample{ts: b.TS, txCount: b.TxCount, volUSD: volUSD})
		st.trimSamples(now)

		if volUSD > 0 {
			st.addBaseline(b.TS, volUSD)
		}
		if b.TxCount > 0 && b.TS > 0 {
			st.txPerSecObserve(b)
		}
	}

	// Ngưỡng whale động: max(floor, p99 24h).
	thr := st.floorUSD
	if t, ok := percentile(st.amountList(), 0.99); ok {
		thr = math.Max(thr, t)
	}
	// Tx còn trong mempool chưa được trừ change (BTC) nên giá trị bị thổi
	// lên, đặc biệt với tx batch của sàn. Đòi gấp đôi ngưỡng mới báo.
	thrPending := thr * 2

	out := make([]Whale, 0, 4)
	for _, tx := range b.Txs {
		if tx.Amount <= 0 {
			continue
		}
		usd := tx.Amount * price
		st.amounts = append(st.amounts, amount{ts: now, usd: usd})
		if len(st.amounts) > maxAmounts {
			st.amounts = st.amounts[len(st.amounts)-maxAmounts:]
		}

		// Netflow cập nhật cho mọi tx có nhãn, kể cả dưới ngưỡng whale.
		t.applyFlow(st, b, tx, price)

		limit := thr
		if tx.Pending {
			limit = thrPending
		}
		if usd < limit {
			continue
		}
		if t.dupe(b.Chain, tx.Hash, now) {
			continue
		}

		w := Whale{
			ID:         b.Chain + ":" + tx.Hash,
			Chain:      b.Chain,
			TS:         tx.TS,
			Hash:       tx.Hash,
			Symbol:     st.symbol,
			Amount:     tx.Amount,
			USD:        usd,
			From:       t.peer(b.Chain, tx.From),
			To:         t.peer(b.Chain, tx.To),
			Kind:       "transfer",
			Confidence: 1,
			Pending:    tx.Pending,
		}
		if tx.InputAgeDays >= 365 {
			w.DormantDays = tx.InputAgeDays
		}
		w.Kind, w.Confidence = classify(w)
		out = append(out, w)
		t.recent = append(t.recent, w)
	}

	if len(t.recent) > recentWhale {
		t.recent = t.recent[len(t.recent)-recentWhale:]
	}
	if len(out) > 0 {
		t.pruneSeen(now)
	}
	return out
}

func (st *state) txPerSecObserve(b chain.Block) {
	// không cần lưu riêng: tx/s tính từ cửa sổ samples
}

func (st *state) trimSamples(now int64) {
	cut := now - int64((60 * time.Minute).Milliseconds())
	i := 0
	for i < len(st.samples) && st.samples[i].ts < cut {
		i++
	}
	if i > 0 {
		st.samples = st.samples[i:]
	}
}

func (st *state) addBaseline(tsMillis int64, volUSD float64) {
	tm := time.UnixMilli(tsMillis)
	bucket := int(tm.Weekday())*24 + tm.Hour()
	list := st.baseline[bucket]
	if len(list) >= 90 {
		list = list[1:]
	}
	st.baseline[bucket] = append(list, volUSD)
}

// txWindow chọn cửa sổ đo tx/s theo nhịp block thực tế: đủ dài để chứa vài
// block, nhưng không quá 1 giờ (khi đó tx/s mất ý nghĩa tức thời).
func (st *state) txWindow() int64 {
	const (
		minWin = int64(60_000)
		maxWin = int64(60 * 60_000)
	)
	if len(st.samples) < 3 {
		return minWin
	}
	gaps := make([]float64, 0, len(st.samples)-1)
	for i := 1; i < len(st.samples); i++ {
		d := st.samples[i].ts - st.samples[i-1].ts
		if d > 0 {
			gaps = append(gaps, float64(d))
		}
	}
	med, ok := median(gaps)
	if !ok || med <= 0 {
		return minWin
	}
	win := int64(med * 3)
	if win < minWin {
		return minWin
	}
	if win > maxWin {
		return maxWin
	}
	return win
}

func (st *state) amountList() []float64 {
	out := make([]float64, 0, len(st.amounts))
	cut := time.Now().Add(-24 * time.Hour).UnixMilli()
	for _, a := range st.amounts {
		if a.ts >= cut {
			out = append(out, a.usd)
		}
	}
	return out
}

func (t *Tracker) priceFn(symbol string) float64 {
	if t.price == nil {
		return 0
	}
	return t.price(symbol)
}

func (t *Tracker) peer(c, addr string) Peer {
	p := Peer{Addr: addr}
	if addr == "" {
		return p
	}
	if l, ok := t.labels.Resolve(c, addr); ok {
		p.Label = l.Name
		p.Entity = l.Entity
		p.Kind = l.Kind
		p.Confidence = l.Confidence
	}
	return p
}

// classify quyết định hướng đi. Đây là phần dễ sai nhất nên confidence
// luôn lấy từ nhãn, không mặc định 1.
func classify(w Whale) (kind string, conf float64) {
	switch {
	case w.To.Kind == "exchange" || w.To.Kind == "custody":
		return "exchange_in", w.To.Confidence
	case w.From.Kind == "exchange" || w.From.Kind == "custody":
		return "exchange_out", w.From.Confidence
	case w.To.Kind == "defi":
		return "defi_in", w.To.Confidence
	case w.From.Kind == "defi":
		return "defi_out", w.From.Confidence
	}
	return "transfer", 1
}

func (t *Tracker) applyFlow(st *state, b chain.Block, tx chain.Tx, price float64) {
	fromKind, toKind := "", ""
	var fromEntity, toEntity string
	if l, ok := t.labels.Resolve(b.Chain, tx.From); ok {
		fromKind, fromEntity = l.Kind, l.Entity
	}
	if l, ok := t.labels.Resolve(b.Chain, tx.To); ok {
		toKind, toEntity = l.Kind, l.Entity
	}
	if fromKind != "exchange" && toKind != "exchange" {
		return
	}

	hour := time.UnixMilli(tx.TS).Truncate(time.Hour)
	if tx.TS == 0 {
		hour = time.Now().Truncate(time.Hour)
	}
	key := hour.Unix()

	// BSC/ETH: một tx có thể vào hot wallet, tx khác ra cold wallet — cộng
	// theo entity để ra net của sàn, không theo từng ví.
	add := func(entity string, inflow, outflow float64) {
		h := st.flow[entity]
		if h == nil || h.hour != key {
			h = &flowHour{hour: key}
			st.flow[entity] = h
		}
		h.inflow += inflow
		h.outflow += outflow
		h.labeled += inflow + outflow
		h.total += tx.Amount
		h.seen = true
	}

	if toKind == "exchange" {
		// Vào sàn: ví nguồn là user (không label), chảy vào entity nhận.
		add(toEntity, tx.Amount, 0)
	}
	if fromKind == "exchange" {
		add(fromEntity, 0, tx.Amount)
	}
	_ = price
}

func (t *Tracker) dupe(chain, hash string, now int64) bool {
	if hash == "" {
		return false
	}
	key := chain + ":" + hash
	if _, ok := t.seen[key]; ok {
		return true
	}
	t.seen[key] = now
	return false
}

func (t *Tracker) pruneSeen(now int64) {
	cut := now - int64(seenTTL.Milliseconds())
	if len(t.seen) < 20000 {
		return
	}
	for k, ts := range t.seen {
		if ts < cut {
			delete(t.seen, k)
		}
	}
}

/* ---------------------------------------------------------------- read side */

func (t *Tracker) Snapshot(chain string) (Stats, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.chains[chain]
	if !ok {
		return Stats{}, false
	}

	price := t.priceFn(st.symbol)
	out := Stats{
		Chain:       st.chain,
		Symbol:      st.symbol,
		TS:          st.lastTS,
		Height:      st.height,
		ActiveAddr:  st.activeAddr,
		GasGwei:     st.gas,
		BaseFeeGwei: st.baseFee,
		MempoolTx:   st.mempool,
		FloorUSD:    st.floorUSD,
		PriceUSD:    price,
	}

	now := time.Now()
	cut1h := now.Add(-time.Hour).UnixMilli()
	cut24h := now.Add(-24 * time.Hour).UnixMilli()

	// tx/s lấy trên cửa sổ ít nhất 3 block gần nhất: BTC ra block 10 phút nên
	// cửa sổ 1 phút luôn ra 0 và trông như hỏng.
	winMs := st.txWindow()
	cutWin := now.UnixMilli() - winMs
	out.TxWindowSec = int(winMs / 1000)

	var tx1h, txWin int
	for _, s := range st.samples {
		if s.ts >= cut24h {
			out.VolumeUSD24h += s.volUSD
		}
		if s.ts >= cut1h {
			out.VolumeUSD1h += s.volUSD
			tx1h += s.txCount
		}
		if s.ts >= cutWin {
			txWin += s.txCount
		}
	}
	out.TxCount1h = tx1h
	out.TxPerSec = float64(txWin) / (float64(winMs) / 1000)

	// z của block vừa xong so với cùng thứ/giờ trong 90 ngày.
	if len(st.samples) > 0 {
		last := st.samples[len(st.samples)-1]
		tm := time.UnixMilli(last.ts)
		bucket := int(tm.Weekday())*24 + tm.Hour()
		hist := st.baseline[bucket]
		out.BaselineBuckets = len(hist)
		if len(hist) >= 20 {
			if med, ok := median(hist); ok {
				dev := make([]float64, 0, len(hist))
				for _, v := range hist {
					dev = append(dev, math.Abs(v-med))
				}
				if mad, ok := median(dev); ok {
					sigma := 1.4826 * mad
					if sigma > 1e-9 {
						out.ZVolume = (last.volUSD - med) / sigma
					}
				}
			}
		}
	}
	return out, true
}

func (t *Tracker) Chains() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, 0, len(t.chains))
	for c := range t.chains {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func (t *Tracker) RecentWhales(minUSD float64, limit int) []Whale {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Whale, 0, limit)
	for i := len(t.recent) - 1; i >= 0 && len(out) < limit; i-- {
		if t.recent[i].USD >= minUSD {
			out = append(out, t.recent[i])
		}
	}
	return out
}

func (t *Tracker) Flows(chain string) []Flow {
	t.mu.Lock()
	defer t.mu.Unlock()
	st, ok := t.chains[chain]
	if !ok {
		return nil
	}
	price := t.priceFn(st.symbol)
	out := make([]Flow, 0, len(st.flow))
	for entity, h := range st.flow {
		if !h.seen {
			continue
		}
		cov := 0.0
		if h.total > 0 {
			cov = math.Min(1, h.labeled/h.total)
		}
		out = append(out, Flow{
			Chain:    chain,
			Hour:     h.hour,
			Entity:   entity,
			Inflow:   h.inflow,
			Outflow:  h.outflow,
			Net:      h.inflow - h.outflow,
			USD:      (h.inflow - h.outflow) * price,
			Coverage: cov,
		})
	}
	sort.Slice(out, func(i, j int) bool { return math.Abs(out[i].USD) > math.Abs(out[j].USD) })
	return out
}

/* -------------------------------------------------------------------- math */

func percentile(xs []float64, p float64) (float64, bool) {
	if len(xs) < 100 {
		return 0, false
	}
	cp := make([]float64, len(xs))
	copy(cp, xs)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * p)
	return cp[idx], true
}

func median(xs []float64) (float64, bool) {
	if len(xs) == 0 {
		return 0, false
	}
	cp := make([]float64, len(xs))
	copy(cp, xs)
	sort.Float64s(cp)
	n := len(cp)
	if n%2 == 1 {
		return cp[n/2], true
	}
	return (cp[n/2-1] + cp[n/2]) / 2, true
}
