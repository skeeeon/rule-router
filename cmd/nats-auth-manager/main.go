// Command nats-auth-manager keeps API tokens fresh in a NATS KV bucket. It
// authenticates against the configured OAuth2 or custom-HTTP providers, writes
// each token to KV, and refreshes it before expiry so rules can reference the
// token as an ordinary KV value.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	flag "github.com/spf13/pflag"
	"rule-router/internal/authmgr"
	"rule-router/internal/authmgr/providers"
	"rule-router/internal/logger"
)

// Timeout constants for auth-manager shutdown
const (
	// shutdownTimeout is the maximum time to wait for graceful shutdown
	shutdownTimeout = 10 * time.Second

	// metricsReadHeaderTimeout bounds how long the metrics server waits for a
	// request's headers, so the listener is not Slowloris-exposed. No
	// WriteTimeout is set on purpose: a large scrape over a slow connection must
	// not be truncated mid-response.
	metricsReadHeaderTimeout = 10 * time.Second

	// metricsIdleTimeout bounds retention of idle keep-alive connections.
	metricsIdleTimeout = 120 * time.Second
)

// version is set at build time via -ldflags "-X main.version=..."
var version = "dev"

func main() {
	if err := run(); err != nil {
		logger.NewBootstrap().Fatal("application error", "error", err)
	}
}

func run() error {
	// Parse flags
	configPath := flag.String("config", "config/auth-manager.yaml", "path to config file")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("nats-auth-manager", version)
		os.Exit(0)
	}

	// Load configuration
	cfg, err := authmgr.Load(*configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Initialize logger
	appLogger, err := logger.New(&cfg.Logging)
	if err != nil {
		return fmt.Errorf("failed to initialize logger: %w", err)
	}
	defer appLogger.Sync()

	appLogger.Info("nats-auth-manager starting", "version", version)

	// Trapped before connecting, because that can wait for NATS without limit
	// and a signal has to end the wait.
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	// Initialize metrics
	var metrics *authmgr.Metrics
	var metricsServer *http.Server
	if cfg.Metrics.Enabled {
		reg := prometheus.NewRegistry()
		metrics, err = authmgr.NewMetrics(reg)
		if err != nil {
			return fmt.Errorf("failed to create metrics: %w", err)
		}

		// Start metrics server
		mux := http.NewServeMux()
		mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
		metricsServer = &http.Server{
			Addr:              cfg.Metrics.Address,
			Handler:           mux,
			ReadHeaderTimeout: metricsReadHeaderTimeout,
			ReadTimeout:       metricsReadHeaderTimeout,
			IdleTimeout:       metricsIdleTimeout,
		}

		go func() {
			appLogger.Info("starting metrics server", "address", cfg.Metrics.Address)
			if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				appLogger.Error("metrics server error", "error", err)
			}
		}()
	} else {
		appLogger.Info("metrics are disabled")
	}

	// Connect to NATS
	natsClient, err := authmgr.NewNATSClient(ctx, &cfg.NATS, &cfg.Storage, appLogger)
	if err != nil {
		if ctx.Err() != nil {
			appLogger.Info("shutdown signal received during startup - exiting", "startup", err)
			return nil
		}
		return fmt.Errorf("failed to create NATS client: %w", err)
	}
	defer natsClient.Close()

	// Create providers from config
	providerList, err := createProviders(cfg.Providers, appLogger)
	if err != nil {
		return fmt.Errorf("failed to create providers: %w", err)
	}

	// Create manager
	manager := authmgr.NewManager(natsClient, providerList, appLogger, metrics)

	// Start manager
	if err := manager.Start(); err != nil {
		return fmt.Errorf("failed to start manager: %w", err)
	}

	// Announce the process on NATS micro discovery ($SRV): identity only,
	// never fatal. Registered once refresh loops are running, so a startup
	// that fails partway never appears. NATSClient.Close stops it.
	kvKeys := make([]string, len(providerList))
	for i, p := range providerList {
		kvKeys[i] = p.ID()
	}
	natsClient.RegisterService(version, kvKeys)

	appLogger.Info("nats-auth-manager running",
		"providers", len(providerList),
		"kvBucket", cfg.Storage.Bucket)

	// Wait for shutdown signal
	<-ctx.Done()

	appLogger.Info("shutdown signal received, stopping...")

	// Graceful shutdown
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := manager.Stop(); err != nil {
		appLogger.Error("error during shutdown", "error", err)
	}

	if metricsServer != nil {
		if err := metricsServer.Shutdown(shutdownCtx); err != nil {
			appLogger.Error("error shutting down metrics server", "error", err)
		}
	}

	select {
	case <-shutdownCtx.Done():
		appLogger.Warn("shutdown timeout exceeded")
	default:
		appLogger.Info("shutdown complete")
	}

	return nil
}

// createProviders instantiates all configured providers
func createProviders(configs []authmgr.ProviderConfig, log *logger.Logger) ([]providers.Provider, error) {
	var providerList []providers.Provider

	for _, cfg := range configs {
		var p providers.Provider

		switch cfg.Type {
		case "oauth2":
			// Already validated by config.Load; kept fatal so a refactor can't
			// silently turn a bad duration into zero.
			refreshBefore, err := time.ParseDuration(cfg.RefreshBefore)
			if err != nil {
				return nil, fmt.Errorf("provider %q: invalid refreshBefore: %w", cfg.ID, err)
			}
			p = providers.NewOAuth2Provider(
				cfg.KVKey,
				cfg.TokenURL,
				cfg.ClientID,
				cfg.ClientSecret,
				cfg.Scopes,
				refreshBefore,
			)

		case "custom-http":
			refreshEvery, err := time.ParseDuration(cfg.RefreshEvery)
			if err != nil {
				return nil, fmt.Errorf("provider %q: invalid refreshEvery: %w", cfg.ID, err)
			}
			p = providers.NewCustomHTTPProvider(
				cfg.KVKey,
				cfg.AuthURL,
				cfg.Method,
				cfg.Headers,
				cfg.Body,
				cfg.TokenPath,
				refreshEvery,
			)

		default:
			return nil, fmt.Errorf("unknown provider type: %s", cfg.Type)
		}

		providerList = append(providerList, p)
		log.Info("provider configured",
			"id", cfg.ID,
			"type", cfg.Type,
			"kvKey", cfg.KVKey)
	}

	return providerList, nil
}
