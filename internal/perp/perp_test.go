package perp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrackerFundingAndOIDelta(t *testing.T) {
	var oi string = "100"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"retCode":0,"retMsg":"OK","result":{"list":[{
			"symbol":"BTCUSDT","markPrice":"47000","indexPrice":"47010",
			"fundingRate":"0.0001","nextFundingTime":"1797300000000",
			"openInterest":%q}]}}`, oi)
	}))
	defer srv.Close()

	trk := NewTracker()
	trk.base = srv.URL
	trk.symbols = []string{"BTCUSDT"}

	const hour = int64(3_600_000)
	trk.pollAll(context.Background(), 1_700_000_000_000)
	oi = "110"
	trk.pollAll(context.Background(), 1_700_000_000_000+2*hour)

	snap := trk.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	s := snap[0]
	if s.MarkPrice != 47000 || s.Base != "BTC" {
		t.Fatalf("snapshot sai: %+v", s)
	}
	if s.FundingRate != 0.0001 {
		t.Fatalf("funding = %v", s.FundingRate)
	}
	if !s.HasOI1h {
		t.Fatalf("phải có mốc OI 1h sau 2 giờ mẫu")
	}
	if diff := s.DeltaOI1hPct - 10; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("deltaOI1hPct = %v, want 10", s.DeltaOI1hPct)
	}
}
