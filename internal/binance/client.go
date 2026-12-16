package binance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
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
)

// Thứ tự fallback: 443 trước vì hay xuyên firewall hơn 9443,
// và data-stream.binance.vision thường không bị chặn ở các mạng doanh nghiệp.
var defaultWSHosts = []string{
	"wss://stream.binance.com:443",
	"wss://data-stream.binance.vision",
	"wss://stream.binance.com:9443",
}

var defaultRESTHosts = []string{
	"https://api.binance.com",
	"https://data-api.binance.vision",
}

type Client struct {
	h exchange.Handlers

	mu        sync.Mutex
	subs      map[string]struct{}
	conn      *websocket.Conn
	ready     bool
	wsHosts   []string
	restHosts []string
	hostIdx   int
	restIdx   int

	writeMu sync.Mutex
}

func New(wsHosts, restHosts []string) *Client {
	if len(wsHosts) == 0 {
		wsHosts = defaultWSHosts
	}
	if len(restHosts) == 0 {
		restHosts = defaultRESTHosts
	}
	return &Client{
		subs:      make(map[string]struct{}, 64),
		wsHosts:   wsHosts,
		restHosts: restHosts,
	}
}

func (c *Client) Name() string { return "binance" }

func (c *Client) Start(ctx context.Context, h exchange.Handlers) {
	c.h = h
	go c.supervise(ctx)
}

/* ------------------------------------------------------------- focus/subs */

func (c *Client) Subscribe(sym, iv string) {
	lower := strings.ToLower(sym)
	c.addStreams(
		lower+"@kline_"+iv,
		lower+"@depth20@100ms",
		lower+"@aggTrade",
	)
}

func (c *Client) Unsubscribe(sym, iv string) {
	lower := strings.ToLower(sym)
	c.removeStreams(
		lower+"@kline_"+iv,
		lower+"@depth20@100ms",
		lower+"@aggTrade",
	)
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
			log.Printf("[binance] %s: %v", c.wsHost(), err)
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

	url := c.wsHost() + "/stream"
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

	if len(subs) > 0 {
		if err := c.write(map[string]any{"method": "SUBSCRIBE", "params": subs, "id": time.Now().UnixNano()}); err != nil {
			return err
		}
	}

	conn.SetReadLimit(32 << 20)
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

	c.status("live")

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
		return errors.New("binance: not connected")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	return conn.WriteMessage(websocket.TextMessage, b)
}

func (c *Client) addStreams(streams ...string) {
	c.mu.Lock()
	add := make([]string, 0, len(streams))
	for _, s := range streams {
		if _, ok := c.subs[s]; ok {
			continue
		}
		c.subs[s] = struct{}{}
		add = append(add, s)
	}
	ready := c.ready
	c.mu.Unlock()

	if len(add) == 0 || !ready {
		return
	}
	_ = c.write(map[string]any{"method": "SUBSCRIBE", "params": add, "id": time.Now().UnixNano()})
}

func (c *Client) removeStreams(streams ...string) {
	c.mu.Lock()
	drop := make([]string, 0, len(streams))
	for _, s := range streams {
		if _, ok := c.subs[s]; !ok {
			continue
		}
		delete(c.subs, s)
		drop = append(drop, s)
	}
	ready := c.ready
	c.mu.Unlock()

	if len(drop) == 0 || !ready {
		return
	}
	_ = c.write(map[string]any{"method": "UNSUBSCRIBE", "params": drop, "id": time.Now().UnixNano()})
}

func (c *Client) status(s string) {
	if c.h.Status != nil {
		c.h.Status(s)
	}
}

/* ---------------------------------------------------------------- parsing */

type envelope struct {
	Stream string          `json:"stream"`
	Data   json.RawMessage `json:"data"`
}

func (c *Client) dispatch(raw []byte) {
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return
	}
	if e.Stream == "" || len(e.Data) == 0 {
		return
	}

	switch {
	case e.Stream == "!miniTicker@arr":
		c.onMiniTickers(e.Data)
	case strings.Contains(e.Stream, "@kline_"):
		c.onKline(e.Stream, e.Data)
	case strings.Contains(e.Stream, "@depth"):
		c.onDepth(e.Stream, e.Data)
	case strings.HasSuffix(e.Stream, "@aggTrade"):
		c.onAggTrade(e.Stream, e.Data)
	}
}

type rawMini struct {
	S string `json:"s"`
	C string `json:"c"`
	O string `json:"o"`
	H string `json:"h"`
	L string `json:"l"`
	Q string `json:"q"`
	E int64  `json:"E"`
}

func (c *Client) onMiniTickers(data json.RawMessage) {
	var rows []rawMini
	if err := json.Unmarshal(data, &rows); err != nil {
		return
	}
	for _, r := range rows {
		base, quote := market.SplitSymbol(r.S)
		switch quote {
		case "USDT", "USDC", "FDUSD":
		default:
			continue
		}
		last, open := pf(r.C), pf(r.O)
		if last <= 0 || open <= 0 {
			continue
		}
		c.h.Ticker(market.Ticker{
			Sym: r.S, Base: base, Quote: quote,
			Last: last, Open: open,
			High: pf(r.H), Low: pf(r.L),
			QuoteVol: pf(r.Q),
			Chg:      (last - open) / open * 100,
			TS:       r.E,
		})
	}
}

func (c *Client) onKline(stream string, data json.RawMessage) {
	i := strings.Index(stream, "@kline_")
	if i < 0 {
		return
	}
	sym := strings.ToUpper(stream[:i])
	iv := stream[i+len("@kline_"):]

	var k struct {
		E string `json:"e"`
		K struct {
			T int64  `json:"t"`
			O string `json:"o"`
			H string `json:"h"`
			L string `json:"l"`
			C string `json:"c"`
			V string `json:"v"`
		} `json:"k"`
	}
	if err := json.Unmarshal(data, &k); err != nil || k.E != "kline" {
		return
	}
	c.h.Kline(sym, iv, market.Candle{
		Time:   k.K.T / 1000,
		Open:   pf(k.K.O),
		High:   pf(k.K.H),
		Low:    pf(k.K.L),
		Close:  pf(k.K.C),
		Volume: pf(k.K.V),
	})
}

func (c *Client) onDepth(stream string, data json.RawMessage) {
	sym := strings.ToUpper(streamSymbol(stream))
	var d struct {
		Bids [][]string `json:"bids"`
		Asks [][]string `json:"asks"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return
	}
	c.h.Book(sym, levels(d.Bids), levels(d.Asks))
}

func (c *Client) onAggTrade(stream string, data json.RawMessage) {
	sym := strings.ToUpper(streamSymbol(stream))
	var t struct {
		A int64  `json:"a"`
		P string `json:"p"`
		Q string `json:"q"`
		T int64  `json:"T"`
		M bool   `json:"m"`
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return
	}
	c.h.Trade(sym, exchange.Trade{
		ID:    t.A,
		Price: pf(t.P),
		Qty:   pf(t.Q),
		TS:    t.T,
		Maker: t.M,
	})
}

/* -------------------------------------------------------------------- rest */

var httpClient = &http.Client{Timeout: 15 * time.Second}

func (c *Client) Klines(ctx context.Context, symbol, interval string, limit int) ([]market.Candle, error) {
	var lastErr error

	c.mu.Lock()
	hosts := append([]string(nil), c.restHosts...)
	start := c.restIdx
	c.mu.Unlock()

	for i := 0; i < len(hosts); i++ {
		host := hosts[(start+i)%len(hosts)]
		candles, err := c.klinesFrom(ctx, host, symbol, interval, limit)
		if err == nil {
			c.mu.Lock()
			c.restIdx = (start + i) % len(hosts)
			c.mu.Unlock()
			return candles, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("binance: no rest host")
	}
	return nil, lastErr
}

// Usable kiểm tra nguồn Binance thật sự dùng được từ máy này: REST klines phải
// trả 200 kèm dữ liệu. Chỉ probe WS là chưa đủ — IP datacenter (Render, Cloud
// Run, VPS) thường bị Binance chặn bằng 418/451: WS vẫn mở được, exchangeInfo
// vẫn 200, nhưng klines thì hỏng.
func Usable(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	for _, host := range defaultRESTHosts {
		url := host + "/api/v3/klines?symbol=BTCUSDT&interval=1m&limit=1"
		req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
		if err != nil {
			continue
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			continue
		}
		var rows [][]any
		err = json.NewDecoder(resp.Body).Decode(&rows)
		resp.Body.Close()
		if err == nil && resp.StatusCode == http.StatusOK && len(rows) > 0 {
			return true
		}
	}
	return false
}

func (c *Client) klinesFrom(ctx context.Context, host, symbol, interval string, limit int) ([]market.Candle, error) {
	url := fmt.Sprintf("%s/api/v3/klines?symbol=%s&interval=%s&limit=%d", host, symbol, interval, limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("binance: klines http %d", resp.StatusCode)
	}

	var rows [][]any
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]market.Candle, 0, len(rows))
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		out = append(out, market.Candle{
			Time:   toInt64(r[0]) / 1000,
			Open:   toFloat(r[1]),
			High:   toFloat(r[2]),
			Low:    toFloat(r[3]),
			Close:  toFloat(r[4]),
			Volume: toFloat(r[5]),
		})
	}
	return out, nil
}

/* ----------------------------------------------------------------- helpers */

func (c *Client) wsHost() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hostIdx >= len(c.wsHosts) {
		c.hostIdx = 0
	}
	return c.wsHosts[c.hostIdx]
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

func streamSymbol(stream string) string {
	if i := strings.Index(stream, "@"); i > 0 {
		return stream[:i]
	}
	return stream
}

func levels(rows [][]string) [][2]float64 {
	out := make([][2]float64, 0, len(rows))
	for _, r := range rows {
		if len(r) < 2 {
			continue
		}
		q := pf(r[1])
		if q <= 0 {
			continue
		}
		out = append(out, [2]float64{pf(r[0]), q})
	}
	return out
}

func pf(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	case float64:
		return x
	case json.Number:
		f, _ := x.Float64()
		return f
	}
	return 0
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	case float64:
		return int64(x)
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}
