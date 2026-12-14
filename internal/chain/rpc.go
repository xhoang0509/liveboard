package chain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rpcClient là JSON-RPC có failover. Public RPC của chain này bị chặn khá
// thường xuyên (xem docs/spike-results.md) nên đổi endpoint là chuyện
// bình thường, không phải sự cố.
type rpcClient struct {
	name string
	urls []string
	http *http.Client

	mu  sync.Mutex
	idx int

	failMu   sync.Mutex
	lastFail map[string]time.Time
}

func newRPC(name string, urls []string) *rpcClient {
	return &rpcClient{
		name:     name,
		urls:     urls,
		http:     &http.Client{Timeout: 20 * time.Second},
		lastFail: make(map[string]time.Time),
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c *rpcClient) call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	start := c.idx
	c.mu.Unlock()

	var lastErr error
	for i := 0; i < len(c.urls); i++ {
		url := c.urls[(start+i)%len(c.urls)]
		if c.cooling(url) {
			continue
		}
		err := c.callOne(ctx, url, method, params, out)
		if err == nil {
			c.mu.Lock()
			c.idx = (start + i) % len(c.urls)
			c.mu.Unlock()
			return nil
		}
		lastErr = err
		c.markFail(url)
		log.Printf("[chain/%s] %s lỗi: %v", c.name, hostOf(url), err)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%s: không còn endpoint khả dụng", c.name)
	}
	return lastErr
}

func (c *rpcClient) callOne(ctx context.Context, url, method string, params any, out any) error {
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("http %d", resp.StatusCode)
	}

	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return err
	}
	if env.Error != nil {
		return fmt.Errorf("rpc %d: %s", env.Error.Code, env.Error.Message)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	return nil
}

// cooling tránh đập liên tục vào endpoint vừa lỗi, nhưng chỉ trong thời gian
// ngắn để vẫn quay lại được khi mạng hồi.
func (c *rpcClient) cooling(url string) bool {
	c.failMu.Lock()
	defer c.failMu.Unlock()
	t, ok := c.lastFail[url]
	return ok && time.Since(t) < 30*time.Second
}

func (c *rpcClient) markFail(url string) {
	c.failMu.Lock()
	c.lastFail[url] = time.Now()
	c.failMu.Unlock()
}

func hostOf(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	}
	if i := strings.Index(u, "/"); i >= 0 {
		u = u[:i]
	}
	return u
}

/* ------------------------------------------------------------- hex helpers */

func hexToInt64(s string) int64 {
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "0x"), 16, 64)
	if err != nil {
		return 0
	}
	return n
}

func hexToFloat(s string) float64 {
	if s == "" || s == "0x" {
		return 0
	}
	var n big.Int
	if _, ok := n.SetString(strings.TrimPrefix(s, "0x"), 16); !ok {
		return 0
	}
	f := new(big.Float).SetInt(&n)
	v, _ := f.Float64()
	return v
}

var errNoNewBlock = errors.New("chain: chưa có block mới")
