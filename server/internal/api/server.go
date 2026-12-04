// Package api implements the REST HTTP server (mode=api).
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/ml307c/locsrv/internal/amap"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/broker"
	"github.com/ml307c/locsrv/internal/cache"
	"github.com/ml307c/locsrv/internal/config"
	"github.com/ml307c/locsrv/internal/store"
	"github.com/redis/go-redis/v9"
)

// Server holds the API dependencies.
type Server struct {
	cfg    *config.Config
	st     *store.Store
	issuer *auth.Issuer
	pub    *broker.Publisher
	amap   *amap.Client  // nil when LBS positioning is not configured
	rdb    *redis.Client // pub/sub bus; used to correlate locate requests with replies
	log    *slog.Logger
}

// Run builds the router, seeds the super admin, and serves until ctx is cancelled.
func Run(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) error {
	s := &Server{
		cfg:    cfg,
		st:     st,
		issuer: auth.NewIssuer(cfg.JWTSecret, cfg.AccessTTL),
		amap:   amap.New(cfg.AmapWSKey, cfg.AmapWSPrivate),
		log:    log,
	}
	if err := s.seedSuperadmin(ctx); err != nil {
		return err
	}
	// Redis powers locate request/reply correlation (channel locreq:<req>).
	// Best-effort: without it, locate returns a typed error instead of hanging.
	if rdb, err := cache.New(ctx, cfg.RedisURL); err != nil {
		log.Warn("redis unavailable; locate correlation disabled", "err", err)
	} else {
		s.rdb = rdb
		defer rdb.Close()
	}
	// Publisher is best-effort: the API still serves reads if MQTT is down.
	if pub, err := broker.NewPublisher(cfg); err != nil {
		log.Warn("mqtt publisher unavailable; downlink disabled", "err", err)
	} else {
		s.pub = pub
		// Route each device's downlink to the cluster it currently publishes under
		// (topic separation): after a device migrates to its own model cluster, its
		// recorded topic_base wins over the default; unknown falls back to default.
		pub.SetBaseResolver(func(sn string) string {
			b, _ := st.TopicBaseBySN(context.Background(), sn)
			return b
		})
		defer pub.Close()
	}

	// Auto-revert expired high-frequency tracking sessions (config publisher lives here).
	go s.runTrackReverter(ctx)

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: s.router(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sd, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sd)
	}()
	log.Info("api listening", "addr", cfg.HTTPAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (s *Server) router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(s.cors)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	r.Route("/api", func(r chi.Router) {
		// public: backend version (for the web app's version badge / sidebar footer)
		r.Get("/version", s.versionInfo)

		// public auth endpoints
		r.Post("/auth/login", s.login)
		r.Post("/auth/refresh", s.refresh)
		r.Post("/auth/logout", s.logout)
		r.Post("/auth/forgot", s.forgotPassword)
		r.Post("/auth/reset", s.resetPassword)

		// public invitation accept flow (token in URL; no login)
		r.Get("/invite/{token}", s.getInvite)
		r.Post("/invite/{token}", s.acceptInvite)

		// public read-only device-location share (token in URL; no login)
		r.Get("/share/{token}", s.publicShare)

		// MQTT broker HTTP-auth hooks (mosquitto-go-auth); guarded by an optional
		// shared token. Not browser-facing.
		r.Post("/mqtt/auth", s.mqttAuthUser)
		r.Post("/mqtt/superuser", s.mqttAuthSuperuser)
		r.Post("/mqtt/acl", s.mqttAuthACL)

		// authenticated endpoints
		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)
			r.Use(s.audit)
			r.Get("/auth/me", s.me)
			r.Patch("/auth/me", s.updateMe)
			r.Post("/auth/change-password", s.changePassword)

			// Web Push subscription management (any authenticated user)
			r.Get("/push/vapid", s.vapidKey)
			r.Post("/push/subscribe", s.subscribePush)
			r.Post("/push/unsubscribe", s.unsubscribePush)

			// tenants (superadmin only)
			r.Route("/tenants", func(r chi.Router) {
				r.Use(s.requireSuper)
				r.Get("/", s.listTenants)
				r.Post("/", s.createTenant)
				r.Patch("/{id}", s.updateTenant)
				r.Delete("/{id}", s.deleteTenant)
			})

			// operation audit log (admin: own tenant; superadmin: all)
			r.With(s.requireUserManager).Get("/audit", s.listAudit)

			// users (superadmin: all tenants; tenant admin: own tenant)
			r.Route("/users", func(r chi.Router) {
				r.Use(s.requireUserManager)
				r.Get("/", s.listUsers)
				r.Post("/", s.createUser)
				r.Post("/invite", s.inviteUser)
				r.Patch("/{id}", s.updateUser)
				r.Post("/{id}/reset-password", s.resetUserPassword)
				r.Get("/{id}/devices", s.getUserDevices)
				r.Put("/{id}/devices", s.setUserDevices)
				r.Delete("/{id}", s.deleteUser)
			})

			// devices + location
			r.Get("/positions", s.positions)
			r.Get("/geo/search", s.geoSearch)
			r.Get("/devices/summary", s.deviceSummary)
			r.Get("/devices/page", s.devicesPage)
			r.Post("/devices/batch/{action}", s.batchDevices)
			r.Get("/devices", s.listDevices)
			r.Post("/devices", s.createDevice)
			r.Get("/devices/nearest", s.nearest)
			// device-specific endpoints: gated by per-device authorization
			r.Group(func(r chi.Router) {
				r.Use(s.authzDevice)
				r.Get("/devices/{id}", s.getDevice)
				r.Patch("/devices/{id}", s.updateDevice)
				r.Delete("/devices/{id}", s.deleteDevice)
				r.Get("/devices/{id}/track", s.track)
				r.Get("/devices/{id}/track/snapped", s.trackSnapped)
				r.Get("/devices/{id}/track/export", s.trackExport)
				r.Get("/devices/{id}/config", s.getConfig)
				r.Get("/devices/{id}/config/history", s.configHistory)
				r.Put("/devices/{id}/config", s.putConfig)
				r.Get("/devices/{id}/commands", s.listCommandsHandler)
				r.Post("/devices/{id}/commands", s.postCommand)
				r.Get("/devices/{id}/locinfo", s.deviceLocinfo)
				r.Get("/devices/{id}/snapshot", s.deviceSnapshot)
				r.Post("/devices/{id}/locate", s.deviceLocate)
				r.Get("/devices/{id}/lbs", s.deviceLbsHistory)
				r.Get("/devices/{id}/positions", s.devicePositions)
				r.Post("/devices/{id}/arm", s.arm)
				r.Post("/devices/{id}/disarm", s.disarm)
				r.Post("/devices/{id}/track-mode", s.startTrackMode)
				r.Post("/devices/{id}/track-mode/stop", s.stopTrackMode)
				r.Get("/devices/{id}/shares", s.listShares)
				r.Post("/devices/{id}/shares", s.createShare)
				r.Delete("/devices/{id}/shares/{token}", s.revokeShare)
				r.Post("/devices/{id}/ota", s.pushOTA)
				r.Post("/devices/{id}/model", s.setDeviceModel)
				r.Post("/devices/{id}/seed", s.setDeviceSeed)
			})

			// firmware / system upgrade
			r.Get("/firmware/versions", s.firmwareVersions)
			r.Get("/firmware/devices", s.deviceUpgradeList)
			r.Get("/firmware/releases", s.listFirmwareReleases)
			r.Post("/firmware/ota", s.pushOTABatch)
			r.Group(func(r chi.Router) {
				r.Use(s.requireSuper)
				r.Post("/firmware/releases", s.createFirmwareRelease)
				r.Delete("/firmware/releases/{id}", s.deleteFirmwareRelease)
			})

			// groups
			r.Get("/groups", s.listGroups)
			r.Post("/groups", s.createGroup)
			r.Patch("/groups/{id}", s.updateGroup)
			r.Delete("/groups/{id}", s.deleteGroup)

			// geofences (?device=<uuid> returns fences applicable to a device)
			r.Get("/geofences", s.listGeofences)
			r.Post("/geofences", s.createGeofence)
			r.Patch("/geofences/{id}", s.toggleGeofence)
			r.Delete("/geofences/{id}", s.deleteGeofence)

			// alerts
			r.Get("/alerts", s.listAlerts)
			r.Get("/alerts/count", s.alertsCount)
			r.Post("/alerts/{id}/ack", s.ackAlert)
			r.Post("/alerts/ack-all", s.ackAllAlerts)
			r.Patch("/alerts/{id}", s.patchAlert)

			// notification channels (admin: own tenant; superadmin: any)
			r.Route("/notify/channels", func(r chi.Router) {
				r.Use(s.requireUserManager)
				r.Get("/", s.listNotifyChannels)
				r.Post("/", s.createNotifyChannel)
				r.Patch("/{id}", s.updateNotifyChannel)
				r.Delete("/{id}", s.deleteNotifyChannel)
				r.Post("/{id}/test", s.testNotifyChannel)
			})

			// device auto-discovery (superadmin only)
			r.Route("/discovered", func(r chi.Router) {
				r.Use(s.requireSuper)
				r.Get("/", s.listDiscovered)
				r.Post("/{sn}/approve", s.approveDiscovered)
				r.Delete("/{sn}", s.ignoreDiscovered)
			})
		})
	})
	return r
}
