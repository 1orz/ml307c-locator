// Command locsrv is the single binary for the tracking platform. The --mode flag
// (or MODE env) selects which component to run: api, ingest, realtime, worker, sim, migrate.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/ml307c/locsrv/internal/api"
	"github.com/ml307c/locsrv/internal/config"
	"github.com/ml307c/locsrv/internal/ingest"
	"github.com/ml307c/locsrv/internal/notify"
	"github.com/ml307c/locsrv/internal/realtime"
	"github.com/ml307c/locsrv/internal/sim"
	"github.com/ml307c/locsrv/internal/store"
)

func main() {
	mode := flag.String("mode", "", "api|ingest|realtime|worker|sim|migrate (default: $MODE or api)")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(*mode)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, cfg, log); err != nil {
		log.Error("fatal", "mode", cfg.Mode, "err", err)
		os.Exit(1)
	}
	log.Info("shutdown complete", "mode", cfg.Mode)
}

func run(ctx context.Context, cfg *config.Config, log *slog.Logger) error {
	// Outbound notification transports (shared by api + ingest); no-ops when unset.
	notify.ConfigureSMTP(notify.SMTPConfig{
		Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Pass: cfg.SMTPPass, From: cfg.SMTPFrom,
	})
	if cfg.VAPIDPublic != "" && cfg.VAPIDPrivate != "" {
		if err := notify.ConfigureVAPID(cfg.VAPIDPublic, cfg.VAPIDPrivate, cfg.VAPIDSubject); err != nil {
			log.Warn("VAPID config invalid; web push disabled", "err", err)
		}
	}

	switch cfg.Mode {
	case "migrate":
		return store.Migrate(ctx, cfg.DatabaseURL)

	case "realtime":
		// realtime now needs the store to resolve per-device grants for live-stream
		// scoping. db is health-gated in compose, so this is deploy-safe.
		st, err := openStore(ctx, cfg, log)
		if err != nil {
			return err
		}
		defer st.Close()
		return realtime.Run(ctx, cfg, st, log)

	case "api":
		if envBool("AUTO_MIGRATE", true) {
			if err := store.Migrate(ctx, cfg.DatabaseURL); err != nil {
				return err
			}
		}
		st, err := openStore(ctx, cfg, log)
		if err != nil {
			return err
		}
		defer st.Close()
		return api.Run(ctx, cfg, st, log)

	case "ingest":
		st, err := openStore(ctx, cfg, log)
		if err != nil {
			return err
		}
		defer st.Close()
		return ingest.Run(ctx, cfg, st, log)

	case "sim":
		st, err := openStore(ctx, cfg, log)
		if err != nil {
			return err
		}
		defer st.Close()
		count := envInt("SIM_DEVICES", 5)
		interval := time.Duration(envInt("SIM_INTERVAL_SEC", 3)) * time.Second
		return sim.Run(ctx, cfg, st, log, count, interval)

	case "worker":
		log.Info("worker mode: no jobs implemented in P0; idling")
		<-ctx.Done()
		return nil

	default:
		log.Error("unknown mode", "mode", cfg.Mode)
		os.Exit(2)
		return nil
	}
}

// openStore opens the pool, retrying briefly so containers can start in any order.
func openStore(ctx context.Context, cfg *config.Config, log *slog.Logger) (*store.Store, error) {
	var lastErr error
	for i := 0; i < 30; i++ {
		st, err := store.New(ctx, cfg.DatabaseURL)
		if err == nil {
			return st, nil
		}
		lastErr = err
		log.Warn("waiting for database", "attempt", i+1, "err", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return nil, lastErr
}

func envBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
