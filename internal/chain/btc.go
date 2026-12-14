package chain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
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
}

func NewBTC() *BTC {
	return &BTC{
		http:  &http.Client{Timeout: 30 * time.Second},
		floor: 250_000,
	}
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
					log.Printf("[chain/btc] block %s: %v", hash[:12], err)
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
					log.Printf("[chain/btc] block %d trang %d: %v", hdr.Height, idx, err)
					continue
				}
				pages[idx] = txs
			}
		}()
	}
	wg.Wait()

	blk := parseBTCBlock(hdr, pages)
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

	recipients := make(map[string]struct{}, hdr.TxCount)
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

func (b *BTC) tipHash(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, esploraBase+"/blocks/tip/hash", nil)
	if err != nil {
		return "", err
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("tip http %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (b *BTC) getJSON(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, esploraBase+path, nil)
	if err != nil {
		return err
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
