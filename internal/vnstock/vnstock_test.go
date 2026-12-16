package vnstock

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseDChart(t *testing.T) {
	body := []byte(`{"t":[1735776000,1735862400],"c":[1269.71,1254.59],"o":[1268.96,1254.59],"h":[1271.13,1260],"l":[1263.25,1250],"v":[371654586,504666610],"s":"ok"}`)
	bars, err := ParseDChart(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 2 || bars[0].Close != 1269.71 || bars[1].Volume != 504666610 {
		t.Fatalf("parse sai: %+v", bars)
	}
}

func TestRowFromBarsChangePct(t *testing.T) {
	bars := []Bar{
		{TS: 100, Close: 50, Volume: 1000},
		{TS: 200, Close: 53.5, Volume: 2000},
	}
	row, ok := RowFromBars("VCB", bars)
	if !ok {
		t.Fatal("phải có row")
	}
	if row.Close != 53.5 || row.PrevClose != 50 {
		t.Fatalf("close/prev sai: %+v", row)
	}
	// (53.5-50)/50 = +7%
	if diff := row.ChangePct - 7; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("changePct = %v, want 7", row.ChangePct)
	}
	if row.TS != 200000 {
		t.Fatalf("ts phải là milliseconds: %d", row.TS)
	}
}

func TestSessionClassification(t *testing.T) {
	loc := vnLocation
	cases := []struct {
		hour, min int
		want      string
	}{
		{8, 30, "pre"},
		{9, 5, "ato"},
		{10, 0, "trading"},
		{12, 0, "lunch"},
		{13, 30, "trading"},
		{14, 50, "atc"},
		{15, 30, "closed"},
	}
	// 2026-01-05 là Thứ Hai.
	for _, c := range cases {
		ts := time.Date(2026, 1, 5, c.hour, c.min, 0, 0, loc)
		if got := Session(ts); got != c.want {
			t.Errorf("%02d:%02d session = %s, want %s", c.hour, c.min, got, c.want)
		}
	}
	// Thứ Bảy 2026-01-03 đóng cửa cả ngày.
	sat := time.Date(2026, 1, 3, 10, 0, 0, 0, loc)
	if got := Session(sat); got != "closed" {
		t.Errorf("thứ 7 phải closed, got %s", got)
	}
}

type fakeFetcher struct {
	bars map[string][]Bar
}

func (f fakeFetcher) FetchBars(_ context.Context, symbol, _ string, _, _ time.Time) ([]Bar, error) {
	return f.bars[symbol], nil
}

func TestPollBuildsBoard(t *testing.T) {
	fake := fakeFetcher{bars: map[string][]Bar{
		"VNINDEX": {{TS: 100, Close: 1700}, {TS: 200, Close: 1717}},
		"VCB":     {{TS: 100, Close: 60}, {TS: 200, Close: 63}},
	}}
	trk := NewTracker(fake)
	trk.symbols = []string{"VCB"}
	board := trk.poll(context.Background())
	if board == nil {
		t.Fatal("poll phải tạo board")
	}
	if len(board.Indices) != 1 || board.Indices[0].Symbol != "VNINDEX" {
		t.Fatalf("indices sai: %+v", board.Indices)
	}
	if len(board.Stocks) != 1 || board.Stocks[0].Symbol != "VCB" {
		t.Fatalf("stocks sai: %+v", board.Stocks)
	}
	// 63/60 = +5% — dưới biên trần HOSE 7% nên chưa chạm trần.
	if diff := board.Stocks[0].ChangePct - 5; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("chg = %v, want 5", board.Stocks[0].ChangePct)
	}
	if trk.Board() == nil {
		t.Fatal("Board() phải trả board vừa poll")
	}
}

func TestParseSearch(t *testing.T) {
	body := []byte(`[{"symbol":"vcb","full_name":"VCB","description":"Vietcombank","exchange":"HOSE","type":"CỔ PHIẾU"},{"symbol":"VCE","full_name":"VCE","description":"Xây lắp Môi trường","exchange":"UPCOM","type":"CỔ PHIẾU"}]`)
	out, err := ParseSearch(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Symbol != "VCB" || out[1].Exchange != "UPCOM" {
		t.Fatalf("parse search sai: %+v", out)
	}
}

func newSearchTestServer(t *testing.T, gotPath *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotPath = r.URL.Path
		w.Write([]byte(`[{"symbol":"VCB","description":"Vietcombank","exchange":"HOSE","type":"CỔ PHIẾU"}]`))
	}))
}

func TestClientSearchPath(t *testing.T) {
	var gotPath string
	srv := newSearchTestServer(t, &gotPath)
	defer srv.Close()
	c := &Client{base: srv.URL + "/dchart/history", http: srv.Client()}
	out, err := c.Search(context.Background(), "vc")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/dchart/search" {
		t.Fatalf("search path = %s, want /dchart/search", gotPath)
	}
	if len(out) != 1 || out[0].Symbol != "VCB" {
		t.Fatalf("kết quả sai: %+v", out)
	}
}

func TestParseQuoteSnapshot(t *testing.T) {
	html := []byte(`<html><script>{"PE":"9.59","PB":"1.57","PS":"14.08","EPS":"4,986","BVPS":"30,370","Dividend":"450","Beta":"0.85","MarketCapital":"399,401.27","Max52W":"75,400","Min52W":"47,000","OwnedRatio":"19.60","RemainRoomValue":10.40,"OutstandingBuy":"79,800","OutstandingSell":"42,900","F_BuyVol":"364,500","BasicPrice":"48,000","CeilingPrice":"51,300","FloorPrice":"44,650","TradingDate":"14/12/2026 14:59"}</script></html>`)
	p, err := ParseQuoteSnapshot("VCB", html)
	if err != nil {
		t.Fatal(err)
	}
	if p.PE == nil || *p.PE != 9.59 {
		t.Fatalf("PE sai: %+v", p.PE)
	}
	if p.EPS == nil || *p.EPS != 4986 {
		t.Fatalf("EPS (phải bỏ phẩy) sai: %+v", p.EPS)
	}
	if p.MarketCapBillion == nil || *p.MarketCapBillion != 399401.27 {
		t.Fatalf("MarketCap sai: %+v", p.MarketCapBillion)
	}
	if p.ForeignRoomPct == nil || *p.ForeignRoomPct != 10.40 {
		t.Fatalf("room ngoại (số trần JSON) sai: %+v", p.ForeignRoomPct)
	}
	if p.OutstandingBuy == nil || *p.OutstandingBuy != 79800 {
		t.Fatalf("dư mua sai: %+v", p.OutstandingBuy)
	}
	if p.Updated != "14/12/2026 14:59" {
		t.Fatalf("updated sai: %q", p.Updated)
	}
}

func TestParseQuoteSnapshotMissing(t *testing.T) {
	if _, err := ParseQuoteSnapshot("XXX", []byte("<html>không có dữ liệu</html>")); err == nil {
		t.Fatal("thiếu EPS phải báo lỗi")
	}
}
