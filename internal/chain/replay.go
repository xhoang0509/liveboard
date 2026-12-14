package chain

import (
	"context"
	_ "embed"
	"encoding/json"
	"log"
	"time"
)

//go:embed testdata/eth_block.json
var ethFixture []byte

//go:embed testdata/btc_block.json
var btcFixture []byte

// Replay phát lại block thật đã capture, không cần mạng. Dùng cho test và
// cho lúc mạng công ty siết chặt — pipeline phải chứng minh được mà không
// phụ thuộc RPC nào.
type Replay struct {
	chainName string
	symbol    string
	floor     float64
	every     time.Duration
	blocks    []Block
}

// Floor thấp hơn thực tế để fixture nhỏ vẫn tạo ra whale cho UI lúc demo.
const replayFloorUSD = 200_000

func NewReplayETH() *Replay {
	var hdr rawHeader
	if err := json.Unmarshal(ethFixture, &hdr); err != nil {
		log.Printf("[chain/replay] eth fixture: %v", err)
		return &Replay{chainName: "eth", symbol: "ETH", floor: replayFloorUSD, every: 3 * time.Second}
	}
	blk := parseEVMBlock("eth", hdr)
	return &Replay{
		chainName: "eth",
		symbol:    "ETH",
		floor:     replayFloorUSD,
		every:     3 * time.Second,
		blocks:    []Block{blk},
	}
}

func NewReplayBTC() *Replay {
	var f struct {
		Header rawBlock         `json:"header"`
		Pages  [][]rawEsploraTx `json:"pages"`
	}
	if err := json.Unmarshal(btcFixture, &f); err != nil {
		log.Printf("[chain/replay] btc fixture: %v", err)
		return &Replay{chainName: "btc", symbol: "BTC", floor: replayFloorUSD, every: 10 * time.Second}
	}
	blk := parseBTCBlock(f.Header, f.Pages)
	// Fixture lấy trang đầu của block: tx_count thật lớn hơn số tx có trong
	// fixture, nếu để nguyên thì tx/s của replay sẽ sai.
	blk.TxCount = len(f.Pages[0])
	return &Replay{
		chainName: "btc",
		symbol:    "BTC",
		floor:     replayFloorUSD,
		every:     10 * time.Second,
		blocks:    []Block{blk},
	}
}

func (r *Replay) Chain() string     { return r.chainName }
func (r *Replay) Symbol() string    { return r.symbol }
func (r *Replay) FloorUSD() float64 { return r.floor }

func (r *Replay) Run(ctx context.Context) <-chan Block {
	out := make(chan Block, 8)
	go func() {
		defer close(out)
		if len(r.blocks) == 0 {
			<-ctx.Done()
			return
		}
		t := time.NewTicker(r.every)
		defer t.Stop()

		var cycle int64
		emit := func() bool {
			src := r.blocks[cycle%int64(len(r.blocks))]
			blk := src
			// Dịch thời gian về "bây giờ" để cửa sổ 1h/24h và bucket giờ
			// hoạt động như dữ liệu thật.
			blk.TS = time.Now().UnixMilli()
			blk.Height = src.Height + cycle
			blk.Txs = make([]Tx, len(src.Txs))
			copy(blk.Txs, src.Txs)
			for i := range blk.Txs {
				blk.Txs[i].TS = blk.TS
				// Hash phải khác nhau mỗi vòng, nếu không dedupe sẽ chặn hết.
				blk.Txs[i].Hash = src.Txs[i].Hash + "-" + itoa(cycle)
			}
			cycle++
			select {
			case <-ctx.Done():
				return false
			case out <- blk:
				return true
			}
		}

		if !emit() {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !emit() {
					return
				}
			}
		}
	}()
	return out
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
