package exchange

import (
	"context"
	"time"

	"github.com/gorilla/websocket"

	"liveboard/internal/market"
)

type Trade struct {
	ID    int64   `json:"id"`
	Price float64 `json:"price"`
	Qty   float64 `json:"qty"`
	TS    int64   `json:"ts"`
	Maker bool    `json:"maker"`
}

// Handlers là đầu ra duy nhất của một adapter. Server chỉ cần biết chừng này.
type Handlers struct {
	Ticker func(market.Ticker)
	Kline  func(sym, iv string, c market.Candle)
	Book   func(sym string, bids, asks [][2]float64)
	Trade  func(sym string, t Trade)
	Status func(string)
}

// Exchange là một nguồn dữ liệu realtime (Binance, Bybit, ...).
// Mọi thứ riêng của sàn nằm trong package của sàn đó.
type Exchange interface {
	Name() string
	Start(ctx context.Context, h Handlers)
	Subscribe(sym, iv string)
	Unsubscribe(sym, iv string)
	Klines(ctx context.Context, sym, iv string, limit int) ([]market.Candle, error)
}

// Reachable thử mở một WS connection thật rồi đóng lại — đây là cách duy nhất
// đáng tin để biết mạng có thông tới sàn hay không (REST có thể khác WS).
func Reachable(ctx context.Context, url string, timeout time.Duration) bool {
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	d := websocket.Dialer{HandshakeTimeout: timeout}
	c, _, err := d.DialContext(dctx, url, nil)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
