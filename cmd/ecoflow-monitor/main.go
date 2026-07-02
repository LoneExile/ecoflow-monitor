// Command ecoflow-monitor is a backend service that streams live EcoFlow DELTA 3
// telemetry over the private app API + MQTT and exposes it as a REST JSON API,
// Prometheus metrics, threshold-driven webhooks, and optional MQTT re-publish.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LoneExile/ecoflow-monitor/internal/api"
	"github.com/LoneExile/ecoflow-monitor/internal/config"
	"github.com/LoneExile/ecoflow-monitor/internal/ecoflow"
	"github.com/LoneExile/ecoflow-monitor/internal/metrics"
	"github.com/LoneExile/ecoflow-monitor/internal/republish"
	"github.com/LoneExile/ecoflow-monitor/internal/rules"
	"github.com/LoneExile/ecoflow-monitor/internal/state"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	configPath := flag.String("config", envOr("CONFIG_PATH", "config.yaml"), "path to config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLevel(cfg.Log.Level)}))
	slog.SetDefault(logger)
	logger.Info("ecoflow-monitor starting", "version", version)

	store := state.New()

	// Accumulate cumulative energy (Wh) by integrating power on the update path,
	// so increase()/rate() over any window is exact rather than extrapolated.
	energyAcc := metrics.NewEnergyAccumulator()
	store.Subscribe(energyAcc.OnSample)

	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		metrics.NewCollector(store),
		energyAcc,
	)

	if len(cfg.Rules) > 0 {
		eng := rules.New(cfg.Rules, logger)
		store.Subscribe(eng.OnSample)
		logger.Info("rules engine enabled", "rules", len(cfg.Rules))
	}

	var pub *republish.Publisher
	if cfg.Republish.Enabled {
		pub, err = republish.New(cfg.Republish, cfg.RepublishPassword(), logger)
		if err != nil {
			logger.Error("republish", "err", err)
			os.Exit(1)
		}
		store.Subscribe(pub.OnSample)
		defer pub.Close()
	}

	devices := make([]ecoflow.Device, 0, len(cfg.Ecoflow.Devices))
	for _, d := range cfg.Ecoflow.Devices {
		devices = append(devices, ecoflow.Device{SN: d.SN, Name: d.Name})
	}

	runner := &ecoflow.Runner{
		API: &ecoflow.APIClient{
			APIHost:  cfg.Ecoflow.APIHost,
			Email:    cfg.Ecoflow.Email,
			Password: cfg.Password(),
		},
		Devices:         devices,
		RefreshInterval: cfg.Ecoflow.RefreshInterval.D(),
		Logger:          logger,
		OnSample: func(sn, name string, fields map[string]float64, at time.Time) {
			store.Update(sn, name, fields, at)
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           api.Handler(store, reg),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		logger.Info("http listening", "addr", cfg.HTTP.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server", "err", err)
			stop()
		}
	}()

	go func() {
		if err := runner.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("ecoflow runner stopped", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parseLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
