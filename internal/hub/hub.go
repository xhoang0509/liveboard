package hub

import (
	"sync"
)

type Focus struct {
	Sym string
	IV  string
}

// Client là một kết nối WebSocket từ browser.
type Client struct {
	Send chan []byte

	mu   sync.RWMutex
	sym  string
	iv   string
	done chan struct{}
	once sync.Once
}

func NewClient() *Client {
	return &Client{
		Send: make(chan []byte, 64),
		done: make(chan struct{}),
	}
}

func (c *Client) Close() {
	c.once.Do(func() { close(c.done) })
}

func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) Focus() (sym, iv string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sym, c.iv
}

func (c *Client) setFocus(sym, iv string) {
	c.mu.Lock()
	c.sym, c.iv = sym, iv
	c.mu.Unlock()
}

// push không bao giờ block: client chậm thì bỏ frame, không kéo sập hub.
func (c *Client) push(b []byte) {
	select {
	case c.Send <- b:
	default:
	}
}

// Hub quản lý fan-out và refcount subscription upstream.
// Nhiều client xem cùng 1 symbol => chỉ 1 subscription tới Binance.
type Hub struct {
	mu      sync.RWMutex
	clients map[*Client]struct{}
	refs    map[Focus]int

	// OnFocus được gọi khi refcount của một focus đi từ 0 -> 1 hoặc 1 -> 0.
	OnFocus func(add bool, f Focus)
}

func New() *Hub {
	return &Hub{
		clients: make(map[*Client]struct{}),
		refs:    make(map[Focus]int),
	}
}

func (h *Hub) Add() *Client {
	c := NewClient()
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *Hub) Remove(c *Client) {
	c.Close()

	h.mu.Lock()
	delete(h.clients, c)
	var dropped *Focus
	sym, iv := c.Focus()
	if sym != "" {
		f := Focus{Sym: sym, IV: iv}
		if h.refs[f] <= 1 {
			delete(h.refs, f)
			dropped = &f
		} else {
			h.refs[f]--
		}
	}
	h.mu.Unlock()

	if dropped != nil && h.OnFocus != nil {
		h.OnFocus(false, *dropped)
	}
}

func (h *Hub) SetFocus(c *Client, sym, iv string) {
	c.mu.RLock()
	oldSym, oldIV := c.sym, c.iv
	c.mu.RUnlock()
	if oldSym == sym && oldIV == iv {
		return
	}

	var released *Focus
	var acquired *Focus

	h.mu.Lock()
	if oldSym != "" {
		f := Focus{Sym: oldSym, IV: oldIV}
		if h.refs[f] <= 1 {
			delete(h.refs, f)
			released = &f
		} else {
			h.refs[f]--
		}
	}
	if sym != "" {
		f := Focus{Sym: sym, IV: iv}
		h.refs[f]++
		if h.refs[f] == 1 {
			acquired = &f
		}
	}
	c.mu.Lock()
	c.sym, c.iv = sym, iv
	c.mu.Unlock()
	h.mu.Unlock()

	if released != nil && h.OnFocus != nil {
		h.OnFocus(false, *released)
	}
	if acquired != nil && h.OnFocus != nil {
		h.OnFocus(true, *acquired)
	}
}

func (h *Hub) Broadcast(b []byte) {
	h.mu.RLock()
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.RUnlock()
	for _, c := range clients {
		c.push(b)
	}
}

func (h *Hub) BroadcastSymbol(sym string, b []byte) {
	h.mu.RLock()
	clients := make([]*Client, 0, 8)
	for c := range h.clients {
		if s, _ := c.Focus(); s == sym {
			clients = append(clients, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range clients {
		c.push(b)
	}
}

func (h *Hub) BroadcastFocus(f Focus, b []byte) {
	h.mu.RLock()
	clients := make([]*Client, 0, 8)
	for c := range h.clients {
		if s, iv := c.Focus(); s == f.Sym && iv == f.IV {
			clients = append(clients, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range clients {
		c.push(b)
	}
}

// Focuses trả về tập focus đang có ít nhất 1 người xem (dùng cho mock).
func (h *Hub) Focuses() []Focus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]Focus, 0, len(h.refs))
	for f := range h.refs {
		out = append(out, f)
	}
	return out
}

func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}
