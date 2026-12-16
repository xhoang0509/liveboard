package chain

import "context"

// Tx là một giao dịch đã chuẩn hoá. Amount luôn tính bằng đơn vị native
// của chain (BTC, ETH, BNB...) để adapter không phải biết giá.
type Tx struct {
	Hash   string
	From   string
	To     string
	Amount float64
	TS     int64
	// Pending = còn trong mempool, chưa vào block. UI hiện mờ hơn.
	Pending bool
	// PrevTxID/InputAgeDays chỉ BTC dùng: txid của input đầu tiên và tuổi
	// (ngày) của đồng xu đó tại thời điểm block. 0 = không xác định.
	PrevTxID     string
	InputAgeDays float64
}

// Block là kết quả một lần quét. Adapter đã tự tính phần tổng hợp để
// analytics không phải biết đặc thù từng chain.
type Block struct {
	Chain  string
	Height int64
	TS     int64 // unix ms — thời điểm block (hoặc lúc quét, với mempool)

	TxCount int
	// Incomplete = quét thiếu một phần (vd bị 429 sau retry). Whale lấy
	// được vẫn hợp lệ, nhưng volume/txCount không dùng cho thống kê.
	Incomplete   bool
	VolumeNative float64 // transfer volume đã trừ change output (nếu chain hỗ trợ)
	FeesNative   float64
	GasGwei      float64
	BaseFeeGwei  float64
	ActiveAddr   int
	MempoolTx    int

	// Txs chỉ chứa các giao dịch lớn (adapter cắt bớt), không phải toàn block.
	Txs []Tx
}

// Source là một nguồn dữ liệu on-chain. Mỗi adapter tự lo reconnect/backoff
// và tự quyết định nhịp poll.
type Source interface {
	Chain() string
	Symbol() string
	// FloorUSD là ngưỡng whale tối thiểu, tính bằng USD, để analytics có
	// sàn tuyệt đối trước khi có đủ dữ liệu tính p99.
	FloorUSD() float64
	Run(ctx context.Context) <-chan Block
}
