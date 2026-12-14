package labels

import (
	_ "embed"
	"encoding/json"
	"log"
	"sort"
	"strings"
	"sync"
)

// Label là nhãn cho một địa chỉ. Confidence < 0.8 thì UI phải hiện "~"
// trước tên: không bao giờ khẳng định chắc chắn khi chỉ có suy đoán.
type Label struct {
	Addr       string  `json:"addr"`
	Chain      string  `json:"chain"`
	Name       string  `json:"name"`
	Entity     string  `json:"entity"`
	Kind       string  `json:"kind"` // exchange | custody | defi | bridge | mm | foundation | contract
	Confidence float64 `json:"confidence"`
	Source     string  `json:"source"`
}

type Set struct {
	mu sync.RWMutex
	m  map[string]Label
}

//go:embed seed.json
var seedJSON []byte

func Load() *Set {
	s := &Set{m: make(map[string]Label, 64)}
	if err := s.merge(seedJSON); err != nil {
		log.Printf("[labels] seed lỗi: %v", err)
	}
	return s
}

// From xây Set từ danh sách cho trước (dùng cho test và cho file label tự
// nhập sau này).
func From(list []Label) *Set {
	s := &Set{m: make(map[string]Label, len(list))}
	for _, l := range list {
		l.Addr = normalize(l.Addr)
		if l.Chain == "" || l.Addr == "" {
			continue
		}
		s.m[l.Chain+"|"+l.Addr] = l
	}
	return s
}

func (s *Set) merge(raw []byte) error {
	var list []Label
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range list {
		l.Addr = normalize(l.Addr)
		if l.Chain == "" || l.Addr == "" {
			continue
		}
		s.m[l.Chain+"|"+l.Addr] = l
	}
	return nil
}

// Resolve tra nhãn của một địa chỉ trên một chain.
func (s *Set) Resolve(chain, addr string) (Label, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.m[chain+"|"+normalize(addr)]
	return l, ok
}

// Addrs trả toàn bộ địa chỉ đã label của một chain (dùng cho eth_getLogs).
func (s *Set) Addrs(chain string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, 32)
	for k, l := range s.m {
		if strings.HasPrefix(k, chain+"|") {
			out = append(out, l.Addr)
		}
	}
	return out
}

// List trả toàn bộ label của một chain, sắp xếp theo entity/địa chỉ để
// đầu ra ổn định (dùng cho reserve tracker và review thủ công).
func (s *Set) List(chain string) []Label {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Label, 0, 32)
	for k, l := range s.m {
		if strings.HasPrefix(k, chain+"|") {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Entity != out[j].Entity {
			return out[i].Entity < out[j].Entity
		}
		return out[i].Addr < out[j].Addr
	})
	return out
}

func (s *Set) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.m)
}

func normalize(a string) string {
	a = strings.TrimSpace(a)
	// EVM: so sánh không phân biệt hoa thường. BTC/XRP/SOL: giữ nguyên.
	if strings.HasPrefix(a, "0x") || strings.HasPrefix(a, "0X") {
		return strings.ToLower(a)
	}
	return a
}
