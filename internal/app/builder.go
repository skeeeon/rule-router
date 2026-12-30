// Package app wires the binary's three features — router, gateway, and
// scheduler — onto a shared set of components.
//
// AppBuilder constructs that shared set (logger, metrics, broker, processor, KV
// rule manager) as a BaseApp. Each feature is a lifecycle.Application built on
// top of it, and CompositeApp runs any combination of them under one lifecycle,
// closing the shared resources exactly once.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/pprof"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"rule-router/config"
	"rule-router/internal/broker"
	"rule-router/internal/logger"
	"rule-router/internal/metrics"
	"rule-router/internal/rule"
)

// BaseApp holds the common, initialized components for any application.
type BaseApp struct {
	Logger        *logger.Logger
	Metrics       *metrics.Metrics
	Broker        *broker.NATSBroker
	Processor     *rule.Processor
	Loader        *rule.Loader
	RuleKVManager *broker.RuleKVManager
	MetricsServer *http.Server
	Collector     *metrics.Collector

	// metricsServerWg tracks the metrics server goroutine for graceful shutdown
	metricsServerWg sync.WaitGroup

	// ready reports whether startup finished (NATS connected, initial KV rule
	// sync complete). Set once by MarkReady; the /ready probe additionally
	// live-checks the NATS connection so it flips back on a disconnect.
	ready atomic.Bool
}

// MarkReady marks startup as complete. The app factory calls this once, after the
// broker is connected and any initial KV rule sync has finished.
func (base *BaseApp) MarkReady() {
	base.ready.Store(true)
}

// IsReady backs the /ready probe: startup finished AND the NATS connection is
// currently live. The atomic load provides the happens-before that makes the
// Broker pointer safely visible to the metrics-server goroutine.
func (base *BaseApp) IsReady() bool {
	if !base.ready.Load() || base.Broker == nil {
		return false
	}
	nc := base.Broker.Conn()
	return nc != nil && nc.IsConnected()
}

// AppBuilder constructs the BaseApp components fluently.
type AppBuilder struct {
	cfg       *config.Config
	rulesPath string
	base      *BaseApp
	err       error
}

// NewAppBuilder creates a new builder.
func NewAppBuilder(cfg *config.Config, rulesPath string) *AppBuilder {
	return &AppBuilder{
		cfg:       cfg,
		rulesPath: rulesPath,
		base:      &BaseApp{},
	}
}

// WithLogger creates the logger.
func (b *AppBuilder) WithLogger() *AppBuilder {
	if b.err != nil {
		return b
	}
	b.base.Logger, b.err = logger.New(&b.cfg.Logging)
	if b.err != nil {
		b.err = fmt.Errorf("failed to initialize logger: %w", b.err)
	}
	return b
}

// WithMetrics creates the metrics components.
func (b *AppBuilder) WithMetrics() *AppBuilder {
	if b.err != nil {
		return b
	}
	if !b.cfg.Metrics.Enabled {
		b.base.Logger.Info("metrics disabled")
		return b
	}

	reg := prometheus.NewRegistry()
	var err error
	b.base.Metrics, err = metrics.NewMetrics(reg)
	if err != nil {
		b.err = fmt.Errorf("failed to create metrics service: %w", err)
		return b
	}

	updateInterval, err := time.ParseDuration(b.cfg.Metrics.UpdateInterval)
	if err != nil {
		b.err = fmt.Errorf("invalid metrics update interval: %w", err)
		return b
	}

	b.base.Collector = metrics.NewCollector(b.base.Metrics, updateInterval)
	b.base.Collector.Start()

	// Setup and start the metrics server
	mux := http.NewServeMux()
	mux.Handle(b.cfg.Metrics.Path, promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		Registry:          reg,
		EnableOpenMetrics: true,
	}))

	// Liveness + readiness probes on the always-on ops surface, so router-only and
	// scheduler-only deployments (which run no gateway HTTP server) still expose a
	// probe target. Available only when metrics are enabled, which is off by
	// default (the shipped config files turn it on).
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"healthy"}`))
	})
	mux.HandleFunc("/ready", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if b.base.IsReady() {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"status":"ready"}`))
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"status":"not ready"}`))
		}
	})

	// Registered on this mux explicitly (not via the net/http/pprof import side
	// effect, which only touches http.DefaultServeMux) so it stays opt-in.
	if b.cfg.Metrics.Pprof {
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		b.base.Logger.Warn("pprof enabled on the metrics server; do not expose this port",
			"address", b.cfg.Metrics.Address)
	}

	b.base.MetricsServer = &http.Server{
		Addr:              b.cfg.Metrics.Address,
		Handler:           mux,
		ReadHeaderTimeout: config.DefaultMetricsReadHeaderTimeout,
		ReadTimeout:       config.DefaultMetricsReadHeaderTimeout,
		IdleTimeout:       config.DefaultMetricsIdleTimeout,
	}

	// Track the metrics server goroutine with WaitGroup for graceful shutdown
	b.base.metricsServerWg.Add(1)
	go func() {
		defer b.base.metricsServerWg.Done()
		b.base.Logger.Info("starting metrics server",
			"address", b.cfg.Metrics.Address,
			"path", b.cfg.Metrics.Path)
		if err := b.base.MetricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			b.base.Logger.Error("metrics server error", "error", err)
		}
	}()

	b.base.Logger.Info("metrics initialized successfully",
		"address", b.cfg.Metrics.Address,
		"path", b.cfg.Metrics.Path,
		"updateInterval", updateInterval)

	return b
}

// WithNATSBroker creates the NATS broker and initializes the KV cache. It waits
// for NATS to be reachable until startCtx ends.
func (b *AppBuilder) WithNATSBroker(startCtx context.Context) *AppBuilder {
	if b.err != nil {
		return b
	}
	b.base.Logger.Info("connecting to NATS JetStream server", "urls", b.cfg.NATS.URLs)

	b.base.Broker, b.err = broker.NewNATSBroker(startCtx, b.cfg, b.base.Logger, b.base.Metrics)
	if b.err != nil {
		b.err = fmt.Errorf("failed to create NATS broker: %w", b.err)
		return b
	}

	// Initialize local KV cache if enabled
	if b.cfg.KV.Enabled && b.cfg.KV.LocalCache.Enabled {
		b.base.Logger.Info("initializing local KV cache", "buckets", b.cfg.KV.BucketNames())
		// Non-fatal: rule KV lookups fall through to a direct NATS KV read
		// whenever the cache misses, so a failure here costs speed, not results.
		if err := b.base.Broker.InitializeKVCache(); err != nil {
			b.base.Logger.Error("failed to initialize local KV cache, continuing with direct NATS KV access", "error", err)
		}
	}
	return b
}

// WithRuleProcessor loads rules and creates the rule processor.
func (b *AppBuilder) WithRuleProcessor() *AppBuilder {
	if b.err != nil {
		return b
	}

	kvBuckets := []string{}
	if b.cfg.KV.Enabled {
		kvBuckets = b.cfg.KV.BucketNames()
	}

	rulesLoader := rule.NewLoader(b.base.Logger, kvBuckets)
	rules, err := rulesLoader.LoadFromDirectory(b.rulesPath)
	if err != nil {
		b.err = fmt.Errorf("failed to load rules: %w", err)
		return b
	}

	var kvContext *rule.KVContext
	if b.cfg.KV.Enabled && b.base.Broker != nil {
		kvStores := b.base.Broker.KVStores()
		localKVCache := b.base.Broker.LocalKVCache()
		kvContext = rule.NewKVContext(kvStores, b.base.Logger, localKVCache)
	}

	var sigVerification *rule.SignatureVerification
	if b.cfg.Security.Verification.Enabled {
		sigVerification = rule.NewSignatureVerification(
			b.cfg.Security.Verification.Enabled,
			b.cfg.Security.Verification.PublicKeyHeader,
			b.cfg.Security.Verification.SignatureHeader,
		)
	}

	b.base.Processor = rule.NewProcessor(b.base.Logger,
		rule.WithMetrics(b.base.Metrics),
		rule.WithKVContext(kvContext),
		rule.WithSignatureVerification(sigVerification),
		rule.WithMaxForEachIterations(b.cfg.ForEach.MaxIterations),
	)

	if err := b.base.Processor.LoadRules(rules); err != nil {
		b.err = fmt.Errorf("failed to load rules into processor: %w", err)
		return b
	}

	b.base.Logger.Info("rules loaded successfully",
		"totalRules", len(rules),
		"maxForEachIterations", b.cfg.ForEach.MaxIterations)

	return b
}

// WithKVRuleProcessor creates a Processor without loading rules from files.
// Rules are loaded at runtime via KV Watch. Used when kv.rules.enabled is true.
func (b *AppBuilder) WithKVRuleProcessor() *AppBuilder {
	if b.err != nil {
		return b
	}

	kvBuckets := []string{}
	if b.cfg.KV.Enabled {
		kvBuckets = b.cfg.KV.BucketNames()
	}

	// KV rules never read the process environment: see Loader.DisallowEnv.
	b.base.Loader = rule.NewLoader(b.base.Logger, kvBuckets).DisallowEnv()

	var kvContext *rule.KVContext
	if b.cfg.KV.Enabled && b.base.Broker != nil {
		kvStores := b.base.Broker.KVStores()
		localKVCache := b.base.Broker.LocalKVCache()
		kvContext = rule.NewKVContext(kvStores, b.base.Logger, localKVCache)
	}

	var sigVerification *rule.SignatureVerification
	if b.cfg.Security.Verification.Enabled {
		sigVerification = rule.NewSignatureVerification(
			b.cfg.Security.Verification.Enabled,
			b.cfg.Security.Verification.PublicKeyHeader,
			b.cfg.Security.Verification.SignatureHeader,
		)
	}

	b.base.Processor = rule.NewProcessor(b.base.Logger,
		rule.WithMetrics(b.base.Metrics),
		rule.WithKVContext(kvContext),
		rule.WithSignatureVerification(sigVerification),
		rule.WithMaxForEachIterations(b.cfg.ForEach.MaxIterations),
	)

	b.base.Logger.Info("KV rule processor initialized (rules loaded via KV Watch)")

	return b
}

// WithKVRuleManager creates and starts the KV rule manager.
// Call this after WithKVRuleProcessor and WithNATSBroker.
// Sub-apps should register their callbacks (SetOutboundSubscriber, SetScheduleRebuildFunc)
// on base.RuleKVManager, then call base.RuleKVManager.WaitReady().
func (b *AppBuilder) WithKVRuleManager() *AppBuilder {
	if b.err != nil {
		return b
	}

	kvCfg := b.cfg.KV.Rules
	b.base.RuleKVManager = broker.NewRuleKVManager(
		kvCfg.Bucket,
		kvCfg.AutoProvision,
		b.base.Processor,
		b.base.Broker,
		b.base.Loader,
		b.base.Logger,
	)

	if err := b.base.RuleKVManager.Watch(context.Background()); err != nil {
		b.err = fmt.Errorf("failed to start KV rule watcher: %w", err)
		return b
	}

	b.base.Logger.Info("KV rule manager started", "bucket", kvCfg.Bucket)
	return b
}

// Build finalizes the construction and returns the BaseApp.
// Initializes the SubscriptionManager so it's available to all features.
func (b *AppBuilder) Build() (*BaseApp, error) {
	if b.err != nil {
		return nil, b.err
	}

	// Initialize SubscriptionManager for all features that need NATS-trigger subscriptions
	if b.base.Broker != nil && b.base.Processor != nil {
		b.base.Broker.InitializeSubscriptionManager(b.base.Processor)

		// One pass over every file-loaded rule, whatever feature will run it —
		// action subjects are not validated anywhere else. KV-loaded rules are
		// checked per key by RuleKVManager as they arrive.
		b.base.Broker.WarnUnstreamedActionSubjects(b.base.Processor.AllRules(), b.rulesPath)
	}

	return b.base, nil
}

// ShutdownMetricsServer gracefully shuts down the metrics server and waits for the goroutine to exit.
func (base *BaseApp) ShutdownMetricsServer(ctx context.Context) error {
	if base.MetricsServer == nil {
		return nil
	}

	// Shutdown the HTTP server (this causes ListenAndServe to return)
	if err := base.MetricsServer.Shutdown(ctx); err != nil {
		return fmt.Errorf("failed to shutdown metrics server: %w", err)
	}

	// Wait for the server goroutine to finish
	done := make(chan struct{})
	go func() {
		base.metricsServerWg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("timeout waiting for metrics server goroutine: %w", ctx.Err())
	}
}

// Close gracefully shuts down all shared resources owned by BaseApp.
// Sub-apps should clean up their own resources first, then call this.
func (base *BaseApp) Close() error {
	var errs []error

	// Stop metrics collector
	if base.Collector != nil {
		base.Collector.Stop()
	}

	// Shutdown metrics server
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := base.ShutdownMetricsServer(shutdownCtx); err != nil {
		errs = append(errs, err)
	}

	// The subscription manager is stopped by Broker.Close below, which owns the
	// order the NATS teardown has to happen in (stop consumers, then watchers,
	// then drain). Stopping it here as well only re-logs and re-waits.

	// Stop KV rule manager
	if base.RuleKVManager != nil {
		base.RuleKVManager.Stop()
	}

	// Close NATS broker
	if base.Broker != nil {
		if err := base.Broker.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close NATS broker: %w", err))
		}
	}

	// Sync logger
	if base.Logger != nil {
		base.Logger.Sync()
	}

	// Joined rather than formatted into a string: shutdown errors stay
	// inspectable with errors.Is/As instead of collapsing to prose.
	return errors.Join(errs...)
}
