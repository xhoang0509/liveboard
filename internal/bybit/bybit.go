package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"liveboard/internal/exchange"
	"liveboard/internal/market"
)

const (
	readTimeout  = 90 * time.Second
	writeTimeout = 10 * time.Second
	pingInterval = 20 * time.Second
	tickerPoll   = 2 * time.Second
	bookDepth    = 20
)

// Bybit chạy nhiều instance khu vực: cùng API/stream, khác hostname và
// (quan trọng) khác danh sách cặp được niêm yết. Mạng doanh nghiệp hay chặn
// bybit.com nhưng lại cho qua các hostname khu vực, nên ta dò từng region.
type Region struct {
	Name string
	WS   string
	REST string
}

// Thứ tự ưu tiên: georgia và kazakhstan là mirror đầy đủ (300+ cặp spot);
// bybit.nl là instance hạn chế (12 cặp USDC) nên để cuối, chỉ dùng khi
// không còn gì khác.
var Regions = []Region{
	{Name: "bybit-ge", WS: "wss://stream.bybitgeorgia.ge/v5/public/spot", REST: "https://api.bybitgeorgia.ge"},
	{Name: "bybit-kz", WS: "wss://stream.bybit.kz/v5/public/spot", REST: "https://api.bybit.kz"},
	{Name: "bybit-nl", WS: "wss://stream.bybit.nl/v5/public/spot", REST: "https://api.bybit.nl"},
	{Name: "bybit", WS: "wss://stream.bybit.com/v5/public/spot", REST: "https://api.bybit.com"},
}

var defaultWSHosts = []string{
	Regions[0].WS,
	Regions[len(Regions)-1].WS,
}

var defaultRESTHosts = []string{
	Regions[0].REST,
	Regions[len(Regions)-1].REST,
}

var intervalToBybit = map[string]string{
	"1m": "1", "5m": "5", "15m": "15", "1h": "60", "4h": "240", "1d": "D", "1w": "W",
}

var bybitToInterval = map[string]string{
	"1": "1m", "5": "5m", "15": "15m", "60": "1h", "240": "4h", "D": "1d", "W": "1w",
}

// Usable cho biết region có thật sự phục vụ thị trường spot đầy đủ hay không.
// Instance hạn chế (vd. bybit.nl) chỉ niêm yết ~12 cặp USDC và không có
// BTCUSDT — WS vẫn mở nhưng dữ liệu vô dụng cho một cái bảng giá.
func Usable(ctx context.Context, r Region) bool {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(cctx, http.MethodGet, r.REST+"/v5/market/tickers?category=spot", nil)
	if err != nil {
		return false
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false
	}

	var out struct {
		RetCode int `json:"retCode"`
		Result  struct {
			List []struct {
				Symbol string `json:"symbol"`
			} `json:"list"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.RetCode != 0 {
		return false
	}

	usdt, btc := 0, false
	for _, x := range out.Result.List {
		if strings.HasSuffix(x.Symbol, "USDT") {
			usdt++
		}
		if x.Symbol == "BTCUSDT" {
			btc = true
		}
	}
	return btc && usdt >= 100
}

type book struct {
	bids map[string]float64
	asks map[string]float64
}

func newBook() *book {
	return &book{bids: make(map[string]float64, 64), asks: make(map[string]float64, 64)}
}

type Client struct {
	h exchange.Handlers

	name string

	wsHosts   []string
	restHosts []string

	mu      sync.Mutex
	hostIdx int
	restIdx int
	conn    *websocket.Conn
	ready   bool
	subs    map[string]struct{}
	books   map[string]*book

	writeMu sync.Mutex
}

func New() *Client {
	return &Client{
		name:      "bybit",
		wsHosts:   defaultWSHosts,
		restHosts: defaultRESTHosts,
		subs:      make(map[string]struct{}, 32),
		books:     make(map[string]*book, 8),
	}
}

// NewFor tạo adapter chỉ dùng đúng một region, không fallback — server đã
// tự chọn region nào thật sự phục vụ đủ cặp.
func NewFor(r Region) *Client {
	return &Client{
		name:      r.Name,
		wsHosts:   []string{r.WS},
		restHosts: []string{r.REST},
		subs:      make(map[string]struct{}, 32),
		books:     make(map[string]*book, 8),
	}
}

func (c *Client) Name() string {
	if c.name != "" {
		return c.name
	}
	return "bybit"
}

func (c *Client) Start(ctx context.Context, h exchange.Handlers) {
	c.h = h
	go c.supervise(ctx)
	go c.pollTickers(ctx)
}

/* ------------------------------------------------------------- focus/subs */

func (c *Client) Subscribe(sym, iv string) {
	c.changeArgs(true, c.argsFor(sym, iv)...)
}

func (c *Client) Unsubscribe(sym, iv string) {
	c.changeArgs(false, c.argsFor(sym, iv)...)
}

func (c *Client) argsFor(sym, iv string) []string {
	code, ok := intervalToBybit[iv]
	if !ok {
		code = "1"
	}
	return []string{
		"tickers." + sym,
		"orderbook.50." + sym,
		"publicTrade." + sym,
		"kline." + code + "." + sym,
	}
}

func (c *Client) changeArgs(add bool, args ...string) {
	c.mu.Lock()
	changed := make([]string, 0, len(args))
	for _, a := range args {
		_, exists := c.subs[a]
		if add && !exists {
			c.subs[a] = struct{}{}
			changed = append(changed, a)
		}
		if !add && exists {
			delete(c.subs, a)
			changed = append(changed, a)
		}
	}
	ready := c.ready
	c.mu.Unlock()

	if len(changed) == 0 || !ready {
		return
	}
	op := "subscribe"
	if !add {
		op = "unsubscribe"
	}
	c.sendArgs(op, changed)
}

// Bybit spot chỉ cho tối đa 10 args mỗi request.
func (c *Client) sendArgs(op string, args []string) {
	for len(args) > 0 {
		n := len(args)
		if n > 10 {
			n = 10
		}
		chunk := args[:n]
		args = args[n:]
		if err := c.write(map[string]any{"op": op, "args": chunk}); err != nil {
			log.Printf("[bybit] %s: %v", op, err)
			return
		}
	}
}

/* -------------------------------------------------------------- supervisor */

func (c *Client) supervise(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("[bybit] %s: %v", c.wsHost(), err)
			if time.Since(start) > time.Minute {
				c.resetHost()
			} else {
				c.rotateHost()
			}
		}
		c.status("down")

		sleep := time.Duration(float64(backoff) * (0.75 + rand.Float64()*0.5))
		select {
		case <-ctx.Done():
			return
		case <-time.After(sleep):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (c *Client) session(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	url := c.wsHost()
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second, EnableCompression: true}
	conn, resp, err := dialer.DialContext(dialCtx, url, nil)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial: %w (http %d)", err, resp.StatusCode)
		}
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	c.mu.Lock()
	c.conn = conn
	c.ready = true
	c.books = make(map[string]*book, 8)
	subs := make([]string, 0, len(c.subs))
	for s := range c.subs {
		subs = append(subs, s)
	}
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.ready = false
		c.conn = nil
		c.mu.Unlock()
	}()

	c.sendArgs("subscribe", subs)
	c.status("live")

	stopPing := make(chan struct{})
	defer close(stopPing)
	go func() {
		t := time.NewTicker(pingInterval)
		defer t.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-t.C:
				_ = c.write(map[string]any{"op": "ping"})
			}
		}
	}()

	conn.SetReadLimit(8 << 20)
	extend := func() { _ = conn.SetReadDeadline(time.Now().Add(readTimeout)) }
	extend()
	conn.SetPingHandler(func(appData string) error {
		extend()
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(writeTimeout))
	})
	conn.SetPongHandler(func(string) error {
		extend()
		return nil
	})

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		extend()
		c.dispatch(raw)
	}
}

func (c *Client) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("bybit: not connected")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	return conn.WriteMessage(websocket.TextMessage, b)
}

func (c *Client) status(s string) {
	if c.h.Status != nil {
		c.h.Status(s)
	}
}

/* ---------------------------------------------------------------- parsing */

type wsMsg struct {
	Op    string          `json:"op"`
	Topic string          `json:"topic"`
	Type  string          `json:"type"`
	Data  json.RawMessage `json:"data"`
}

func (c *Client) dispatch(raw []byte) {
	var m wsMsg
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	switch {
	case strings.HasPrefix(m.Topic, "tickers."):
		c.onTicker(m.Data)
	case strings.HasPrefix(m.Topic, "orderbook."):
		c.onOrderbook(m.Topic, m.Type, m.Data)
	case strings.HasPrefix(m.Topic, "publicTrade."):
		c.onTrades(m.Data)
	case strings.HasPrefix(m.Topic, "kline."):
		c.onKline(m.Topic, m.Data)
	}
}

type tickerData struct {
	Symbol       string `json:"symbol"`
	LastPrice    string `json:"lastPrice"`
	PrevPrice24h string `json:"prevPrice24h"`
	HighPrice24h string `json:"highPrice24h"`
	LowPrice24h  string `json:"lowPrice24h"`
	Price24hPcnt string `json:"price24hPcnt"`
	Turnover24h  string `json:"turnover24h"`
}

func (c *Client) onTicker(data json.RawMessage) {
	var d tickerData
	if err := json.Unmarshal(data, &d); err != nil || d.Symbol == "" {
		return
	}
	base, quote := market.SplitSymbol(d.Symbol)
	last := pf(d.LastPrice)
	if last <= 0 {
		return
	}
	c.h.Ticker(market.Ticker{
		Sym: d.Symbol, Base: base, Quote: quote,
		Last:     last,
		Open:     pf(d.PrevPrice24h),
		High:     pf(d.HighPrice24h),
		Low:      pf(d.LowPrice24h),
		QuoteVol: pf(d.Turnover24h),
		Chg:      pf(d.Price24hPcnt) * 100,
		TS:       time.Now().UnixMilli(),
	})
}

type obData struct {
	S string      `json:"s"`
	B [][2]string `json:"b"`
	A [][2]string `json:"a"`
	U int64       `json:"u"`
}

func (c *Client) onOrderbook(topic, typ string, data json.RawMessage) {
	var d obData
	if err := json.Unmarshal(data, &d); err != nil || d.S == "" {
		return
	}

	c.mu.Lock()
	bk, ok := c.books[d.S]
	if !ok || typ == "snapshot" {
		bk = newBook()
		c.books[d.S] = bk
	}
	applySide(bk.bids, d.B)
	applySide(bk.asks, d.A)
	bids := topLevels(bk.bids, false)
	asks := topLevels(bk.asks, true)
	c.mu.Unlock()

	c.h.Book(d.S, bids, asks)
}

func applySide(side map[string]float64, rows [][2]string) {
	for _, r := range rows {
		qty := pf(r[1])
		if qty == 0 {
			delete(side, r[0])
			continue
		}
		side[r[0]] = qty
	}
}

func topLevels(side map[string]float64, asc bool) [][2]float64 {
	out := make([][2]float64, 0, len(side))
	for p, q := range side {
		out = append(out, [2]float64{pf(p), q})
	}
	sort.Slice(out, func(i, j int) bool {
		if asc {
			return out[i][0] < out[j][0]
		}
		return out[i][0] > out[j][0]
	})
	if len(out) > bookDepth {
		out = out[:bookDepth]
	}
	return out
}

type tradeData struct {
	T    int64  `json:"T"`
	S    string `json:"s"`
	Side string `json:"S"`
	V    string `json:"v"`
	P    string `json:"p"`
	I    string `json:"i"`
}

func (c *Client) onTrades(data json.RawMessage) {
	var rows []tradeData
	if err := json.Unmarshal(data, &rows); err != nil {
		return
	}
	for _, t := range rows {
		id, err := strconv.ParseInt(t.I, 10, 64)
		if err != nil {
			id = t.T
		}
		c.h.Trade(t.S, exchange.Trade{
			ID:    id,
			Price: pf(t.P),
			Qty:   pf(t.V),
			TS:    t.T,
			// Bybit trả về phía taker: "Sell" => lệnh bán chủ động => đỏ.
			Maker: t.Side == "Sell",
		})
	}
}

type klineData struct {
	Start  int64  `json:"start"`
	Open   string `json:"open"`
	High   string `json:"high"`
	Low    string `json:"low"`
	Close  string `json:"close"`
	Volume string `json:"volume"`
}

func (c *Client) onKline(topic string, data json.RawMessage) {
	// kline.{interval}.{symbol}
	parts := strings.SplitN(topic, ".", 3)
	if len(parts) != 3 {
		return
	}
	iv := bybitToInterval[parts[1]]
	if iv == "" {
		return
	}
	sym := parts[2]

	var rows []klineData
	if err := json.Unmarshal(data, &rows); err != nil {
		return
	}
	for _, k := range rows {
		c.h.Kline(sym, iv, market.Candle{
			Time:   k.Start / 1000,
			Open:   pf(k.Open),
			High:   pf(k.High),
			Low:    pf(k.Low),
			Close:  pf(k.Close),
			Volume: pf(k.Volume),
		})
	}
}

/* ------------------------------------------------------------ ticker poll */

// Bybit không có stream "toàn bộ ticker" như !miniTicker@arr của Binance,
// nên bảng giá lấy bằng cách poll REST 2s/lần (1 request trả về mọi cặp spot).
func (c *Client) pollTickers(ctx context.Context) {
	c.pollOnce(ctx)
	t := time.NewTicker(tickerPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.pollOnce(ctx)
		}
	}
}

func (c *Client) pollOnce(ctx context.Context) {
	c.mu.Lock()
	start := c.restIdx
	hosts := append([]string(nil), c.restHosts...)
	c.mu.Unlock()

	for i := 0; i < len(hosts); i++ {
		host := hosts[(start+i)%len(hosts)]
		list, err := c.fetchTickers(ctx, host)
		if err != nil {
			continue
		}
		c.mu.Lock()
		c.restIdx = (start + i) % len(hosts)
		c.mu.Unlock()

		for _, d := range list {
			base, quote := market.SplitSymbol(d.Symbol)
			if quote != "USDT" {
				continue
			}
			last := pf(d.LastPrice)
			if last <= 0 {
				continue
			}
			c.h.Ticker(market.Ticker{
				Sym: d.Symbol, Base: base, Quote: quote,
				Last:     last,
				Open:     pf(d.PrevPrice24h),
				High:     pf(d.HighPrice24h),
				Low:      pf(d.LowPrice24h),
				QuoteVol: pf(d.Turnover24h),
				Chg:      pf(d.Price24hPcnt) * 100,
				TS:       time.Now().UnixMilli(),
			})
		}
		return
	}
}

func (c *Client) fetchTickers(ctx context.Context, host string) ([]tickerData, error) {
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(cctx, http.MethodGet, host+"/v5/market/tickers?category=spot", nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bybit: tickers http %d", resp.StatusCode)
	}

	var out struct {
		Result struct {
			List []tickerData `json:"list"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Result.List, nil
}

/* ------------------------------------------------------------------ klines */

func (c *Client) Klines(ctx context.Context, symbol, interval string, limit int) ([]market.Candle, error) {
	code, ok := intervalToBybit[interval]
	if !ok {
		code = "1"
	}

	c.mu.Lock()
	hosts := append([]string(nil), c.restHosts...)
	start := c.restIdx
	c.mu.Unlock()

	var lastErr error
	for i := 0; i < len(hosts); i++ {
		host := hosts[(start+i)%len(hosts)]
		candles, err := c.klinesFrom(ctx, host, symbol, code, limit)
		if err == nil {
			c.mu.Lock()
			c.restIdx = (start + i) % len(hosts)
			c.mu.Unlock()
			return candles, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("bybit: no rest host")
	}
	return nil, lastErr
}

func (c *Client) klinesFrom(ctx context.Context, host, symbol, code string, limit int) ([]market.Candle, error) {
	url := fmt.Sprintf("%s/v5/market/kline?category=spot&symbol=%s&interval=%s&limit=%d",
		host, symbol, code, limit)

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bybit: klines http %d", resp.StatusCode)
	}

	var out struct {
		RetCode int    `json:"retCode"`
		RetMsg  string `json:"retMsg"`
		Result  struct {
			List [][]string `json:"list"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.RetCode != 0 {
		return nil, fmt.Errorf("bybit: %s", out.RetMsg)
	}

	// Bybit trả về mới nhất trước -> đảo lại.
	rows := out.Result.List
	candles := make([]market.Candle, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if len(r) < 6 {
			continue
		}
		candles = append(candles, market.Candle{
			Time:   toInt64(r[0]) / 1000,
			Open:   pf(r[1]),
			High:   pf(r[2]),
			Low:    pf(r[3]),
			Close:  pf(r[4]),
			Volume: pf(r[5]),
		})
	}
	return candles, nil
}

/* ---------------------------------------------------------------- helpers */

var httpClient = &http.Client{Timeout: 15 * time.Second}

func (c *Client) wsHost() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wsHosts[c.hostIdx%len(c.wsHosts)]
}

func (c *Client) rotateHost() {
	c.mu.Lock()
	c.hostIdx = (c.hostIdx + 1) % len(c.wsHosts)
	c.mu.Unlock()
}

func (c *Client) resetHost() {
	c.mu.Lock()
	c.hostIdx = 0
	c.mu.Unlock()
}

func pf(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}

func toInt64(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}
