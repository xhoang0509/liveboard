package chain

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func testBTC(base string) *BTC {
	return &BTC{
		http:         &http.Client{Timeout: 5 * time.Second},
		baseURL:      base,
		retryBase:    10 * time.Millisecond,
		rateInterval: 0,
	}
}

func TestGetJSONRetriesOn429(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	b := testBTC(srv.URL)
	var out struct {
		Ok bool `json:"ok"`
	}
	if err := b.getJSON(context.Background(), "/anything", &out); err != nil {
		t.Fatalf("phải thành công sau retry: %v", err)
	}
	if !out.Ok {
		t.Fatal("decode sai")
	}
	if hits.Load() != 3 {
		t.Fatalf("hits = %d, want 3 (2 lần 429 + 1 thành công)", hits.Load())
	}
}

func TestIngestMarksIncompleteWhenPageFails(t *testing.T) {
	txs := make([]string, 25)
	for i := range txs {
		// mỗi tx 0.1 BTC adjusted — dưới ngưỡng enrich dormant (5 BTC)
		txs[i] = fmt.Sprintf(`{"txid":"t%d","vin":[{"prevout":{"scriptpubkey_address":"alice","value":10000000}}],"vout":[{"scriptpubkey_type":"witness_v0_keyhash","scriptpubkey_address":"bob","value":10000000}],"fee":100}`, i)
	}
	page0 := "[" + txs[0]
	for _, x := range txs[1:] {
		page0 += "," + x
	}
	page0 += "]"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/block/abc":
			fmt.Fprint(w, `{"id":"abc","height":100,"timestamp":1700000000,"tx_count":50,"fee":0}`)
		case "/block/abc/txs/0":
			fmt.Fprint(w, page0)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	b := testBTC(srv.URL)
	blk, err := b.ingest(context.Background(), "abc")
	if err != nil {
		t.Fatalf("ingest một phần không được trả lỗi cứng: %v", err)
	}
	if !blk.Incomplete {
		t.Fatalf("thiếu 1/2 trang phải đánh dấu Incomplete: %+v", blk)
	}
	if blk.TxCount != 50 {
		t.Fatalf("txCount header = %d, want 50", blk.TxCount)
	}
}

func TestParseRetryAfter(t *testing.T) {
	if d := parseRetryAfter("2"); d != 2*time.Second {
		t.Fatalf("2 -> %v", d)
	}
	if d := parseRetryAfter("120"); d != 60*time.Second {
		t.Fatalf("120 phải cap 60s, got %v", d)
	}
	if d := parseRetryAfter(""); d != 0 {
		t.Fatalf("rỗng -> %v", d)
	}
	if d := parseRetryAfter("-5"); d != 0 {
		t.Fatalf("âm -> %v", d)
	}
}
