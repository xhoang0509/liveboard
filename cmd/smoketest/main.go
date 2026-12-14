// smoketest: kiem tra tung gateway WS co "chinh thong + khong can API key" hay khong.
//
//	go run ./cmd/smoketest -ex binance
//	go run ./cmd/smoketest -ex okx -n 5
//	go run ./cmd/smoketest -ex all        # thu lan luot tat ca
//
// Luu y: cac domain exchange bi chan boi Cloudflare Gateway cua mang cong ty,
// nen phai chay tren VPS / hotspot di dong / may nha.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type target struct {
	url   string
	sub   any // nil => subscribe bang URL (combined stream)
	order []string
}

var targets = map[string]target{
	"binance": {
		url: "wss://stream.binance.com:9443/stream?streams=btcusdt@bookTicker/btcusdt@miniTicker",
	},
	"binance-vision": {
		url: "wss://data-stream.binance.vision/stream?streams=btcusdt@bookTicker/btcusdt@miniTicker",
	},
	"bybit": {
		url: "wss://stream.bybit.com/v5/public/linear",
		sub: map[string]any{"op": "subscribe", "args": []string{"tickers.BTCUSDT", "publicTrade.BTCUSDT"}},
	},
	"okx": {
		url: "wss://ws.okx.com:8443/ws/v5/public",
		sub: map[string]any{"op": "subscribe", "args": []map[string]string{
			{"channel": "tickers", "instId": "BTC-USDT"},
		}},
	},
	"coinbase": {
		url: "wss://ws-feed.exchange.coinbase.com",
		sub: map[string]any{"type": "subscribe", "product_ids": []string{"BTC-USD"}, "channels": []string{"ticker"}},
	},
	"kraken": {
		url: "wss://ws.kraken.com/v2",
		sub: map[string]any{"method": "subscribe", "params": map[string]any{"channel": "ticker", "symbol": []string{"BTC/USD"}}},
	},
	"bitget": {
		url: "wss://ws.bitget.com/v2/ws/public",
		sub: map[string]any{"op": "subscribe", "args": []map[string]string{
			{"instType": "SPOT", "channel": "ticker", "instId": "BTCUSDT"},
		}},
	},
	"gate": {
		url: "wss://api.gateio.ws/ws/v4/",
		sub: map[string]any{"time": time.Now().Unix(), "channel": "spot.tickers", "event": "subscribe", "payload": []string{"BTC_USDT"}},
	},
	"mexc": {
		url: "wss://wbs.mexc.com/ws",
		sub: map[string]any{"method": "SUBSCRIPTION", "params": []string{"spot@public.miniTicker.v3.api@BTCUSDT"}},
	},
	"bitfinex": {
		url: "wss://api-pub.bitfinex.com/ws/2",
		sub: map[string]any{"event": "subscribe", "channel": "ticker", "symbol": "tBTCUSD"},
	},
	"deribit": {
		url: "wss://www.deribit.com/ws/api/v2",
		sub: map[string]any{"jsonrpc": "2.0", "id": 1, "method": "public/subscribe",
			"params": map[string]any{"channels": []string{"ticker.BTC-PERPETUAL.raw"}}},
	},
}

func main() {
	ex := flag.String("ex", "binance", "ten gateway, hoac 'all'")
	n := flag.Int("n", 3, "so message in ra")
	dur := flag.Duration("t", 10*time.Second, "thoi gian cho toi da")
	raw := flag.Bool("raw", false, "in full payload")
	flag.Parse()

	names := []string{*ex}
	if *ex == "all" {
		names = names[:0]
		for k := range targets {
			names = append(names, k)
		}
	}

	fail := 0
	for _, name := range names {
		t, ok := targets[name]
		if !ok {
			fmt.Printf("%-15s BO QUA (khong co trong danh sach)\n", name)
			continue
		}
		if err := probe(name, t, *n, *dur, *raw); err != nil {
			fmt.Printf("%-15s FAIL  %v\n", name, err)
			fail++
			continue
		}
		fmt.Printf("%-15s OK\n", name)
	}
	if fail > 0 {
		os.Exit(1)
	}
}

func probe(name string, t target, n int, dur time.Duration, raw bool) error {
	d := websocket.Dialer{HandshakeTimeout: 10 * time.Second, EnableCompression: true}
	c, resp, err := d.Dial(t.url, nil)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("dial: %w (http %d)", err, resp.StatusCode)
		}
		return fmt.Errorf("dial: %w", err)
	}
	defer c.Close()

	if t.sub != nil {
		if err := c.WriteJSON(t.sub); err != nil {
			return fmt.Errorf("subscribe: %w", err)
		}
	}

	deadline := time.Now().Add(dur)
	got := 0
	for got < n && time.Now().Before(deadline) {
		_ = c.SetReadDeadline(deadline)
		_, msg, err := c.ReadMessage()
		if err != nil {
			return fmt.Errorf("read sau %d msg: %w", got, err)
		}
		got++
		if raw {
			fmt.Printf("  %s\n", msg)
			continue
		}
		fmt.Printf("  %s\n", preview(msg, 160))
	}
	if got == 0 {
		return fmt.Errorf("khong nhan duoc message nao trong %s", dur)
	}
	return nil
}

func preview(b []byte, max int) string {
	s := strings.TrimSpace(string(b))
	var v any
	if json.Unmarshal(b, &v) == nil {
		if compact, err := json.Marshal(v); err == nil {
			s = string(compact)
		}
	}
	if len(s) > max {
		return s[:max] + "..."
	}
	return s
}
