package chain

import (
	"context"
	"math"
)

// ERC20SupplyReader đọc trạng thái token ERC20 trực tiếp từ node.
//
// Vì sao không dùng DefiLlama cho mint/burn: API đó chỉ có granularity ngày,
// còn mint USDT/USDC xảy ra vài giờ một lần và cần biết trong vòng 1 phút.
// totalSupply() là con số duy nhất đúng ngay tại thời điểm hỏi.
type ERC20SupplyReader struct {
	rpc *rpcClient
}

// flashbots không whitelist eth_call (chỉ nhận eth_getBlockByNumber,
// eth_blockNumber…), nên reader này có danh sách endpoint riêng — dùng chung
// list với adapter block sẽ chỉ nhận lỗi "method không được whitelist".
var erc20RPC = []string{
	"https://eth-mainnet.public.blastapi.io",
	"https://eth-pokt.nodies.app",
}

func NewERC20SupplyReader() *ERC20SupplyReader {
	return &ERC20SupplyReader{rpc: newRPC("erc20", erc20RPC)}
}

// TotalSupply trả tổng cung đã chia decimals.
func (r *ERC20SupplyReader) TotalSupply(ctx context.Context, token string, decimals int) (float64, error) {
	var out string
	// selector của totalSupply() = 0x18160ddd
	err := r.rpc.call(ctx, "eth_call", []any{
		map[string]string{"to": token, "data": "0x18160ddd"},
		"latest",
	}, &out)
	if err != nil {
		return 0, err
	}
	return hexToFloat(out) / math.Pow10(decimals), nil
}

// BalanceReader đọc số dư native (ETH/BNB) bằng eth_getBalance.
// Endpoint mặc định dùng list của ERC20 vì cùng lý do whitelist ở trên.
type BalanceReader struct {
	rpc *rpcClient
}

func NewBalanceReader(urls []string) *BalanceReader {
	if len(urls) == 0 {
		urls = erc20RPC
	}
	return &BalanceReader{rpc: newRPC("balance", urls)}
}

// Balance trả số dư native của địa chỉ tại block mới nhất.
func (r *BalanceReader) Balance(ctx context.Context, addr string) (float64, error) {
	var out string
	if err := r.rpc.call(ctx, "eth_getBalance", []any{addr, "latest"}, &out); err != nil {
		return 0, err
	}
	return hexToFloat(out) / 1e18, nil
}
