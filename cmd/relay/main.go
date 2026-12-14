package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"liveboard/internal/server"
)

func split(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func main() {
	addr := flag.String("addr", ":8080", "địa chỉ HTTP/WS")
	web := flag.String("web", "./web/dist", "thư mục build của frontend")
	mockMode := flag.Bool("mock", false, "sinh dữ liệu giả thay vì gọi sàn")
	exch := flag.String("exchange", "auto", "auto | binance | bybit | bybit-ge | bybit-kz | bybit-nl")
	wsHosts := flag.String("ws", "", "host WebSocket, phân tách bằng dấu phẩy (mặc định tự fallback)")
	restHosts := flag.String("rest", "", "host REST, phân tách bằng dấu phẩy (mặc định tự fallback)")
	onchain := flag.Bool("onchain", true, "bật phân tích on-chain (BTC, ETH)")
	replay := flag.Bool("replay", false, "phát lại block đã capture thay vì gọi mạng (cho on-chain)")
	dbPath := flag.String("db", "data/liveboard.db", "SQLite lưu indicator + nến theo khung (rỗng = tắt)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(server.Config{
		Addr:      *addr,
		WebDir:    *web,
		Mock:      *mockMode,
		Exchange:  *exch,
		WSHosts:   split(*wsHosts),
		RESTHosts: split(*restHosts),
		Onchain:   *onchain,
		Replay:    *replay,
		DBPath:    *dbPath,
	})

	if err := srv.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
