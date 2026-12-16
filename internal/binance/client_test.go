package binance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Binance chặn IP datacenter bằng 418/451: WS vẫn mở, exchangeInfo vẫn 200,
// nên Usable phải dựa vào klines thật.
func TestUsableRejectsBannedIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"code":-1003,"msg":"Way too many requests; IP banned"}`, http.StatusTeapot)
	}))
	defer srv.Close()

	old := defaultRESTHosts
	defaultRESTHosts = []string{srv.URL}
	defer func() { defaultRESTHosts = old }()

	if Usable(context.Background()) {
		t.Fatal("418 phải bị coi là không dùng được")
	}
}

func TestUsableAcceptsRealKlines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/klines" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[[1700000000000,"100","101","99","100.5","12",1700000059999,"0",10,"0","0","0"]]`))
	}))
	defer srv.Close()

	old := defaultRESTHosts
	defaultRESTHosts = []string{srv.URL}
	defer func() { defaultRESTHosts = old }()

	if !Usable(context.Background()) {
		t.Fatal("klines 200 có dữ liệu phải được chấp nhận")
	}
}

func TestUsableRejectsEmptyKlines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	old := defaultRESTHosts
	defaultRESTHosts = []string{srv.URL}
	defer func() { defaultRESTHosts = old }()

	if Usable(context.Background()) {
		t.Fatal("klines rỗng phải bị coi là không dùng được")
	}
}
