package vnstock

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	_ "time/tzdata" // dữ liệu múi giờ cho Asia/Ho_Chi_Minh trên mọi máy
)

// Nguồn dữ liệu: VNDirect dchart (đã kiểm chứng ở spike OC-1001).
// Nguồn này cho nến OHLCV + giá mới nhất theo nến, KHÔNG có sổ 3 mức /
// khối ngoại realtime — hai phần đó chờ OC-1005 khi có nguồn xác nhận.
const dchartBase = "https://dchart-api.vndirect.com.vn/dchart/history"

// VN30Symbols là danh sách cấu phần VN30 phổ biến. Danh sách thật thay đổi
// mỗi kỳ review của HOSE; khi lệch, board chỉ sai ở vài mã ngoài danh sách.
var VN30Symbols = []string{
	"ACB", "BID", "BCM", "BVH", "CTG", "FPT", "GAS", "GVR", "HDB", "HPG",
	"MBB", "MSN", "MWG", "PLX", "POW", "SAB", "SHB", "SSI", "SSB", "STB",
	"TCB", "TPB", "VCB", "VHM", "VIB", "VIC", "VJC", "VNM", "VPB", "VRE",
}

var IndexSymbols = []string{"VNINDEX", "VN30"}

// Bar là một nến dchart. Giá đơn vị nghìn đồng (như nguồn trả về).
type Bar struct {
	TS     int64 // unix seconds
	Open   float64
	High   float64
	Low    float64
	Close  float64
	Volume float64
}

// Row là một dòng bảng giá suy từ 2 nến ngày gần nhất.
type Row struct {
	Symbol    string  `json:"symbol"`
	Close     float64 `json:"close"`
	PrevClose float64 `json:"prevClose"`
	ChangePct float64 `json:"changePct"`
	Volume    float64 `json:"volume"`
	TS        int64   `json:"ts"` // ms
}

type Board struct {
	TS      int64  `json:"ts"`
	Session string `json:"session"` // pre|ato|trading|lunch|atc|closed
	Indices []Row  `json:"indices"`
	Stocks  []Row  `json:"stocks"`
	Health  string `json:"health,omitempty"`
}

type Client struct {
	base string
	http *http.Client

	cacheMu      sync.Mutex
	profileCache map[string]cachedProfile
}

func NewClient() *Client {
	return &Client{base: dchartBase, http: &http.Client{Timeout: 20 * time.Second}}
}

type dchartResp struct {
	T []int64   `json:"t"`
	C []float64 `json:"c"`
	O []float64 `json:"o"`
	H []float64 `json:"h"`
	L []float64 `json:"l"`
	V []float64 `json:"v"`
	S string    `json:"s"`
}

func ParseDChart(body []byte) ([]Bar, error) {
	var r dchartResp
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	n := len(r.T)
	bars := make([]Bar, 0, n)
	for i := 0; i < n; i++ {
		get := func(xs []float64) float64 {
			if i < len(xs) {
				return xs[i]
			}
			return 0
		}
		bars = append(bars, Bar{
			TS: r.T[i], Open: get(r.O), High: get(r.H), Low: get(r.L), Close: get(r.C), Volume: get(r.V),
		})
	}
	return bars, nil
}

// FetchBars lấy nến theo resolution của dchart ("D", "60", "15", "5", "1").
func (c *Client) FetchBars(ctx context.Context, symbol, resolution string, from, to time.Time) ([]Bar, error) {
	u := fmt.Sprintf("%s?symbol=%s&resolution=%s&from=%d&to=%d",
		c.base, url.QueryEscape(symbol), url.QueryEscape(resolution), from.Unix(), to.Unix())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("dchart http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return ParseDChart(body)
}

func RowFromBars(symbol string, bars []Bar) (Row, bool) {
	if len(bars) == 0 {
		return Row{}, false
	}
	last := bars[len(bars)-1]
	row := Row{
		Symbol: symbol,
		Close:  last.Close,
		Volume: last.Volume,
		TS:     last.TS * 1000,
	}
	if len(bars) >= 2 {
		row.PrevClose = bars[len(bars)-2].Close
	}
	if row.PrevClose > 0 {
		row.ChangePct = (row.Close - row.PrevClose) / row.PrevClose * 100
	}
	return row, true
}

var vnLocation = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		return time.FixedZone("ICT", 7*3600)
	}
	return loc
}()

// Session phân loại phiên theo giờ Việt Nam.
func Session(t time.Time) string {
	vt := t.In(vnLocation)
	wd := vt.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return "closed"
	}
	mins := vt.Hour()*60 + vt.Minute()
	switch {
	case mins < 9*60:
		return "pre"
	case mins < 9*60+15:
		return "ato"
	case mins < 11*60+30:
		return "trading"
	case mins < 13*60:
		return "lunch"
	case mins < 14*60+45:
		return "trading"
	case mins < 15*60:
		return "atc"
	default:
		return "closed"
	}
}

func IsLiveSession(t time.Time) bool {
	switch Session(t) {
	case "ato", "trading", "atc":
		return true
	}
	return false
}

/* ------------------------------------------------------------------ tracker */

type Fetcher interface {
	FetchBars(ctx context.Context, symbol, resolution string, from, to time.Time) ([]Bar, error)
}

type Tracker struct {
	client  Fetcher
	symbols []string
	indices []string

	mu      sync.RWMutex
	current *Board
	lastErr string

	OnUpdate func(*Board)
}

func NewTracker(c Fetcher) *Tracker {
	return &Tracker{
		client:  c,
		symbols: VN30Symbols,
		indices: IndexSymbols,
	}
}

func (t *Tracker) Start(ctx context.Context) {
	go func() {
		for {
			board := t.poll(ctx)
			if board != nil && t.OnUpdate != nil {
				t.OnUpdate(board)
			}
			wait := 5 * time.Minute
			if IsLiveSession(time.Now()) {
				wait = 15 * time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
}

func (t *Tracker) poll(ctx context.Context) *Board {
	now := time.Now()
	from := now.AddDate(0, 0, -10)
	to := now.AddDate(0, 0, 1)

	type job struct {
		sym     string
		isIndex bool
	}
	var jobs []job
	for _, s := range t.indices {
		jobs = append(jobs, job{s, true})
	}
	for _, s := range t.symbols {
		jobs = append(jobs, job{s, false})
	}

	results := make([]Row, len(jobs))
	ok := make([]bool, len(jobs))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var lastErr error
	for i, jb := range jobs {
		wg.Add(1)
		go func(idx int, jb job) {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case sem <- struct{}{}:
			}
			defer func() { <-sem }()
			bars, err := t.client.FetchBars(ctx, jb.sym, "D", from, to)
			if err != nil {
				errMu.Lock()
				lastErr = err
				errMu.Unlock()
				log.Printf("[vnstock] %s: %v", jb.sym, err)
				return
			}
			if row, okRow := RowFromBars(jb.sym, bars); okRow {
				results[idx] = row
				ok[idx] = true
			}
		}(i, jb)
	}
	wg.Wait()

	board := &Board{TS: now.UnixMilli(), Session: Session(now)}
	anyOK := false
	for i, jb := range jobs {
		if !ok[i] {
			continue
		}
		anyOK = true
		if jb.isIndex {
			board.Indices = append(board.Indices, results[i])
		} else {
			board.Stocks = append(board.Stocks, results[i])
		}
	}
	if !anyOK {
		t.mu.Lock()
		if lastErr != nil {
			t.lastErr = lastErr.Error()
		}
		t.mu.Unlock()
		return nil
	}
	if board.Stocks == nil {
		board.Stocks = []Row{}
	}
	if board.Indices == nil {
		board.Indices = []Row{}
	}

	t.mu.Lock()
	t.current = board
	if lastErr != nil {
		t.lastErr = lastErr.Error()
		board.Health = t.lastErr
	} else {
		t.lastErr = ""
	}
	t.mu.Unlock()
	return board
}

func (t *Tracker) Board() *Board {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.current
}

func (t *Tracker) Health() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.lastErr
}

// CleanSymbol chuẩn hoá mã chứng khoán người dùng nhập.
// SearchResult là một kết quả tìm kiếm mã từ dchart.
type SearchResult struct {
	Symbol      string `json:"symbol"`
	Description string `json:"description"`
	Exchange    string `json:"exchange"`
	Type        string `json:"type"`
}

type searchRespItem struct {
	Symbol      string `json:"symbol"`
	Description string `json:"description"`
	Exchange    string `json:"exchange"`
	Type        string `json:"type"`
}

// ParseSearch tách khỏi HTTP để test được.
func ParseSearch(body []byte) ([]SearchResult, error) {
	var items []searchRespItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(items))
	for _, it := range items {
		out = append(out, SearchResult{
			Symbol:      strings.ToUpper(strings.TrimSpace(it.Symbol)),
			Description: strings.TrimSpace(it.Description),
			Exchange:    strings.ToUpper(strings.TrimSpace(it.Exchange)),
			Type:        strings.TrimSpace(it.Type),
		})
	}
	return out, nil
}

// Search truy vấn danh mục mã của VNDirect (toàn HOSE/HNX/UPCOM + chỉ số).
func (c *Client) Search(ctx context.Context, query string) ([]SearchResult, error) {
	q := strings.ToUpper(strings.TrimSpace(query))
	if q == "" {
		return []SearchResult{}, nil
	}
	base := strings.TrimSuffix(c.base, "/history")
	u := base + "/search?query=" + url.QueryEscape(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("dchart search http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return ParseSearch(body)
}

// Quote lấy giá mới nhất một mã bất kỳ từ 2 nến ngày gần nhất.
func (c *Client) Quote(ctx context.Context, symbol string) (Row, bool, error) {
	now := time.Now()
	bars, err := c.FetchBars(ctx, symbol, "D", now.AddDate(0, 0, -10), now.AddDate(0, 0, 1))
	if err != nil {
		return Row{}, false, err
	}
	row, ok := RowFromBars(symbol, bars)
	return row, ok, nil
}

func CleanSymbol(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	return s
}
