package chain

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"strings"
	"time"
)

// RPC endpoints đã kiểm chứng từ mạng này (docs/spike-results.md).
// Thứ tự = mức ưu tiên; sai thì tự nhảy sang cái sau.
var ethRPC = []string{
	"https://rpc.flashbots.net",
	"https://eth-mainnet.public.blastapi.io",
}

var bscRPC = []string{
	"https://bsc-dataseed.binance.org",
	"https://bsc-dataseed1.defibit.io",
	"https://bsc-dataseed2.defibit.io",
}

// EVM là adapter dùng chung cho mọi chain EVM. ETH và BSC chỉ khác endpoint,
// tên và nhịp poll.
type EVM struct {
	name     string
	symbol   string
	floor    float64
	rpc      *rpcClient
	poll     time.Duration
	maxCatch int64
}

func NewEthereum() *EVM {
	return &EVM{
		name:     "eth",
		symbol:   "ETH",
		floor:    250_000,
		rpc:      newRPC("eth", ethRPC),
		poll:     3 * time.Second,
		maxCatch: 8,
	}
}

func NewBSC() *EVM {
	return &EVM{
		name:     "bsc",
		symbol:   "BNB",
		floor:    250_000,
		rpc:      newRPC("bsc", bscRPC),
		poll:     2 * time.Second,
		maxCatch: 10,
	}
}

func (e *EVM) Chain() string     { return e.name }
func (e *EVM) Symbol() string    { return e.symbol }
func (e *EVM) FloorUSD() float64 { return e.floor }

func (e *EVM) Run(ctx context.Context) <-chan Block {
	out := make(chan Block, 16)
	go func() {
		defer close(out)
		var last int64
		// Block đầu tiên: bắt đầu từ head, không quét lịch sử.
		if head, err := e.head(ctx); err == nil {
			last = head - 1
		}
		t := time.NewTicker(e.poll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			e.tick(ctx, out, &last)
		}
	}()
	return out
}

func (e *EVM) head(ctx context.Context) (int64, error) {
	var n string
	if err := e.rpc.call(ctx, "eth_blockNumber", []any{}, &n); err != nil {
		return 0, err
	}
	return hexToInt64(n), nil
}

func (e *EVM) tick(ctx context.Context, out chan<- Block, last *int64) {
	head, err := e.head(ctx)
	if err != nil {
		return
	}
	if head <= *last {
		return
	}
	// Tụt lại quá xa (máy ngủ, mạng đứt) thì bỏ phần cũ, không quét bù hàng trăm block.
	if head-*last > e.maxCatch {
		*last = head - e.maxCatch
	}
	for h := *last + 1; h <= head; h++ {
		blk, err := e.block(ctx, h)
		if err != nil {
			// Không nhảy *last: lần sau thử lại đúng block này.
			log.Printf("[chain/%s] block %d: %v", e.name, h, err)
			return
		}
		*last = h
		select {
		case <-ctx.Done():
			return
		case out <- blk:
		}
	}
}

type rawHeader struct {
	Number        string  `json:"number"`
	Timestamp     string  `json:"timestamp"`
	BaseFeePerGas string  `json:"baseFeePerGas"`
	GasUsed       string  `json:"gasUsed"`
	Transactions  []rawTx `json:"transactions"`
}

type rawTx struct {
	Hash     string  `json:"hash"`
	From     string  `json:"from"`
	To       *string `json:"to"`
	Value    string  `json:"value"`
	GasPrice string  `json:"gasPrice"`
}

func (e *EVM) block(ctx context.Context, height int64) (Block, error) {
	var hdr rawHeader
	if err := e.rpc.call(ctx, "eth_getBlockByNumber", []any{hexOf(height), true}, &hdr); err != nil {
		return Block{}, err
	}
	return parseEVMBlock(e.name, hdr), nil
}

// parseEVMBlock tách riêng khỏi RPC để test được bằng fixture (OC-702).
func parseEVMBlock(chainName string, hdr rawHeader) Block {
	blk := Block{
		Chain:   chainName,
		Height:  hexToInt64(hdr.Number),
		TS:      hexToInt64(hdr.Timestamp) * 1000,
		TxCount: len(hdr.Transactions),
	}

	baseFee := hexToFloat(hdr.BaseFeePerGas)
	blk.BaseFeeGwei = baseFee / 1e9
	blk.FeesNative = hexToFloat(hdr.GasUsed) * baseFee / 1e18

	senders := make(map[string]struct{}, len(hdr.Transactions))
	for _, t := range hdr.Transactions {
		from := strings.ToLower(t.From)
		senders[from] = struct{}{}

		value := hexToFloat(t.Value) / 1e18
		if value > 0 {
			blk.VolumeNative += value
		}

		to := ""
		if t.To != nil {
			to = strings.ToLower(*t.To)
		}
		if value > 0 && from != to {
			blk.Txs = append(blk.Txs, Tx{
				Hash:   t.Hash,
				From:   from,
				To:     to,
				Amount: value,
				TS:     blk.TS,
			})
		}
	}
	blk.ActiveAddr = len(senders)

	// Không mang cả nghìn tx qua channel; analytics chỉ cần tx lớn.
	capTxs(&blk.Txs, 200)
	blk.GasGwei = blk.BaseFeeGwei
	return blk
}

func capTxs(txs *[]Tx, n int) {
	if len(*txs) <= n {
		return
	}
	sort.Slice((*txs), func(i, j int) bool { return (*txs)[i].Amount > (*txs)[j].Amount })
	*txs = (*txs)[:n]
}

func hexOf(n int64) string {
	const digits = "0123456789abcdef"
	if n == 0 {
		return "0x0"
	}
	buf := make([]byte, 0, 16)
	for n > 0 {
		buf = append(buf, digits[n&0xf])
		n >>= 4
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return "0x" + string(buf)
}

var _ = json.Marshal
