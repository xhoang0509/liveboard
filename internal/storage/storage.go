package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"liveboard/internal/btcmetrics"
	"liveboard/internal/market"

	_ "modernc.org/sqlite" // driver pure-Go, không cần CGO
)

// Store là lớp lưu trữ SQLite cho indicator dài hạn và nến theo khung thời
// gian. Thiết kế theo roadmap OC-502/503: migration idempotent, WAL,
// 1 connection ghi để tránh khoá chéo (board chỉ có 1 tiến trình ghi).
type Store struct {
	db   *sql.DB
	path string
}

const schemaVersion = 1

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER PRIMARY KEY)`,
		`CREATE TABLE IF NOT EXISTS indicator (
			name TEXT NOT NULL,
			ts INTEGER NOT NULL,
			value REAL NOT NULL,
			PRIMARY KEY (name, ts)
		)`,
		`CREATE TABLE IF NOT EXISTS candle (
			symbol TEXT NOT NULL,
			interval TEXT NOT NULL,
			ts INTEGER NOT NULL,
			open REAL NOT NULL,
			high REAL NOT NULL,
			low REAL NOT NULL,
			close REAL NOT NULL,
			volume REAL NOT NULL,
			PRIMARY KEY (symbol, interval, ts)
		)`,
		`INSERT OR IGNORE INTO schema_version(version) VALUES (1)`,
	}
	for _, q := range stmts {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

/* ------------------------------------------------------------------- candles */

// SaveCandles upsert nến theo (symbol, interval, ts). ts lưu milliseconds
// để khớp với ts của indicator.
func (s *Store) SaveCandles(ctx context.Context, symbol, interval string, candles []market.Candle) error {
	if len(candles) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO candle(symbol, interval, ts, open, high, low, close, volume)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(symbol, interval, ts) DO UPDATE SET
			open=excluded.open, high=excluded.high, low=excluded.low,
			close=excluded.close, volume=excluded.volume`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range candles {
		if _, err := stmt.ExecContext(ctx, symbol, interval, c.Time*1000, c.Open, c.High, c.Low, c.Close, c.Volume); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneCandles xoá nến của một interval cũ hơn mốc cho trước (retention).
func (s *Store) PruneCandles(ctx context.Context, interval string, olderThan time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM candle WHERE interval = ? AND ts < ?`,
		interval, olderThan.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) CountCandles(ctx context.Context, symbol, interval string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM candle WHERE symbol = ? AND interval = ?`, symbol, interval).Scan(&n)
	return n, err
}

/* ---------------------------------------------------------------- indicators */

var indicatorNames = []string{
	"btc_price", "btc_mayer", "btc_vs200w", "btc_drawdown", "btc_logz", "btc_score", "btc_multiplier", "btc_puell",
}

// SaveMetrics ghi một snapshot indicator BTC dài hạn tại thời điểm đo.
func (s *Store) SaveMetrics(ctx context.Context, m *btcmetrics.Metrics) error {
	if m == nil || m.TS == 0 {
		return nil
	}
	vals := map[string]float64{
		"btc_price":      m.Price,
		"btc_mayer":      m.MayerMultiple,
		"btc_vs200w":     m.Vs200WMA,
		"btc_drawdown":   m.DrawdownATHPct,
		"btc_logz":       m.LogZ,
		"btc_score":      float64(m.Score),
		"btc_multiplier": m.Multiplier,
	}
	if m.Puell != nil {
		vals["btc_puell"] = *m.Puell
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO indicator(name, ts, value) VALUES (?, ?, ?)
		ON CONFLICT(name, ts) DO UPDATE SET value = excluded.value`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for name, v := range vals {
		if _, err := stmt.ExecContext(ctx, name, m.TS, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LatestMetrics dựng lại Metrics từ snapshot mới nhất trong DB (series
// nến tuần không khôi phục — chỉ dùng để UI có số ngay khi khởi động hoặc
// khi nguồn giá đang lỗi).
func (s *Store) LatestMetrics(ctx context.Context) (*btcmetrics.Metrics, error) {
	var maxTS sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(ts) FROM indicator`).Scan(&maxTS); err != nil {
		return nil, err
	}
	if !maxTS.Valid {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT name, value FROM indicator WHERE ts = ?`, maxTS.Int64)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	m := &btcmetrics.Metrics{Symbol: "BTCUSDT", TS: maxTS.Int64}
	for rows.Next() {
		var name string
		var v float64
		if err := rows.Scan(&name, &v); err != nil {
			return nil, err
		}
		switch name {
		case "btc_price":
			m.Price = v
		case "btc_mayer":
			m.MayerMultiple = v
		case "btc_vs200w":
			m.Vs200WMA = v
		case "btc_drawdown":
			m.DrawdownATHPct = v
		case "btc_logz":
			m.LogZ = v
		case "btc_score":
			m.Score = int(v)
		case "btc_multiplier":
			m.Multiplier = v
		case "btc_puell":
			vv := v
			m.Puell = &vv
		}
	}
	return m, rows.Err()
}

// HistoryPoint là một mốc thời gian với toàn bộ indicator tại mốc đó.
type HistoryPoint struct {
	TS     int64              `json:"ts"`
	Values map[string]float64 `json:"values"`
}

// History trả chuỗi indicator đã lưu trong khoảng từ mốc cho trước, đã pivot.
func (s *Store) History(ctx context.Context, since time.Time) ([]HistoryPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ts, name, value FROM indicator WHERE ts >= ? ORDER BY ts ASC, name ASC`,
		since.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byTS := make(map[int64]map[string]float64)
	var order []int64
	for rows.Next() {
		var ts int64
		var name string
		var v float64
		if err := rows.Scan(&ts, &name, &v); err != nil {
			return nil, err
		}
		if _, ok := byTS[ts]; !ok {
			byTS[ts] = make(map[string]float64, len(indicatorNames))
			order = append(order, ts)
		}
		byTS[ts][name] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })

	out := make([]HistoryPoint, 0, len(order))
	for _, ts := range order {
		out = append(out, HistoryPoint{TS: ts, Values: byTS[ts]})
	}
	return out, nil
}

func (s *Store) CountIndicators(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM indicator`).Scan(&n)
	return n, err
}
