// Package realtime fans out live device events to browser WebSocket clients.
package realtime

import "sync"

// client is one connected browser socket with its subscription filter.
type client struct {
	tenant  int64
	isSuper bool
	// grants restricts a non-super client to specific device uuids, mirroring the REST
	// per-device grant model. nil = unrestricted (user has no grant rows); non-nil = only
	// these uuids. Resolved once at connect time.
	grants   map[string]bool
	send     chan []byte
	mu       sync.RWMutex
	devices  map[string]bool // explicit device-uuid subscription (nil = all tenant)
	bbox     *[4]float64     // w,s,e,n viewport filter (WGS-84), optional
	viewport bool
}

func (c *client) setDevices(ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.viewport = false
	c.bbox = nil
	if len(ids) == 0 {
		c.devices = nil
		return
	}
	c.devices = make(map[string]bool, len(ids))
	for _, id := range ids {
		c.devices[id] = true
	}
}

func (c *client) setViewport(b [4]float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.devices = nil
	bb := b
	c.bbox = &bb
	c.viewport = true
}

// matches reports whether an event should be delivered to this client.
func (c *client) matches(tenant int64, dev string, lat, lon float64, alert bool) bool {
	if !c.isSuper && tenant != c.tenant {
		return false
	}
	// Enforce per-device grants for BOTH alerts and fixes — a restricted user must never
	// receive live location or alerts for a device they can't access via REST. Runs before
	// the alert short-circuit below. nil grants = unrestricted.
	if !c.isSuper && c.grants != nil && !c.grants[dev] {
		return false
	}
	// alerts always reach the tenant's clients, regardless of map viewport/device filter
	if alert {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.devices != nil {
		return c.devices[dev]
	}
	if c.viewport && c.bbox != nil {
		b := c.bbox
		return lon >= b[0] && lon <= b[2] && lat >= b[1] && lat <= b[3]
	}
	return true // default: all events for the client's tenant
}

// Hub routes broadcast events to matching clients.
type Hub struct {
	register   chan *client
	unregister chan *client
	broadcast  chan broadcastMsg
	clients    map[*client]struct{}
}

type broadcastMsg struct {
	tenant int64
	dev    string
	lat    float64
	lon    float64
	alert  bool
	data   []byte
}

// NewHub builds an empty hub.
func NewHub() *Hub {
	return &Hub{
		register:   make(chan *client),
		unregister: make(chan *client),
		broadcast:  make(chan broadcastMsg, 1024),
		clients:    make(map[*client]struct{}),
	}
}

// Run processes hub events until ctx-driven shutdown closes the channels.
func (h *Hub) Run() {
	for {
		select {
		case c := <-h.register:
			h.clients[c] = struct{}{}
		case c := <-h.unregister:
			if _, ok := h.clients[c]; ok {
				delete(h.clients, c)
				close(c.send)
			}
		case m := <-h.broadcast:
			for c := range h.clients {
				if !c.matches(m.tenant, m.dev, m.lat, m.lon, m.alert) {
					continue
				}
				select {
				case c.send <- m.data:
				default: // slow client: drop the message rather than block the hub
				}
			}
		}
	}
}
