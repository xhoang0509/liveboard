package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"liveboard/internal/analytics"
	"liveboard/internal/binance"
	"liveboard/internal/btcmetrics"
	"liveboard/internal/bybit"
	"liveboard/internal/chain"
	"liveboard/internal/exchange"
	"liveboard/internal/hub"
	"liveboard/internal/labels"
	"liveboard/internal/market"
	"liveboard/internal/mock"
	"liveboard/internal/onchain"
	"liveboard/internal/perf"
	"liveboard/internal/perp"
	"liveboard/internal/reserve"
	"liveboard/internal/stablecoin"
	"liveboard/internal/storage"
	"liveboard/internal/vnstock"
)

type Config struct {
	Addr      string
	WebDir    string
	Mock      bool
	Exchange  string // "" | "auto" | "binance" | "bybit" | "bybit-ge" ...
	WSHosts   []string
	RESTHosts []string
	Onchain   bool
	Replay    bool
	DBPath    string // đường dẫn SQLite; rỗng = tắt lưu trữ
}

type Server struct {
	cfg   Config
	store *market.Store
	hub   *hub.Hub
	ex    exchange.Exchange
	gen   *mock.Generator
	oc    *onchain.Service
	db    *storage.Store
	vn    *vnstock.Tracker
	vnCli *vnstock.Client
	perf  *perf.Tracker
	upgr  websocket.Upgrader

	statusMu sync.RWMutex
	status   string

	cacheMu sync.Mutex
	cache   map[string]cacheEntry
}

type cacheEntry struct {
	at   time.Time
	data []market.Candle
}

func New(cfg Config) *Server {
	if cfg.Addr == "" {
		cfg.Addr = ":8080"
	}
	if cfg.WebDir == "" {
		cfg.WebDir = "./web/dist"
	}

	s := &Server{
		cfg:    cfg,
		store:  market.NewStore(),
		hub:    hub.New(),
		status: "connecting",
		cache:  make(map[string]cacheEntry),
		upgr: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     func(*http.Request) bool { return true },
		},
	}

	// Nhiều client xem cùng symbol chỉ tạo đúng 1 subscription upstream.
	s.hub.OnFocus = func(add bool, f hub.Focus) {
		if s.ex == nil {
			return
		}
		if add {
			s.ex.Subscribe(f.Sym, f.IV)
		} else {
			s.ex.Unsubscribe(f.Sym, f.IV)
		}
	}

	return s
}

func (s *Server) Run(ctx context.Context) error {
	if s.cfg.DBPath != "" {
		db, err := storage.Open(s.cfg.DBPath)
		if err != nil {
			log.Printf("[db] mở %s lỗi (%v) — chạy tiếp không lưu trữ", s.cfg.DBPath, err)
		} else {
			s.db = db
			defer db.Close()
			log.Printf("[db] SQLite sẵn sàng tại %s", s.cfg.DBPath)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/klines", s.handleKlines)
	mux.HandleFunc("/api/tickers", s.handleTickers)
	mux.HandleFunc("/api/performance", s.handlePerformance)
	mux.HandleFunc("/api/onchain/health", s.handleOnchainHealth)
	mux.HandleFunc("/api/onchain/whales", s.handleOnchainWhales)
	mux.HandleFunc("/api/onchain/stats", s.handleOnchainStats)
	mux.HandleFunc("/api/onchain/flow", s.handleOnchainFlow)
	mux.HandleFunc("/api/onchain/stablecoins", s.handleOnchainStable)
	mux.HandleFunc("/api/onchain/reserves", s.handleOnchainReserves)
	mux.HandleFunc("/api/onchain/perp", s.handleOnchainPerp)
	mux.HandleFunc("/api/onchain/btc-metrics", s.handleBtcMetrics)
	mux.HandleFunc("/api/onchain/btc-metrics/history", s.handleBtcHistory)
	mux.HandleFunc("/api/vn/board", s.handleVnBoard)
	mux.HandleFunc("/api/vn/bars", s.handleVnBars)
	mux.HandleFunc("/api/vn/search", s.handleVnSearch)
	mux.HandleFunc("/api/vn/quote", s.handleVnQuote)
	mux.HandleFunc("/api/vn/profile", s.handleVnProfile)
	mux.HandleFunc("/", s.handleStatic)

	srv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go s.flushLoop(ctx)

	if s.cfg.Mock {
		s.gen = mock.New()
		s.setStatus("live")
		go s.gen.Run(ctx, s.store, s.hub)
	} else {
		s.ex = s.pickExchange(ctx)
		if s.ex == nil {
			s.setStatus("down")
			log.Printf("[exchange] không kết nối được nguồn nào — frontend sẽ báo lỗi")
		} else {
			s.ex.Start(ctx, s.handlers())

			// Giá tham chiếu 7d..1y: crawl nến ngày ở nền (chỉ một lần lúc
			// khởi động, sau đó refresh khi sang ngày UTC) để frontend nhân với
			// giá realtime thành % hiệu suất.
			s.perf = perf.New(s.ex.Klines, s.store.Symbols)
			go s.perf.Run(ctx)
		}
	}

	if s.cfg.Onchain && !s.cfg.Mock {
		s.startOnchain(ctx)
	}
	if !s.cfg.Mock {
		s.startVnStock(ctx)
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("liveboard listening on %s (mock=%v, exchange=%s, web=%s)",
			s.cfg.Addr, s.cfg.Mock, s.exchangeName(), s.cfg.WebDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

/* ---------------------------------------------------------------- exchange */

type candidate struct {
	name  string
	probe string
	// check chạy sau khi WS đã mở được — dùng để loại các mirror "mở cổng
	// nhưng rỗng dữ liệu" (bybit.nl chỉ có 12 cặp USDC).
	check func(context.Context) bool
	build func() exchange.Exchange
}

func candidates() []candidate {
	list := []candidate{
		{
			name:  "binance",
			probe: "wss://stream.binance.com:443/stream",
			// Binance chặn IP datacenter (Render/Cloud Run/VPS) bằng 418/451:
			// WS vẫn mở, exchangeInfo vẫn 200, nhưng klines hỏng -> phải thử
			// klines thật thì mới loại được nguồn "mở cổng nhưng vô dụng".
			check: func(ctx context.Context) bool { return binance.Usable(ctx) },
			build: func() exchange.Exchange { return binance.New(nil, nil) },
		},
	}
	for _, r := range bybit.Regions {
		r := r
		list = append(list, candidate{
			name:  r.Name,
			probe: r.WS,
			check: func(ctx context.Context) bool { return bybit.Usable(ctx, r) },
			build: func() exchange.Exchange { return bybit.NewFor(r) },
		})
	}
	return list
}

func (s *Server) pickExchange(ctx context.Context) exchange.Exchange {
	list := candidates()

	if want := s.cfg.Exchange; want != "" && want != "auto" {
		// "bybit" là alias: chọn region Bybit đầu tiên thật sự đủ dữ liệu.
		if want == "bybit" {
			if ex := autoPick(ctx, list, "bybit-"); ex != nil {
				return ex
			}
		}
		for _, c := range list {
			if c.name == want {
				log.Printf("[exchange] dùng %s (chỉ định)", c.name)
				return c.build()
			}
		}
		log.Printf("[exchange] không có %q, chuyển sang auto", want)
	}

	return autoPick(ctx, list, "")
}

// autoPick probe song song toàn bộ candidate rồi trả về cái đầu tiên (theo
// thứ tự ưu tiên) vượt qua cả probe WS lẫn check dữ liệu. prefix != "" thì
// chỉ xét các candidate có tên bắt đầu bằng prefix.
func autoPick(ctx context.Context, list []candidate, prefix string) exchange.Exchange {
	ok := make([]bool, len(list))
	var wg sync.WaitGroup
	for i, c := range list {
		wg.Add(1)
		go func(i int, c candidate) {
			defer wg.Done()
			passed := exchange.Reachable(ctx, c.probe, 4*time.Second)
			if passed && c.check != nil {
				passed = c.check(ctx)
			}
			ok[i] = passed
			log.Printf("[exchange] probe %-12s %v", c.name, passed)
		}(i, c)
	}
	wg.Wait()

	for i, c := range list {
		if !ok[i] || (prefix != "" && !strings.HasPrefix(c.name, prefix)) {
			continue
		}
		log.Printf("[exchange] chọn %s", c.name)
		return c.build()
	}
	return nil
}

func (s *Server) exchangeName() string {
	if s.cfg.Mock {
		return "mock"
	}
	if s.ex == nil {
		return "none"
	}
	return s.ex.Name()
}

func (s *Server) handlers() exchange.Handlers {
	return exchange.Handlers{
		Ticker: s.store.Upsert,
		Kline: func(sym, iv string, c market.Candle) {
			b, err := msg("kline", map[string]any{"symbol": sym, "interval": iv, "candle": c})
			if err != nil {
				return
			}
			s.hub.BroadcastFocus(hub.Focus{Sym: sym, IV: iv}, b)
		},
		Book: func(sym string, bids, asks [][2]float64) {
			b, err := msg("book", map[string]any{"symbol": sym, "bids": bids, "asks": asks})
			if err != nil {
				return
			}
			s.hub.BroadcastSymbol(sym, b)
		},
		Trade: func(sym string, t exchange.Trade) {
			b, err := msg("trade", map[string]any{
				"symbol": sym,
				"id":     strconv.FormatInt(t.ID, 10),
				"price":  t.Price,
				"qty":    t.Qty,
				"ts":     t.TS,
				"maker":  t.Maker,
			})
			if err != nil {
				return
			}
			s.hub.BroadcastSymbol(sym, b)
		},
		Status: s.setStatus,
	}
}

/* ------------------------------------------------------------------ fan-out */

// flushLoop là trái tim của relay: gom mọi thay đổi ticker và đẩy
// đúng 1 batch mỗi 120ms, thay vì forward từng message.
func (s *Server) flushLoop(ctx context.Context) {
	t := time.NewTicker(120 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			dirty := s.store.DrainDirty()
			if len(dirty) == 0 {
				continue
			}
			b, err := msg("tickers", dirty)
			if err != nil {
				continue
			}
			s.hub.Broadcast(b)
		}
	}
}

func (s *Server) setStatus(v string) {
	s.statusMu.Lock()
	changed := s.status != v
	s.status = v
	s.statusMu.Unlock()
	if !changed {
		return
	}
	b, _ := msg("status", map[string]any{"status": v})
	s.hub.Broadcast(b)
}

func (s *Server) getStatus() string {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	return s.status
}

/* ------------------------------------------------------------------ onchain */

func (s *Server) startOnchain(ctx context.Context) {
	lbl := labels.Load()
	tracker := analytics.NewTracker(lbl, s.store.Price)

	s.oc = onchain.New(tracker, onchain.Emit{
		Stats: func(st analytics.Stats) {
			b, err := msg("chain.stats", st)
			if err != nil {
				return
			}
			s.hub.Broadcast(b)
		},
		Whale: func(w analytics.Whale) {
			b, err := msg("whale.tx", w)
			if err != nil {
				return
			}
			s.hub.Broadcast(b)
		},
		Supply: func(sp stablecoin.Supply) {
			b, err := msg("stable.supply", sp)
			if err != nil {
				return
			}
			s.hub.Broadcast(b)
		},
		Mint: func(ev stablecoin.Event) {
			b, err := msg("stable.mint", ev)
			if err != nil {
				return
			}
			s.hub.Broadcast(b)
		},
	})

	// totalSupply() cần RPC riêng; replay thì bỏ qua để không phụ thuộc mạng.
	if !s.cfg.Replay {
		st := stablecoin.NewTracker(chain.NewERC20SupplyReader(), stablecoin.DefaultTokens)
		s.oc.SetStablecoin(st)

		// Reserve chỉ tính ví ETH đã label (seed). Số dư tuyệt đối vì vậy là
		// "phần đã biết", không phải toàn bộ reserve của sàn.
		s.oc.SetReserve(reserve.NewTracker(chain.NewBalanceReader(nil), lbl.List("eth")))
		s.oc.SetPerp(perp.NewTracker())

		if s.ex != nil {
			weekly := func(ctx context.Context) ([]market.Candle, error) {
				return s.ex.Klines(ctx, "BTCUSDT", "1w", 1000)
			}
			daily := func(ctx context.Context) ([]market.Candle, error) {
				return s.ex.Klines(ctx, "BTCUSDT", "1d", 1000)
			}
			btclt := btcmetrics.NewTracker(weekly, daily, nil)
			if s.db != nil {
				btclt.SetSink(s.db)
				if latest, err := s.db.LatestMetrics(ctx); err == nil && latest != nil {
					btclt.Restore(latest)
					log.Printf("[btcmetrics] khôi phục indicator từ SQLite lúc %s", time.UnixMilli(latest.TS).Format("2006-01-02 15:04"))
				}
				if n, err := s.db.PruneCandles(ctx, "1d", time.Now().AddDate(-5, 0, 0)); err == nil && n > 0 {
					log.Printf("[db] retention: đã xoá %d nến ngày quá 5 năm", n)
				}
			}
			s.oc.SetBTCMetrics(btclt)
		}
	}

	sources := onchain.Sources()
	if s.cfg.Replay {
		sources = onchain.ReplaySources()
		log.Printf("[onchain] chế độ replay: %d nguồn giả lập từ fixture", len(sources))
	} else {
		log.Printf("[onchain] bật: %d chain (%d label)", len(sources), lbl.Count())
	}
	s.oc.Start(ctx, sources)
}

func (s *Server) handleOnchainHealth(w http.ResponseWriter, _ *http.Request) {
	if s.oc == nil {
		writeJSON(w, map[string]any{"enabled": false, "chains": []any{}})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "chains": s.oc.Health()})
}

func (s *Server) handleOnchainWhales(w http.ResponseWriter, r *http.Request) {
	if s.oc == nil {
		writeJSON(w, []any{})
		return
	}
	minUSD := 0.0
	if v, err := strconv.ParseFloat(r.URL.Query().Get("min_usd"), 64); err == nil {
		minUSD = v
	}
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 500 {
		limit = v
	}
	writeJSON(w, s.oc.Tracker().RecentWhales(minUSD, limit))
}

func (s *Server) handleOnchainStats(w http.ResponseWriter, _ *http.Request) {
	if s.oc == nil {
		writeJSON(w, map[string]any{"chains": []any{}})
		return
	}
	trk := s.oc.Tracker()
	out := make([]analytics.Stats, 0, len(trk.Chains()))
	for _, c := range trk.Chains() {
		if st, ok := trk.Snapshot(c); ok {
			out = append(out, st)
		}
	}
	writeJSON(w, map[string]any{"chains": out})
}

func (s *Server) handleOnchainStable(w http.ResponseWriter, _ *http.Request) {
	if s.oc == nil || s.oc.Stablecoin() == nil {
		writeJSON(w, map[string]any{"enabled": false, "coins": []any{}, "mints": []any{}})
		return
	}
	st := s.oc.Stablecoin()
	writeJSON(w, map[string]any{
		"enabled": true,
		"coins":   st.Snapshot(),
		"mints":   st.Recent(40),
		"health":  st.Health(),
	})
}

func (s *Server) handleOnchainReserves(w http.ResponseWriter, _ *http.Request) {
	if s.oc == nil || s.oc.Reserve() == nil {
		writeJSON(w, map[string]any{"enabled": false, "reserves": []any{}})
		return
	}
	rt := s.oc.Reserve()
	writeJSON(w, map[string]any{
		"enabled":  true,
		"reserves": rt.Snapshot(),
		"health":   rt.Health(),
	})
}

func (s *Server) handleOnchainPerp(w http.ResponseWriter, _ *http.Request) {
	if s.oc == nil || s.oc.Perp() == nil {
		writeJSON(w, map[string]any{"enabled": false, "perps": []any{}})
		return
	}
	pt := s.oc.Perp()
	writeJSON(w, map[string]any{
		"enabled": true,
		"perps":   pt.Snapshot(),
		"health":  pt.Health(),
	})
}

func (s *Server) startVnStock(ctx context.Context) {
	s.vnCli = vnstock.NewClient()
	trk := vnstock.NewTracker(s.vnCli)
	trk.OnUpdate = func(b *vnstock.Board) {
		if msgBytes, err := msg("vn.board", b); err == nil {
			s.hub.Broadcast(msgBytes)
		}
	}
	s.vn = trk
	trk.Start(ctx)
	log.Printf("[vnstock] bật: %d mã VN30 + chỉ số qua VNDirect dchart", len(vnstock.VN30Symbols))
}

func (s *Server) handleVnBoard(w http.ResponseWriter, _ *http.Request) {
	if s.vn == nil || s.vn.Board() == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "board": s.vn.Board(), "health": s.vn.Health()})
}

func (s *Server) handleVnSearch(w http.ResponseWriter, r *http.Request) {
	q := vnstock.CleanSymbol(r.URL.Query().Get("q"))
	if len(q) > 30 {
		q = q[:30]
	}
	if q == "" {
		writeJSON(w, map[string]any{"enabled": true, "results": []any{}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	results, err := vnstock.NewClient().Search(ctx, q)
	if err != nil {
		writeJSON(w, map[string]any{"enabled": true, "results": []any{}, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "results": results})
}

func (s *Server) handleVnQuote(w http.ResponseWriter, r *http.Request) {
	sym := vnstock.CleanSymbol(r.URL.Query().Get("symbol"))
	if sym == "" {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	row, ok, err := vnstock.NewClient().Quote(ctx, sym)
	if err != nil || !ok {
		writeJSON(w, map[string]any{"enabled": true, "row": nil})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "row": row})
}

func (s *Server) handleVnProfile(w http.ResponseWriter, r *http.Request) {
	sym := vnstock.CleanSymbol(r.URL.Query().Get("symbol"))
	if sym == "" {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	client := s.vnCli
	if client == nil {
		client = vnstock.NewClient()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	prof, err := client.FetchProfile(ctx, sym)
	if err != nil {
		writeJSON(w, map[string]any{"enabled": true, "profile": nil, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "profile": prof})
}

func (s *Server) handleVnBars(w http.ResponseWriter, r *http.Request) {
	if s.vn == nil {
		writeJSON(w, map[string]any{"enabled": false, "bars": []any{}})
		return
	}
	sym := vnstock.CleanSymbol(r.URL.Query().Get("symbol"))
	if sym == "" {
		writeJSON(w, map[string]any{"enabled": false, "bars": []any{}, "error": "thiếu symbol"})
		return
	}
	res := r.URL.Query().Get("resolution")
	switch res {
	case "60", "15", "5", "1":
	default:
		res = "D"
	}
	now := time.Now()
	var from time.Time
	if res == "D" {
		from = now.AddDate(0, 0, -400)
	} else {
		from = now.AddDate(0, 0, -3)
	}
	client := s.vnCli
	if client == nil {
		client = vnstock.NewClient()
	}
	bars, err := client.FetchBars(r.Context(), sym, res, from, now.AddDate(0, 0, 1))
	if err != nil {
		writeJSON(w, map[string]any{"enabled": true, "bars": []any{}, "error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(bars))
	for _, b := range bars {
		out = append(out, map[string]any{
			"ts": b.TS * 1000, "open": b.Open, "high": b.High, "low": b.Low, "close": b.Close, "volume": b.Volume,
		})
	}
	writeJSON(w, map[string]any{"enabled": true, "symbol": sym, "resolution": res, "bars": out})
}

func (s *Server) handleBtcMetrics(w http.ResponseWriter, _ *http.Request) {
	if s.oc == nil || s.oc.BTCMetrics() == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	trk := s.oc.BTCMetrics()
	writeJSON(w, map[string]any{
		"enabled": true,
		"metrics": trk.Current(),
		"health":  trk.Health(),
	})
}

func (s *Server) handleBtcHistory(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, map[string]any{"enabled": false, "points": []any{}})
		return
	}
	hours := 720
	if v, err := strconv.Atoi(r.URL.Query().Get("hours")); err == nil && v > 0 && v <= 24*366 {
		hours = v
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	points, err := s.db.History(ctx, time.Now().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		writeJSON(w, map[string]any{"enabled": true, "points": []any{}, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "hours": hours, "points": points})
}

func (s *Server) handleOnchainFlow(w http.ResponseWriter, r *http.Request) {
	if s.oc == nil {
		writeJSON(w, []any{})
		return
	}
	c := r.URL.Query().Get("chain")
	if c == "" {
		c = "eth"
	}
	writeJSON(w, s.oc.Tracker().Flows(c))
}

/* ------------------------------------------------------------------ client */

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgr.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	c := s.hub.Add()
	defer func() {
		s.hub.Remove(c)
		_ = conn.Close()
	}()

	// Snapshot đầu tiên để client paint ngay, không phải chờ batch kế tiếp.
	if b, err := msg("snapshot", map[string]any{
		"tickers":    s.store.Snapshot(),
		"serverTime": time.Now().UnixMilli(),
		"exchange":   s.exchangeName(),
	}); err == nil {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_ = conn.WriteMessage(websocket.TextMessage, b)
	}
	if b, err := msg("status", map[string]any{"status": s.getStatus()}); err == nil {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_ = conn.WriteMessage(websocket.TextMessage, b)
	}

	// Snapshot on-chain: health + whale gần nhất + stats mỗi chain, để tab
	// On-chain có nội dung ngay khi mở, không phải chờ block kế tiếp.
	if s.oc != nil {
		trk := s.oc.Tracker()
		if b, err := msg("onchain.health", map[string]any{"chains": s.oc.Health()}); err == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = conn.WriteMessage(websocket.TextMessage, b)
		}
		for _, c := range trk.Chains() {
			if st, ok := trk.Snapshot(c); ok {
				if b, err := msg("chain.stats", st); err == nil {
					_ = conn.WriteMessage(websocket.TextMessage, b)
				}
			}
		}
		if b, err := msg("whale.list", map[string]any{"whales": trk.RecentWhales(0, 40)}); err == nil {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = conn.WriteMessage(websocket.TextMessage, b)
		}
		if s.vn != nil && s.vn.Board() != nil {
			if b, err := msg("vn.board", s.vn.Board()); err == nil {
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, b)
			}
		}
		if lt := s.oc.BTCMetrics(); lt != nil {
			if b, err := msg("btclt.list", map[string]any{"metrics": lt.Current()}); err == nil {
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, b)
			}
		}
		if pt := s.oc.Perp(); pt != nil {
			if b, err := msg("perp.list", map[string]any{"perps": pt.Snapshot()}); err == nil {
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, b)
			}
		}
		if rt := s.oc.Reserve(); rt != nil {
			if b, err := msg("reserve.list", map[string]any{"reserves": rt.Snapshot()}); err == nil {
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, b)
			}
		}
		if st := s.oc.Stablecoin(); st != nil {
			if b, err := msg("stable.list", map[string]any{
				"coins": st.Snapshot(), "mints": st.Recent(20),
			}); err == nil {
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, b)
			}
		}
	}

	go s.writePump(conn, c)
	s.readPump(conn, c)
	c.Close()
}

func (s *Server) writePump(conn *websocket.Conn, c *hub.Client) {
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-c.Done():
			return
		case b, ok := <-c.Send:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
				c.Close()
				return
			}
		case <-ping.C:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				c.Close()
				return
			}
		}
	}
}

func (s *Server) readPump(conn *websocket.Conn, c *hub.Client) {
	conn.SetReadLimit(1 << 12)
	_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	})

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))

		var cmd struct {
			Op       string `json:"op"`
			Symbol   string `json:"symbol"`
			Interval string `json:"interval"`
		}
		if err := json.Unmarshal(raw, &cmd); err != nil {
			continue
		}
		if cmd.Op == "focus" && cmd.Symbol != "" {
			iv := cmd.Interval
			if iv == "" {
				iv = "1m"
			}
			s.hub.SetFocus(c, strings.ToUpper(cmd.Symbol), iv)
		}
	}
}

/* -------------------------------------------------------------------- rest */

func (s *Server) handleKlines(w http.ResponseWriter, r *http.Request) {
	sym := strings.ToUpper(r.URL.Query().Get("symbol"))
	iv := r.URL.Query().Get("interval")
	if sym == "" {
		http.Error(w, "symbol is required", http.StatusBadRequest)
		return
	}
	if iv == "" {
		iv = "1m"
	}
	limit := 400
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 1000 {
		limit = v
	}

	key := s.exchangeName() + "|" + sym + "|" + iv + "|" + strconv.Itoa(limit)
	s.cacheMu.Lock()
	if e, ok := s.cache[key]; ok && time.Since(e.at) < 10*time.Second {
		s.cacheMu.Unlock()
		writeJSON(w, e.data)
		return
	}
	s.cacheMu.Unlock()

	var (
		candles []market.Candle
		err     error
	)
	switch {
	case s.cfg.Mock:
		candles = s.gen.Klines(sym, iv, limit)
	case s.ex == nil:
		err = errors.New("không có nguồn dữ liệu nào khả dụng")
	default:
		candles, err = s.ex.Klines(r.Context(), sym, iv, limit)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	s.cacheMu.Lock()
	s.cache[key] = cacheEntry{at: time.Now(), data: candles}
	s.cacheMu.Unlock()

	writeJSON(w, candles)
}

func (s *Server) handleTickers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"tickers":    s.store.Snapshot(),
		"serverTime": time.Now().UnixMilli(),
		"exchange":   s.exchangeName(),
	})
}

// handlePerformance trả close tham chiếu của từng kỳ hạn (7d/30d/90d/180d/1y).
// Frontend tự tính pct = last/ref - 1 với giá realtime nên % luôn chạy theo
// ticker, không cần thêm request nào.
func (s *Server) handlePerformance(w http.ResponseWriter, _ *http.Request) {
	refs := map[string]map[string]float64{}
	ready := false
	var asOf time.Time
	if s.perf != nil {
		refs, asOf, ready = s.perf.Snapshot()
	}
	resp := map[string]any{
		"ready":   ready,
		"periods": perf.Periods,
		"refs":    refs,
	}
	if !asOf.IsZero() {
		resp["asOf"] = asOf.UTC().Format(time.RFC3339)
	}
	writeJSON(w, resp)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"status":   s.getStatus(),
		"mock":     s.cfg.Mock,
		"exchange": s.exchangeName(),
		"tickers":  s.store.Count(),
		"clients":  s.hub.ClientCount(),
		"focuses":  len(s.hub.Focuses()),
	})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(s.cfg.WebDir, filepath.Clean("/"+r.URL.Path))
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		http.ServeFile(w, r, p)
		return
	}
	index := filepath.Join(s.cfg.WebDir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "frontend not built — chạy `make build` hoặc `npm run dev`", http.StatusNotFound)
		return
	}
	http.ServeFile(w, r, index)
}

/* ------------------------------------------------------------------ helpers */

func msg(t string, data any) ([]byte, error) {
	return json.Marshal(struct {
		T    string `json:"t"`
		Data any    `json:"data"`
	}{t, data})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
