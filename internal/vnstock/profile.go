package vnstock

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Profile là hồ sơ + chỉ số cơ bản của doanh nghiệp, trích từ JSON nhúng
// trong trang financial-ratio của Vietstock (đã kiểm chứng OC-1010):
// P/E, P/B, P/S, EPS, BVPS, cổ tức, beta, vốn hoá, dải 52 tuần,
// room sở hữu nước ngoài và dư mua/bán tại mức giá tốt nhất.
// Báo cáo tài chính theo quý chưa có nguồn (xem OC-1011).
type Profile struct {
	Symbol           string   `json:"symbol"`
	PE               *float64 `json:"pe,omitempty"`
	PB               *float64 `json:"pb,omitempty"`
	PS               *float64 `json:"ps,omitempty"`
	EPS              *float64 `json:"eps,omitempty"` // đồng
	BVPS             *float64 `json:"bvps,omitempty"`
	Dividend         *float64 `json:"dividend,omitempty"` // đồng/cổ phiếu
	Beta             *float64 `json:"beta,omitempty"`
	MarketCapBillion *float64 `json:"marketCapBillion,omitempty"` // tỷ đồng
	Max52W           *float64 `json:"max52W,omitempty"`           // đồng
	Min52W           *float64 `json:"min52W,omitempty"`
	ForeignOwnedPct  *float64 `json:"foreignOwnedPct,omitempty"`
	ForeignRoomPct   *float64 `json:"foreignRoomPct,omitempty"`
	OutstandingBuy   *float64 `json:"outstandingBuy,omitempty"`  // dư mua (best bid, cổ phiếu)
	OutstandingSell  *float64 `json:"outstandingSell,omitempty"` // dư bán (best ask, cổ phiếu)
	ForeignBuyVolume *float64 `json:"foreignBuyVolume,omitempty"`
	RefPrice         *float64 `json:"refPrice,omitempty"` // đồng (BasicPrice)
	CeilingPrice     *float64 `json:"ceilingPrice,omitempty"`
	FloorPrice       *float64 `json:"floorPrice,omitempty"`
	Updated          string   `json:"updated,omitempty"` // TradingDate từ nguồn
}

var (
	quoteKeyRe = regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_]*)":"([^"]*)"`)
	numKeyRe   = regexp.MustCompile(`"([A-Za-z_][A-Za-z0-9_]*)":([0-9][0-9,]*\.?[0-9]*)`)
)

// ParseQuoteSnapshot trích các trường chỉ số từ JSON nhúng trong HTML
// Vietstock. Tách riêng khỏi HTTP để test bằng fixture.
func ParseQuoteSnapshot(symbol string, html []byte) (Profile, error) {
	text := string(html)
	fields := make(map[string]string)
	for _, m := range quoteKeyRe.FindAllStringSubmatch(text, -1) {
		if _, dup := fields[m[1]]; !dup {
			fields[m[1]] = m[2]
		}
	}
	for _, m := range numKeyRe.FindAllStringSubmatch(text, -1) {
		if _, dup := fields[m[1]]; !dup {
			fields[m[1]] = m[2]
		}
	}
	if _, ok := fields["EPS"]; !ok {
		return Profile{}, fmt.Errorf("không thấy dữ liệu chỉ số (thiếu trường EPS)")
	}
	num := func(key string) *float64 {
		raw, ok := fields[key]
		if !ok {
			return nil
		}
		raw = stripHTML(raw)
		raw = strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
		if raw == "" || raw == "-" {
			return nil
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil
		}
		return &v
	}

	updated := stripHTML(fields["TradingDate"])
	return Profile{
		Symbol:           strings.ToUpper(symbol),
		PE:               num("PE"),
		PB:               num("PB"),
		PS:               num("PS"),
		EPS:              num("EPS"),
		BVPS:             num("BVPS"),
		Dividend:         num("Dividend"),
		Beta:             num("Beta"),
		MarketCapBillion: num("MarketCapital"),
		Max52W:           num("Max52W"),
		Min52W:           num("Min52W"),
		ForeignOwnedPct:  num("OwnedRatio"),
		ForeignRoomPct:   num("RemainRoomValue"),
		OutstandingBuy:   num("OutstandingBuy"),
		OutstandingSell:  num("OutstandingSell"),
		ForeignBuyVolume: num("F_BuyVol"),
		RefPrice:         num("BasicPrice"),
		CeilingPrice:     num("CeilingPrice"),
		FloorPrice:       num("FloorPrice"),
		Updated:          updated,
	}, nil
}

var tagRe = regexp.MustCompile(`<[^>]+>`)

func stripHTML(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, `\u003c`, "<")
	s = strings.ReplaceAll(s, `\u003e`, ">")
	s = strings.ReplaceAll(s, `\u0026`, "&")
	return strings.Join(strings.Fields(s), " ")
}

type cachedProfile struct {
	profile Profile
	at      time.Time
}

// FetchProfile tải trang chỉ số của Vietstock và trích JSON nhúng.
// Kết quả được cache 15 phút theo mã trong client.
func (c *Client) FetchProfile(ctx context.Context, symbol string) (Profile, error) {
	sym := CleanSymbol(symbol)

	c.cacheMu.Lock()
	if ent, ok := c.profileCache[sym]; ok && time.Since(ent.at) < 15*time.Minute {
		c.cacheMu.Unlock()
		return ent.profile, nil
	}
	c.cacheMu.Unlock()

	u := "https://finance.vietstock.vn/" + sym + "/financial-ratio.htm"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140.0 Safari/537.36")
	client := c.http
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return Profile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Profile{}, fmt.Errorf("vietstock http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return Profile{}, err
	}
	prof, err := ParseQuoteSnapshot(sym, body)
	if err != nil {
		return Profile{}, err
	}

	c.cacheMu.Lock()
	if c.profileCache == nil {
		c.profileCache = make(map[string]cachedProfile)
	}
	c.profileCache[sym] = cachedProfile{profile: prof, at: time.Now()}
	c.cacheMu.Unlock()
	return prof, nil
}
