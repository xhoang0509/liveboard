package chain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	esploraBase = "https://blockstream.info/api"
	maxPages    = 400 // ~10k tx, quá thì dừng để không treo cả tiến trình
)

// BTC dùng Esplora của blockstream.info: không cần key, ổn định, và trả
// prevout đầy đủ — điều kiện để tính adjusted volume (trừ change).
type BTC struct {
	http  *http.Client
	floor float64

	baseURL string // mặc định esploraBase; test trỏ vào httptest server

	// Rate limit dùng chung cho mọi request esplora (kể cả mempool +
	// enrich dormant): ~2 req/s mặc định, tránh bị 429 khi page song song.
	rateMu       sync.Mutex
	rateNext     time.Time
	rateInterval time.Duration
	retryBase    time.Duration
}

func NewBTC() *BTC {
	return &BTC{
		http:         &http.Client{Timeout: 30 * time.Second},
		floor:        250_000,
		rateInterval: 500 * time.Millisecond,
		retryBase:    time.Second,
	}
}

func (b *BTC) base() string {
	if b.baseURL != "" {
		return b.baseURL
	}
	return esploraBase
}

func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func (b *BTC) Chain() string     { return "btc" }
func (b *BTC) Symbol() string    { return "BTC" }
func (b *BTC) FloorUSD() float64 { return b.floor }

func (b *BTC) Run(ctx context.Context) <-chan Block {
	out := make(chan Block, 8)

	// Mempool và block chạy song song: ingest một block mất ~1 phút (phải
	// page 25 tx/lần), nếu tuần tự thì mempool im lặng và health báo stale
	// sai trong khi dữ liệu vẫn đang về.
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		for {
			if mb, err := b.mempool(ctx); err == nil {
				select {
				case <-ctx.Done():
					return
				case out <- mb:
				}
			} else if ctx.Err() == nil {
				log.Printf("[chain/btc] mempool: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(20 * time.Second):
			}
		}
	}()

	go func() {
		defer wg.Done()
		var lastHash string
		for {
			if hash, err := b.tipHash(ctx); err != nil {
				if ctx.Err() == nil {
					log.Printf("[chain/btc] tip: %v", err)
				}
			} else if hash != lastHash {
				blk, err := b.ingest(ctx, hash)
				if err != nil {
					log.Printf("[chain/btc] block %s: %v", shortHash(hash), err)
				} else {
					lastHash = hash
					select {
					case <-ctx.Done():
						return
					case out <- blk:
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
		}
	}()

	go func() {
		wg.Wait()
		close(out)
	}()
	return out
}

/* ------------------------------------------------------------------ mempool */

type rawMempool struct {
	Count int64 `json:"count"`
	VSize int64 `json:"vsize"`
	Fee   int64 `json:"total_fee"`
}

func (b *BTC) mempool(ctx context.Context) (Block, error) {
	var mp rawMempool
	if err := b.getJSON(ctx, "/mempool", &mp); err != nil {
		return Block{}, err
	}

	// Esplora chỉ trả 10 tx gần nhất ở /mempool/recent và không kèm địa chỉ,
	// nên không dùng được làm feed cá mập: mẫu quá nhỏ, không quy được
	// nguồn/đích. Mempool chỉ dùng cho thống kê; whale đến từ block thật.
	return Block{
		Chain:      "btc",
		TS:         time.Now().UnixMilli(),
		TxCount:    0, // chỉ block mới có tx_count
		FeesNative: float64(mp.Fee) / 1e8,
		MempoolTx:  int(mp.Count),
	}, nil
}

/* -------------------------------------------------------------------- block */

type rawBlock struct {
	ID        string `json:"id"`
	Height    int64  `json:"height"`
	Timestamp int64  `json:"timestamp"`
	TxCount   int    `json:"tx_count"`
	Fee       int64  `json:"fee"`
}

type rawVout struct {
	Type  string `json:"scriptpubkey_type"`
	Addr  string `json:"scriptpubkey_address"`
	Value int64  `json:"value"`
}

type rawVin struct {
	TxID    string   `json:"txid"`
	Prevout *rawVout `json:"prevout"`
}

type rawEsploraTx struct {
	TxID string    `json:"txid"`
	Vin  []rawVin  `json:"vin"`
	Vout []rawVout `json:"vout"`
	Fee  int64     `json:"fee"`
}

func (b *BTC) ingest(ctx context.Context, hash string) (Block, error) {
	var hdr rawBlock
	if err := b.getJSON(ctx, "/block/"+hash, &hdr); err != nil {
		return Block{}, err
	}
	started := time.Now()
	log.Printf("[chain/btc] ingest block %d (%d tx)", hdr.Height, hdr.TxCount)

	// Esplora trả 25 tx/trang ⇒ block 5k tx là ~200 request. Tuần tự mất
	// ~6 phút (đo thực tế: ~2s/request); song song 4 luồng còn ~1 phút.
	pageSize := 25
	var first []rawEsploraTx
	if err := b.getJSON(ctx, fmt.Sprintf("/block/%s/txs/0", hash), &first); err != nil {
		return Block{}, err
	}
	if len(first) > 0 {
		pageSize = len(first)
	}

	total := (hdr.TxCount + pageSize - 1) / pageSize
	if total > maxPages {
		total = maxPages
	}
	if total < 1 {
		total = 1
	}

	pages := make([][]rawEsploraTx, total)
	pages[0] = first

	const workers = 4
	jobs := make(chan int, total)
	for i := 1; i < total; i++ {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	var failMu sync.Mutex
	failedPages := 0
	var lastPageErr error
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				var txs []rawEsploraTx
				path := fmt.Sprintf("/block/%s/txs/%d", hash, idx*pageSize)
				if err := b.getJSON(ctx, path, &txs); err != nil {
					// Không log từng trang (429 hàng loạt sẽ spam log);
					// đếm lại và báo cáo một lần sau khi xong block.
					failMu.Lock()
					failedPages++
					lastPageErr = err
					failMu.Unlock()
					continue
				}
				pages[idx] = txs
			}
		}()
	}
	wg.Wait()

	blk := parseBTCBlock(hdr, pages)
	if failedPages > 0 {
		blk.Incomplete = true
		log.Printf("[chain/btc] block %d THIẾU %d/%d trang sau retry (lỗi cuối: %v) — vẫn dùng whale lấy được, bỏ qua mẫu volume/txCount",
			hdr.Height, failedPages, total, lastPageErr)
	}
	b.enrichDormant(ctx, &blk)
	log.Printf("[chain/btc] block %d xong trong %s: %d tx, %.2f BTC adjusted",
		hdr.Height, time.Since(started).Round(time.Second), blk.TxCount, blk.VolumeNative)
	return blk, nil
}

// parseBTCBlock tách khỏi HTTP để test bằng fixture (OC-702) và để replay
// dùng lại đúng logic đang chạy thật.
func parseBTCBlock(hdr rawBlock, pages [][]rawEsploraTx) Block {
	blk := Block{
		Chain:   "btc",
		Height:  hdr.Height,
		TS:      hdr.Timestamp * 1000,
		TxCount: hdr.TxCount,
	}

	capHint := hdr.TxCount
	if capHint < 0 {
		capHint = 0
	}
	recipients := make(map[string]struct{}, capHint)
	var fees int64
	for _, txs := range pages {
		for _, tx := range txs {
			fees += tx.Fee
			amt := adjustedVolume(tx)
			blk.VolumeNative += amt
			for _, v := range tx.Vout {
				if v.Addr != "" {
					recipients[v.Addr] = struct{}{}
				}
			}
			if amt <= 0 {
				continue
			}
			blk.Txs = append(blk.Txs, Tx{
				Hash:     tx.TxID,
				From:     firstInputAddr(tx),
				To:       firstOutputAddr(tx),
				Amount:   amt,
				TS:       blk.TS,
				PrevTxID: firstInputTxID(tx),
			})
		}
	}

	blk.FeesNative = float64(fees) / 1e8
	blk.ActiveAddr = len(recipients)
	capTxs(&blk.Txs, 200)
	return blk
}

// adjustedVolume = tổng output trừ các output quay lại chính địa chỉ input
// (change) và OP_RETURN. Không trừ thì volume bị thổi 2–20x (spike SP-05).
func adjustedVolume(tx rawEsploraTx) float64 {
	inputs := make(map[string]struct{}, len(tx.Vin))
	for _, vin := range tx.Vin {
		if vin.Prevout != nil && vin.Prevout.Addr != "" {
			inputs[vin.Prevout.Addr] = struct{}{}
		}
	}
	var sum int64
	for _, v := range tx.Vout {
		if v.Type == "op_return" {
			continue
		}
		if _, isChange := inputs[v.Addr]; isChange && v.Addr != "" {
			continue
		}
		sum += v.Value
	}
	return float64(sum) / 1e8
}

func firstInputTxID(tx rawEsploraTx) string {
	for _, vin := range tx.Vin {
		if vin.TxID != "" {
			return vin.TxID
		}
	}
	return ""
}

// dormantDays đổi khoảng cách 2 block thành số ngày (~144 block/ngày).
func dormantDays(blockHeight, prevHeight int64) float64 {
	if prevHeight <= 0 || blockHeight <= prevHeight {
		return 0
	}
	return float64(blockHeight-prevHeight) / 144
}

type rawPrevTx struct {
	BlockHeight int64 `json:"block_height"`
}

// enrichDormant tra block_height của input đầu cho tối đa 20 ứng viên lớn
// nhất (>= 5 BTC) để gắn tuổi đồng xu. Giới hạn này giữ chi phí ở mức vài
// request/block thay vì hàng trăm.
func (b *BTC) enrichDormant(ctx context.Context, blk *Block) {
	candidates := 0
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range blk.Txs {
		if blk.Txs[i].Amount < 5 || blk.Txs[i].PrevTxID == "" {
			continue
		}
		candidates++
		if candidates > 20 {
			break
		}
		wg.Add(1)
		go func(tx *Tx) {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case sem <- struct{}{}:
			}
			defer func() { <-sem }()
			var prev rawPrevTx
			if err := b.getJSON(ctx, "/tx/"+tx.PrevTxID, &prev); err != nil {
				return
			}
			tx.InputAgeDays = dormantDays(blk.Height, prev.BlockHeight)
		}(&blk.Txs[i])
	}
	wg.Wait()
}

func firstInputAddr(tx rawEsploraTx) string {
	for _, vin := range tx.Vin {
		if vin.Prevout != nil && vin.Prevout.Addr != "" {
			return vin.Prevout.Addr
		}
	}
	return ""
}

func firstOutputAddr(tx rawEsploraTx) string {
	for _, v := range tx.Vout {
		if v.Addr != "" && v.Type != "op_return" {
			return v.Addr
		}
	}
	return ""
}

/* ------------------------------------------------------------------- http */

// waitRate giữ nhịp request toàn cục để không bị esplora trả 429 khi nhiều
// worker cùng page. Middleware đơn giản dạng "đặt chỗ" theo mốc thời gian.
func (b *BTC) waitRate(ctx context.Context) error {
	if b.rateInterval <= 0 {
		return nil
	}
	b.rateMu.Lock()
	now := time.Now()
	if b.rateNext.Before(now) {
		b.rateNext = now
	}
	wait := b.rateNext.Sub(now)
	b.rateNext = b.rateNext.Add(b.rateInterval)
	b.rateMu.Unlock()
	if wait <= 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		d := time.Duration(secs) * time.Second
		if d > 60*time.Second {
			d = 60 * time.Second
		}
		return d
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		if d < 0 {
			return 0
		}
		if d > 60*time.Second {
			d = 60 * time.Second
		}
		return d
	}
	return 0
}

func (b *BTC) tipHash(ctx context.Context) (string, error) {
	raw, err := b.fetchBytes(ctx, "/blocks/tip/hash")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

const maxAttempts = 6

// fetchBytes là lõi HTTP có retry dùng chung cho getJSON và tipHash:
// backoff mũ + jitter khi bị 429/5xx/lỗi mạng/timeout, tôn trọng
// Retry-After. Hết lượt thử thì trả error — không panic, không chết tiến
// trình; vòng lặp phía trên sẽ thử lại ở chu kỳ sau.
func (b *BTC) fetchBytes(ctx context.Context, path string) ([]byte, error) {
	var lastErr error
	var retryAfter time.Duration
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			backoff := b.retryBase << (attempt - 1)
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
			if retryAfter > backoff {
				backoff = retryAfter
			}
			backoff += time.Duration(rand.IntN(250)) * time.Millisecond
			retryAfter = 0
			t := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			case <-t.C:
			}
		}
		if err := b.waitRate(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base()+path, nil)
		if err != nil {
			return nil, err
		}
		resp, err := b.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
			lastErr = fmt.Errorf("http %d", resp.StatusCode)
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, fmt.Errorf("http %d", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		return body, nil
	}
	return nil, fmt.Errorf("%s thất bại sau %d lần thử: %w", path, maxAttempts, lastErr)
}

func (b *BTC) getJSON(ctx context.Context, path string, out any) error {
	body, err := b.fetchBytes(ctx, path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}
