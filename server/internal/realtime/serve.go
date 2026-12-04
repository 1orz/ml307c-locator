package realtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/cache"
	"github.com/ml307c/locsrv/internal/config"
	"github.com/ml307c/locsrv/internal/livefeed"
	"github.com/ml307c/locsrv/internal/store"
)

type server struct {
	hub    *Hub
	issuer *auth.Issuer
	st     *store.Store // resolves per-device grants for live-stream scoping
	log    *slog.Logger
}

type controlMsg struct {
	Op      string     `json:"op"`
	Devices []string   `json:"devices"`
	Bbox    [4]float64 `json:"bbox"`
}

type routeHint struct {
	Ev  string  `json:"ev"`
	Dev string  `json:"dev"`
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Run starts the realtime WebSocket server and the Redis fan-in loop.
func Run(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) error {
	rdb, err := cache.New(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	s := &server{hub: NewHub(), issuer: auth.NewIssuer(cfg.JWTSecret, cfg.AccessTTL), st: st, log: log}
	go s.hub.Run()

	// Redis fan-in: decode events and push to the hub.
	go func() {
		ps := rdb.Subscribe(ctx, livefeed.Channel)
		defer ps.Close()
		ch := ps.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				tenant, data, err := livefeed.Decode(msg.Payload)
				if err != nil {
					continue
				}
				var h routeHint
				_ = json.Unmarshal(data, &h)
				s.hub.broadcast <- broadcastMsg{
					tenant: tenant, dev: h.Dev, lat: h.Lat, lon: h.Lon,
					alert: h.Ev == "alert", data: data,
				}
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sd, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sd)
	}()
	log.Info("realtime listening", "addr", cfg.HTTPAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (s *server) handleWS(w http.ResponseWriter, r *http.Request) {
	p, err := s.issuer.Parse(r.URL.Query().Get("access_token"))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	if err != nil {
		return
	}
	cl := &client{send: make(chan []byte, 64), isSuper: p.IsSuper()}
	if p.TenantID != nil {
		cl.tenant = *p.TenantID
	}
	// Resolve per-device grants so the live stream is scoped exactly like REST: a user
	// granted specific devices only receives their fixes/alerts. Resolved once at connect,
	// synchronously while the request context is still live. Fail-open on error — treat as
	// unrestricted (matching the REST "no grant rows" default) so a DB hiccup never blacks
	// out the live map instead of silently over-restricting it.
	if !cl.isSuper && s.st != nil {
		if uuids, gerr := s.st.ListUserDeviceGrants(r.Context(), p.UserID); gerr != nil {
			s.log.Warn("ws grants resolve failed; treating as unrestricted", "user", p.UserID, "err", gerr)
		} else if len(uuids) > 0 {
			g := make(map[string]bool, len(uuids))
			for _, u := range uuids {
				g[u] = true
			}
			cl.grants = g
		}
	}
	s.hub.register <- cl

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for msg := range cl.send {
			if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
				cancel()
				return
			}
		}
	}()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		var m controlMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.Op {
		case "sub":
			cl.setDevices(m.Devices)
		case "viewport":
			cl.setViewport(m.Bbox)
		case "unsub":
			cl.setDevices(nil)
		}
	}
	cancel()
	s.hub.unregister <- cl
	_ = conn.Close(websocket.StatusNormalClosure, "")
}
