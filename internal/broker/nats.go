// Package broker owns the NATS connection and everything layered on it:
// JetStream pull consumers, core NATS subscriptions, action publishing, KV
// bucket access, and hot-reload of KV-stored rules.
//
// NATSBroker holds the connection and hands out the pieces built from it.
// SubscriptionManager serves JetStream-mode triggers through worker pools,
// Responder serves core-mode and reply:true triggers, and both publish through
// the shared ActionPublisher so retry and transport selection stay identical.
// StreamResolver discovers which stream covers a subject; RuleKVManager watches
// the rule bucket and swaps rules without a restart.
package broker

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nats.go/micro"
	"rule-router/config"
	"rule-router/internal/logger"
	"rule-router/internal/metrics"
	"rule-router/internal/rule"
)

// Timeout and retry constants for NATS broker operations
const (
	// kvOperationTimeout is the maximum time for KV store operations
	kvOperationTimeout = 10 * time.Second

	// reconnectJitterMin is the minimum jitter for NATS reconnection attempts
	reconnectJitterMin = 100 * time.Millisecond

	// reconnectJitterMax is the maximum jitter for NATS reconnection attempts
	reconnectJitterMax = 1 * time.Second

	// watcherShutdownTimeout is the maximum time to wait for KV watchers to stop
	watcherShutdownTimeout = 5 * time.Second

	// drainTimeout bounds how long the NATS connection will wait for in-flight
	// publishes to drain before forcibly closing on shutdown. Without this,
	// Drain() can block indefinitely when the server is unreachable.
	drainTimeout = 10 * time.Second

	// The first connect to a server that cannot be reached is retried until it
	// answers: exiting would only leave the restart to a supervisor, and some
	// (Nex) give up after a few. The wait doubles from initialConnectRetryWait
	// up to initialConnectMaxWait.
	initialConnectRetryWait = 2 * time.Second
	initialConnectMaxWait   = 15 * time.Second

	// initialConnectMaxRefusals bounds the other failures (rejected or
	// unreadable credentials, TLS), which waiting rarely fixes, so that a
	// misconfiguration still ends in an error. They are retried a few times,
	// initialConnectRetryWait apart, because a server that is still starting or
	// a credential that is being rotated can cause them too.
	initialConnectMaxRefusals = 10
)

// NATSBroker connects to external NATS JetStream servers with KV support and local caching
type NATSBroker struct {
	logger  *logger.Logger
	metrics *metrics.Metrics
	config  *config.Config

	// NATS connection and JetStream interface
	natsConn  *nats.Conn
	jetStream jetstream.JetStream
	kvStores  map[string]jetstream.KeyValue

	// Local KV cache for performance optimization
	localKVCache *rule.LocalKVCache
	kvWatchersMu sync.Mutex // protects kvWatchers across reconnect/shutdown
	kvWatchers   []*kvWatchHandle
	kvWatcherWg  sync.WaitGroup // Tracks KV watcher goroutines for graceful shutdown

	// Stream resolver for JetStream stream discovery
	streamResolver *StreamResolver

	// Shared action publisher (retry + per-action mode resolution)
	publisher *ActionPublisher

	// Subscription manager for message processing
	subscriptionMgr *SubscriptionManager

	// HTTP action executor shared by the JetStream and core-NATS transports.
	// Set by the gateway feature after broker startup, so reads go through
	// HTTPExecutor which takes the mutex (traffic may already be flowing).
	httpExecMu   sync.RWMutex
	httpExecutor HTTPActionExecutor

	// Consumer management - track created consumers
	consumersMu sync.RWMutex
	consumers   map[string]string // subject -> consumer name

	// NATS micro discovery registration (see RegisterService); nil until
	// registered, and left nil if registration failed.
	service micro.Service

	// Context for managing watchers and long-running operations
	ctx    context.Context
	cancel context.CancelFunc
}

// NewNATSBroker creates a new NATS broker that connects to external NATS servers.
// It waits as long as no server can be reached. startCtx ends that wait; it does
// not affect the broker once this returns.
func NewNATSBroker(startCtx context.Context, cfg *config.Config, log *logger.Logger, metrics *metrics.Metrics) (*NATSBroker, error) {
	// Create cancellable context for broker lifecycle management
	ctx, cancel := context.WithCancel(context.Background())

	broker := &NATSBroker{
		logger:       log.With("component", "broker"),
		metrics:      metrics,
		config:       cfg,
		kvStores:     make(map[string]jetstream.KeyValue),
		localKVCache: rule.NewLocalKVCache(log),
		kvWatchers:   make([]*kvWatchHandle, 0),
		consumers:    make(map[string]string),
		ctx:          ctx,
		cancel:       cancel,
	}

	// Attach metrics to the KV cache so hit/miss/size are instrumented
	// (no-op in builds/tests where metrics is nil).
	broker.localKVCache.SetMetrics(metrics)

	// Initialize NATS connection
	if err := broker.initializeNATSConnection(startCtx); err != nil {
		cancel()
		return nil, fmt.Errorf("failed to initialize NATS connection: %w", err)
	}

	// Initialize stream resolver for JetStream stream discovery
	broker.streamResolver = NewStreamResolver(broker.jetStream, log)

	// Discover streams immediately
	if err := broker.streamResolver.Discover(ctx); err != nil {
		cancel()
		return nil, fmt.Errorf("failed to discover JetStream streams: %w", err)
	}

	// Initialize KV stores if enabled
	if cfg.KV.Enabled {
		if err := broker.initializeKVStores(ctx); err != nil {
			cancel()
			return nil, fmt.Errorf("failed to initialize KV stores: %w", err)
		}
	}

	return broker, nil
}

// InitializeSubscriptionManager creates the subscription manager
// Must be called after rule processor is initialized
func (b *NATSBroker) InitializeSubscriptionManager(processor *rule.Processor) {
	b.subscriptionMgr = NewSubscriptionManager(
		b.natsConn,
		b.jetStream,
		processor,
		b.logger,
		b.metrics,
		&b.config.NATS.Consumers,
		&b.config.NATS.Publish,
	)
	b.logger.Info("subscription manager initialized",
		"workerCount", b.config.NATS.Consumers.WorkerCount,
		"fetchBatchSize", b.config.NATS.Consumers.FetchBatchSize,
		"fetchTimeout", b.config.NATS.Consumers.FetchTimeout,
		"publishMode", b.config.NATS.Publish.Mode)
}

// CreateConsumerForSubject creates a durable consumer for the given subject
func (b *NATSBroker) CreateConsumerForSubject(subject string) error {
	b.logger.Debug("creating consumer for subject", "subject", subject)

	// Check if consumer already exists for this subject
	b.consumersMu.RLock()
	existingConsumer, exists := b.consumers[subject]
	b.consumersMu.RUnlock()
	if exists {
		b.logger.Debug("consumer already exists for subject",
			"subject", subject,
			"consumer", existingConsumer)
		return nil
	}

	// Find which stream handles this subject
	streamName, err := b.streamResolver.FindStreamForSubject(subject)
	if err != nil {
		return fmt.Errorf("cannot create consumer for subject %q: %w", subject, err)
	}

	// Generate a valid consumer name
	consumerName := b.generateConsumerName(subject)

	// Map deliver policy from config string to JetStream constant
	deliverPolicy, err := b.parseDeliverPolicy(b.config.NATS.Consumers.DeliverPolicy)
	if err != nil {
		return fmt.Errorf("invalid deliver policy: %w", err)
	}

	// Map replay policy from config string to JetStream constant
	replayPolicy, err := b.parseReplayPolicy(b.config.NATS.Consumers.ReplayPolicy)
	if err != nil {
		return fmt.Errorf("invalid replay policy: %w", err)
	}

	// Create consumer configuration
	consumerConfig := jetstream.ConsumerConfig{
		Durable:       consumerName,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       b.config.NATS.Consumers.AckWaitTimeout,
		MaxDeliver:    b.config.NATS.Consumers.MaxDeliver,
		MaxAckPending: b.config.NATS.Consumers.MaxAckPending,
		DeliverPolicy: deliverPolicy,
		ReplayPolicy:  replayPolicy,
	}

	// Use CreateOrUpdateConsumer for idempotent behavior
	ctx, cancel := context.WithTimeout(b.ctx, kvOperationTimeout)
	defer cancel()

	consumer, err := b.jetStream.CreateOrUpdateConsumer(ctx, streamName, consumerConfig)
	if err != nil {
		return fmt.Errorf("failed to create consumer %q on stream %q for subject %q: %w",
			consumerName, streamName, subject, err)
	}

	// Track the consumer
	b.consumersMu.Lock()
	b.consumers[subject] = consumerName
	b.consumersMu.Unlock()

	// Get consumer info for logging
	info, infoErr := consumer.Info(ctx)
	if infoErr != nil {
		b.logger.Warn("failed to get consumer info after creation",
			"consumer", consumerName,
			"error", infoErr)
	} else if info != nil {
		b.logger.Info("created/updated durable consumer",
			"stream", streamName,
			"consumer", consumerName,
			"subject", subject,
			"pending", info.NumPending,
			"ackWait", info.Config.AckWait,
			"maxDeliver", info.Config.MaxDeliver,
			"maxAckPending", info.Config.MaxAckPending,
			"deliverPolicy", b.config.NATS.Consumers.DeliverPolicy,
			"replayPolicy", b.config.NATS.Consumers.ReplayPolicy)
	}

	return nil
}

// parseDeliverPolicy converts config string to JetStream DeliverPolicy constant
func (b *NATSBroker) parseDeliverPolicy(policy string) (jetstream.DeliverPolicy, error) {
	switch policy {
	case "all":
		return jetstream.DeliverAllPolicy, nil
	case "new":
		return jetstream.DeliverNewPolicy, nil
	case "last":
		return jetstream.DeliverLastPolicy, nil
	default:
		return jetstream.DeliverAllPolicy, fmt.Errorf("unknown deliver policy: %s", policy)
	}
}

// parseReplayPolicy converts config string to JetStream ReplayPolicy constant
func (b *NATSBroker) parseReplayPolicy(policy string) (jetstream.ReplayPolicy, error) {
	switch policy {
	case "instant":
		return jetstream.ReplayInstantPolicy, nil
	case "original":
		return jetstream.ReplayOriginalPolicy, nil
	default:
		return jetstream.ReplayInstantPolicy, fmt.Errorf("unknown replay policy: %s", policy)
	}
}

// AddSubscription creates a pull subscription for a subject.
// It uses the broker's internal context for cancellation.
func (b *NATSBroker) AddSubscription(subject string) error {
	if b.subscriptionMgr == nil {
		return errors.New("subscription manager not initialized")
	}

	// Get consumer name
	b.consumersMu.RLock()
	consumerName, exists := b.consumers[subject]
	b.consumersMu.RUnlock()
	if !exists {
		return fmt.Errorf("consumer not created for subject %q", subject)
	}

	// Get stream name
	streamName, err := b.streamResolver.FindStreamForSubject(subject)
	if err != nil {
		return fmt.Errorf("cannot find stream for subject %q: %w", subject, err)
	}

	// Add subscription with configured worker count, using broker's context
	workers := b.config.NATS.Consumers.WorkerCount
	if err := b.subscriptionMgr.AddSubscription(b.ctx, streamName, consumerName, subject, workers); err != nil {
		return fmt.Errorf("failed to add subscription for %q: %w", subject, err)
	}

	return nil
}

// consumerNameReplacer maps a subject onto the characters a consumer name may
// hold.
var consumerNameReplacer = strings.NewReplacer(
	".", "-", "*", "wildcard", ">", "multi-wildcard",
	" ", "-", "/", "-", "\\", "-", "\t", "-", "\r", "-", "\n", "-",
)

// generateConsumerName returns the durable name for a trigger subject.
//
// Different subjects must never share a name: creating the second consumer
// would silently repoint the first one's filter. The readable form loses
// information ("a.b" and "a-b" both read "a-b"), so it is used alone only when
// it still leads back to this exact subject, and gets a hash of the subject
// otherwise. Changing this function orphans existing consumers.
func (b *NATSBroker) generateConsumerName(subject string) string {
	readable := consumerNameReplacer.Replace(subject)
	name := b.config.NATS.Consumers.ConsumerPrefix + "-" + readable
	if subjectFromConsumerName(readable) == subject {
		return name
	}
	sum := sha256.Sum256([]byte(subject))
	return name + "-" + hex.EncodeToString(sum[:4])
}

// subjectFromConsumerName reads a name back as the one subject that may use it
// without a hash.
func subjectFromConsumerName(readable string) string {
	greedy := ""
	if rest, ok := strings.CutSuffix(readable, "multi-wildcard"); ok {
		readable, greedy = rest, ">"
	}
	return strings.NewReplacer("wildcard", "*", "-", ".").Replace(readable) + greedy
}

// ValidateSubjects checks if all subjects can be mapped to streams
func (b *NATSBroker) ValidateSubjects(subjects []string) error {
	return b.streamResolver.ValidateSubjects(subjects)
}

// StreamResolver returns the stream resolver
func (b *NATSBroker) StreamResolver() *StreamResolver {
	return b.streamResolver
}

// FindStreamForSubject finds the stream name that handles the given subject.
// This is a convenience method that wraps StreamResolver().FindStreamForSubject().
func (b *NATSBroker) FindStreamForSubject(subject string) (string, error) {
	return b.streamResolver.FindStreamForSubject(subject)
}

// SubscriptionManager returns the subscription manager
func (b *NATSBroker) SubscriptionManager() *SubscriptionManager {
	return b.subscriptionMgr
}

// SetHTTPExecutor registers the executor for HTTP actions on NATS-triggered
// rules. It serves both the JetStream SubscriptionManager and the core-NATS
// Responder. Called by the gateway feature when enabled.
func (b *NATSBroker) SetHTTPExecutor(exec HTTPActionExecutor) {
	b.httpExecMu.Lock()
	b.httpExecutor = exec
	b.httpExecMu.Unlock()
	if b.subscriptionMgr != nil {
		b.subscriptionMgr.SetHTTPExecutor(exec)
	}
}

// HTTPExecutor returns the registered HTTP action executor, or nil when the
// gateway feature is disabled.
func (b *NATSBroker) HTTPExecutor() HTTPActionExecutor {
	b.httpExecMu.RLock()
	defer b.httpExecMu.RUnlock()
	return b.httpExecutor
}

// InitializeKVCache populates the local cache and subscribes to changes using
// the Watch API.
//
// The cache is an optimization, not a requirement: KVContext reads straight from
// NATS KV whenever the cache misses, so a caller may log a failure here and carry
// on with correct (if slower) lookups. An error means no bucket could be watched
// at all, in which case the cache is switched off rather than left enabled and
// permanently empty — nothing turns it back on later, since reconnect only cycles
// watchers that were successfully established.
func (b *NATSBroker) InitializeKVCache() error {
	if !b.config.KV.Enabled {
		b.logger.Info("KV not enabled, skipping cache initialization")
		return nil
	}

	if !b.config.KV.LocalCache.Enabled {
		b.logger.Info("local KV cache disabled in configuration")
		b.localKVCache.SetEnabled(false)
		return nil
	}

	if err := b.subscribeToKVChanges(); err != nil {
		b.localKVCache.SetEnabled(false)
		return fmt.Errorf("local KV cache unavailable: %w", err)
	}

	b.logger.Info("local KV cache initialized successfully",
		"cacheEnabled", b.localKVCache.IsEnabled(),
		"stats", b.localKVCache.Stats())

	return nil
}

// subscribeToKVChanges starts one watcher per configured KV bucket.
//
// A bucket that cannot be watched is not fatal on its own: lookups against it
// miss the cache and fall through to a direct NATS KV read, which is correct,
// just slower. It is never retried though — reconnect only cycles watchers that
// already exist — so the degraded state lasts for the life of the process and is
// worth a warning. Only a total failure is returned as an error, because then
// the cache can never hold anything at all.
func (b *NATSBroker) subscribeToKVChanges() error {
	total := len(b.config.KV.Buckets)
	b.logger.Info("subscribing to KV changes using Watch API", "buckets", total)

	var failedBuckets []string
	for _, bucket := range b.config.KV.Buckets {
		if err := b.watchKVBucket(bucket.Name, bucket.KeyFilter); err != nil {
			b.logger.Error("failed to watch KV bucket", "bucket", bucket.Name, "error", err)
			failedBuckets = append(failedBuckets, bucket.Name)
		}
	}

	if total > 0 && len(failedBuckets) == total {
		return fmt.Errorf("no KV bucket could be watched (%s)", strings.Join(failedBuckets, ", "))
	}

	if len(failedBuckets) > 0 {
		b.logger.Warn("KV watch subscriptions partially established; unwatched buckets read directly from NATS KV for the life of the process",
			"watching", len(b.kvWatchers),
			"failed", len(failedBuckets),
			"total", total,
			"failedBuckets", failedBuckets)
	} else {
		b.logger.Info("KV watch subscriptions established", "watchers", len(b.kvWatchers))
	}
	return nil
}

// kvWatchHandle owns a single bucket watcher and the data needed to re-create
// it. The owning goroutine (runKVWatch) is the sole creator of watchers: it
// swaps in a fresh one when self-healing after a close. External callers
// (reconnect restart, shutdown) only ever Stop the current watcher — which the
// goroutine then either rebuilds (if b.ctx is alive) or exits on (if cancelled).
// They read the current watcher under the handle's lock.
type kvWatchHandle struct {
	bucket    string
	keyFilter string
	mu        sync.Mutex
	watcher   jetstream.KeyWatcher
}

// stopKVWatcher stops a watcher, treating an already-torn-down subscription as
// success. The watcher's underlying subscription is created with the broker
// context, and nats.go unsubscribes it on its own as soon as that context is
// cancelled — so on shutdown our explicit Stop() races that goroutine and
// usually loses, returning nats.ErrBadSubscription. That is the expected
// outcome, not a shutdown failure worth reporting.
func stopKVWatcher(w jetstream.KeyWatcher) error {
	if w == nil {
		return nil
	}
	err := w.Stop()
	if err == nil ||
		errors.Is(err, nats.ErrBadSubscription) ||
		errors.Is(err, nats.ErrConnectionClosed) {
		return nil
	}
	return err
}

func (h *kvWatchHandle) current() jetstream.KeyWatcher {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.watcher
}

func (h *kvWatchHandle) set(w jetstream.KeyWatcher) {
	h.mu.Lock()
	h.watcher = w
	h.mu.Unlock()
}

// watchKVBucket creates a watcher for a specific KV bucket using the Watch API.
// The keyFilter controls which keys are watched (e.g. ">" for all, "bldg-a.>" for a subset).
func (b *NATSBroker) watchKVBucket(bucketName string, keyFilter string) error {
	store, exists := b.kvStores[bucketName]
	if !exists {
		return fmt.Errorf("bucket not found: %s", bucketName)
	}

	// Watch keys matching the filter pattern
	// Context from broker ensures watcher stops when broker closes
	watcher, err := store.Watch(b.ctx, keyFilter)
	if err != nil {
		return fmt.Errorf("failed to create watcher for bucket %s (filter %q): %w", bucketName, keyFilter, err)
	}

	h := &kvWatchHandle{bucket: bucketName, keyFilter: keyFilter, watcher: watcher}

	b.kvWatchersMu.Lock()
	b.kvWatchers = append(b.kvWatchers, h)
	b.kvWatchersMu.Unlock()

	// Start goroutine to process watch updates with WaitGroup tracking
	b.kvWatcherWg.Add(1)
	go func() {
		defer b.kvWatcherWg.Done()
		b.runKVWatch(h)
	}()

	b.logger.Info("created KV watcher",
		"bucket", bucketName,
		"keyFilter", keyFilter)

	return nil
}

// restartKVWatchers forces every KV bucket watcher to re-establish after a
// reconnect. Called from the NATS ReconnectHandler. A reconnect can leave a
// watcher's server-side consumer stale without closing its Updates() channel,
// so we Stop each watcher to close the channel; the owning runKVWatch goroutine
// then rebuilds it (b.ctx is still alive). Safe no-op when KV is disabled or no
// watchers were started yet.
func (b *NATSBroker) restartKVWatchers() {
	if !b.config.KV.Enabled || !b.config.KV.LocalCache.Enabled {
		return
	}
	// Bail out if the broker is shutting down — Close() has already cancelled
	// the context and is stopping the watchers itself.
	if b.ctx.Err() != nil {
		return
	}

	b.kvWatchersMu.Lock()
	handles := append([]*kvWatchHandle(nil), b.kvWatchers...)
	b.kvWatchersMu.Unlock()

	if len(handles) == 0 {
		return
	}

	b.logger.Info("re-establishing KV watchers after reconnect", "count", len(handles))

	for _, h := range handles {
		// Stopping closes the watcher's Updates() channel; runKVWatch detects
		// the close and re-creates the watcher in place.
		if err := stopKVWatcher(h.current()); err != nil {
			b.logger.Warn("failed to stop stale KV watcher during reconnect", "bucket", h.bucket, "error", err)
		}
	}
}

// runKVWatch consumes updates for a bucket and self-heals across watcher
// closures. It re-creates the watcher with capped exponential backoff whenever
// the channel closes while b.ctx is still alive — whether from a reconnect
// (forced by restartKVWatchers) or a spontaneous drop (server-side consumer
// deletion). It returns only when b.ctx is cancelled (shutdown). The fresh
// watcher re-delivers the current value/delete marker for every key, so the
// local cache re-syncs.
func (b *NATSBroker) runKVWatch(h *kvWatchHandle) {
	b.logger.Debug("starting KV watch processor", "bucket", h.bucket)

	backoff := kvWatchRetryBaseDelay
	for {
		if b.consumeKVWatch(h.bucket, h.current()) {
			return // clean shutdown (b.ctx cancelled)
		}

		// Channel closed while connected: re-establish with backoff.
		b.logger.Error("KV watcher channel closed; re-establishing", "bucket", h.bucket)
		store, exists := b.kvStores[h.bucket]
		if !exists {
			b.logger.Error("KV store missing; cannot re-establish watcher", "bucket", h.bucket)
			return
		}
		for {
			select {
			case <-b.ctx.Done():
				return
			case <-time.After(backoff):
			}

			w, err := store.Watch(b.ctx, h.keyFilter)
			if err != nil {
				b.logger.Error("failed to re-establish KV watcher, will retry",
					"bucket", h.bucket, "retryIn", backoff, "error", err)
				backoff = nextKVWatchBackoff(backoff)
				continue
			}
			// Don't leak the new watcher if we lost the race with shutdown.
			if b.ctx.Err() != nil {
				_ = w.Stop()
				return
			}

			h.set(w)
			backoff = kvWatchRetryBaseDelay
			b.logger.Info("KV watcher re-established", "bucket", h.bucket)
			break
		}
	}
}

// consumeKVWatch reads from the watcher until its Updates() channel closes.
// Returns true if the loop should terminate permanently (context cancelled),
// false if the channel closed unexpectedly and the watcher should be
// re-established by the caller.
func (b *NATSBroker) consumeKVWatch(bucketName string, watcher jetstream.KeyWatcher) bool {
	for {
		select {
		case <-b.ctx.Done():
			b.logger.Debug("stopping KV watch processor", "bucket", bucketName)
			return true

		case entry, ok := <-watcher.Updates():
			if !ok {
				// Updates() channel closed. A closed channel yields (nil, false)
				// forever, so we MUST stop reading it here — otherwise this loop
				// spins at 100% CPU. Clean shutdown if the context is gone;
				// otherwise signal the caller to re-establish.
				if b.ctx.Err() != nil {
					return true
				}
				return false
			}
			if entry == nil {
				// Initial values sent, now receiving live updates
				b.logger.Info("KV watcher initial sync complete", "bucket", bucketName)
				continue
			}

			b.handleKVUpdate(bucketName, entry)
		}
	}
}

// handleKVUpdate processes a single KV update from the watcher
func (b *NATSBroker) handleKVUpdate(bucketName string, entry jetstream.KeyValueEntry) {
	key := entry.Key()

	// Check for delete operation
	if entry.Operation() == jetstream.KeyValueDelete || entry.Operation() == jetstream.KeyValuePurge {
		b.localKVCache.Delete(bucketName, key)
		b.logger.Debug("deleted from KV cache", "bucket", bucketName, "key", key, "operation", entry.Operation())
		return
	}

	// Process normal update/create.
	b.localKVCache.Set(bucketName, key, rule.DecodeKVValue(entry.Value()))
	b.logger.Debug("updated KV cache from watcher",
		"bucket", bucketName,
		"key", key,
		"revision", entry.Revision())
}

// LocalKVCache returns the local KV cache instance
func (b *NATSBroker) LocalKVCache() *rule.LocalKVCache {
	return b.localKVCache
}

// connectWithRetry calls connect until it succeeds, startCtx ends, or it has
// failed initialConnectMaxRefusals times for a reason other than an unreachable
// server.
func (b *NATSBroker) connectWithRetry(startCtx context.Context, connect func() (*nats.Conn, error)) (*nats.Conn, error) {
	refusals := 0
	unreachableWait := initialConnectRetryWait
	for attempt := 1; ; attempt++ {
		if err := startCtx.Err(); err != nil {
			return nil, fmt.Errorf("stopped before NATS was reachable: %w", err)
		}
		nc, err := connect()
		if err == nil {
			return nc, nil
		}

		wait := initialConnectRetryWait
		if isUnreachable(err) {
			wait = unreachableWait
			unreachableWait = min(2*unreachableWait, initialConnectMaxWait)
			b.logger.Warn("NATS is not reachable, waiting for it",
				"attempt", attempt,
				"retryWait", wait,
				"error", err)
		} else {
			refusals++
			if refusals >= initialConnectMaxRefusals {
				return nil, fmt.Errorf("NATS connect failed %d times: %w", refusals, err)
			}
			b.logger.Warn("NATS connect failed, retrying",
				"failures", refusals,
				"maxFailures", initialConnectMaxRefusals,
				"retryWait", wait,
				"error", err)
		}

		select {
		case <-startCtx.Done():
		case <-time.After(wait):
		}
	}
}

// isUnreachable reports whether a connect failed because no server answered,
// rather than because one refused us or our own settings are wrong. A name that
// does not resolve counts: under docker-compose a service has none until it runs.
func isUnreachable(err error) bool {
	if errors.Is(err, nats.ErrNoServers) || errors.Is(err, nats.ErrTimeout) || errors.Is(err, io.EOF) {
		return true
	}
	// crypto/tls also reports alerts as an OpError ("remote error"); those are
	// refusals, so only the socket operations count.
	var opErr *net.OpError
	return errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "read" || opErr.Op == "write")
}

// initializeNATSConnection establishes the core NATS connection and JetStream context
func (b *NATSBroker) initializeNATSConnection(startCtx context.Context) error {
	b.logger.Info("establishing NATS connection", "urls", b.config.NATS.URLs)

	natsOptions, err := b.buildNATSOptions()
	if err != nil {
		return fmt.Errorf("failed to build NATS options: %w", err)
	}

	urlString := strings.Join(b.config.NATS.URLs, ",")

	b.logger.Debug("connecting to NATS with failover URLs",
		"urlCount", len(b.config.NATS.URLs),
		"urlString", urlString)

	// Downstream setup (JetStream, ConnectedUrl) needs an established connection,
	// so this waits here rather than use nats.RetryOnFailedConnect.
	b.natsConn, err = b.connectWithRetry(startCtx, func() (*nats.Conn, error) {
		return nats.Connect(urlString, natsOptions...)
	})
	if err != nil {
		return fmt.Errorf("failed to connect to NATS: urls=%v, authMethod=%s, tlsEnabled=%v: %w",
			b.config.NATS.URLs,
			b.getAuthMethod(),
			b.config.NATS.TLS.Enable,
			err)
	}

	connectedURL := b.natsConn.ConnectedUrl()
	b.logger.Info("NATS connection established successfully",
		"connectedURL", connectedURL,
		"availableURLs", len(b.config.NATS.URLs))

	// Action publishes are synchronous (see ActionPublisher.publishJetStream), so
	// no async publish options are needed.
	b.jetStream, err = jetstream.New(b.natsConn)
	if err != nil {
		return fmt.Errorf("failed to create JetStream interface: %w", err)
	}

	// One publisher for every path that publishes a rule action without a
	// SubscriptionManager of its own (scheduler, HTTP publishResponse, inbound
	// gateway), so they share the retry policy and mode resolution.
	b.publisher = NewActionPublisher(b.natsConn, b.jetStream, &b.config.NATS.Publish, b.logger, b.metrics)

	b.logger.Info("JetStream interface created successfully with async publishing enabled")
	return nil
}

// initializeKVStores connects to configured KV buckets
func (b *NATSBroker) initializeKVStores(ctx context.Context) error {
	// Change the log message to reflect the new behavior
	b.logger.Info("validating configured KV stores are available", "buckets", b.config.KV.BucketNames())

	for _, bucket := range b.config.KV.Buckets {
		b.logger.Debug("connecting to KV bucket", "bucket", bucket.Name)

		kvCtx, cancel := context.WithTimeout(ctx, kvOperationTimeout)
		kv, err := b.jetStream.KeyValue(kvCtx, bucket.Name)
		cancel()

		if err != nil {
			if errors.Is(err, jetstream.ErrBucketNotFound) {
				// FAIL FAST: The bucket does not exist. Return a user-friendly error.
				return fmt.Errorf(
					"configured KV bucket not found: %q. Please create it before starting the application using 'nats kv add %s'",
					bucket.Name,
					bucket.Name,
				)
			}
			// For all other errors (permissions, connection issues), fail as before.
			return fmt.Errorf("failed to access KV bucket %q: %w", bucket.Name, err)
		}

		b.kvStores[bucket.Name] = kv
		b.logger.Debug("successfully connected to KV bucket", "bucket", bucket.Name)
	}

	b.logger.Info("all configured KV stores validated successfully", "bucketCount", len(b.kvStores))
	return nil
}

// asyncErrorKind classifies an async NATS error for the metric label. The set is
// deliberately tiny: the two kinds worth alerting on, and everything else.
func asyncErrorKind(err error) string {
	switch {
	case errors.Is(err, nats.ErrSlowConsumer):
		return "slow_consumer"
	case err != nil && strings.Contains(strings.ToLower(err.Error()), "permissions violation"):
		return "permissions_violation"
	default:
		return "other"
	}
}

// handleAsyncError logs errors the server or client reports outside any single
// request. This is the ONLY place two important failures are ever announced:
//
//   - Slow consumer: a subscription's handler cannot keep up, so nats.go drops
//     messages from its pending buffer. Core subscriptions run one message at a
//     time (see Responder), so a rule with a slow action is the usual cause.
//   - Permissions violation: the account is not allowed to publish or subscribe
//     on a subject. A denied publish never gets an ack, so without this it looks
//     exactly like a subject with no stream — silence until something times out.
//
// Without a handler installed, nats.go discards both.
func (b *NATSBroker) handleAsyncError(_ *nats.Conn, sub *nats.Subscription, err error) {
	// nats.go passes a nil subscription for a permissions violation (a
	// credential refused $SRV.> included), and runs this callback with no
	// recover, so an unguarded sub.Subject would kill the process.
	subject := ""
	if sub != nil {
		subject = sub.Subject
	}

	kind := asyncErrorKind(err)
	b.logger.Error("NATS asynchronous error",
		"kind", kind,
		"subject", subject,
		"error", err)

	if b.metrics != nil {
		b.metrics.IncNATSAsyncErrors(kind)
	}
}

// buildNATSOptions creates NATS connection options with proper authentication and TLS
func (b *NATSBroker) buildNATSOptions() ([]nats.Option, error) {
	var natsOptions []nats.Option

	natsOptions = append(natsOptions,
		nats.ReconnectWait(b.config.NATS.Connection.ReconnectWait),
		nats.MaxReconnects(b.config.NATS.Connection.MaxReconnects),
		nats.ErrorHandler(b.handleAsyncError),
		// The initial connect fires none of the handlers below, so without this
		// the gauge read 0 on a healthy instance until its first reconnect.
		// nats.go queues it on the same dispatcher as the disconnect/reconnect
		// callbacks, so it cannot land after a disconnect that followed it.
		nats.ConnectHandler(func(*nats.Conn) {
			if b.metrics != nil {
				b.metrics.SetNATSConnectionStatus(true)
			}
		}),
		nats.DisconnectErrHandler(func(nc *nats.Conn, err error) {
			b.logger.Warn("NATS client disconnected", "error", err)
			if b.metrics != nil {
				b.metrics.SetNATSConnectionStatus(false)
			}
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			b.logger.Info("NATS client reconnected", "url", nc.ConnectedUrl())
			if b.metrics != nil {
				b.metrics.SetNATSConnectionStatus(true)
				b.metrics.IncNATSReconnects()
			}
			// KV watchers hold consumer handles that become stale across a
			// reconnect — silently stop delivering updates. Re-establish them
			// so the local KV cache keeps up with bucket changes.
			b.restartKVWatchers()
		}),
		nats.ClosedHandler(func(nc *nats.Conn) {
			b.logger.Error("NATS connection permanently closed", "error", nc.LastError())
			if b.metrics != nil {
				b.metrics.SetNATSConnectionStatus(false)
			}
		}),
		nats.ReconnectJitter(reconnectJitterMin, reconnectJitterMax),
		nats.DrainTimeout(drainTimeout),
	)

	if b.config.NATS.CredsFile != "" {
		b.logger.Info("using NATS JWT authentication with creds file", "credsFile", b.config.NATS.CredsFile)
		natsOptions = append(natsOptions, nats.UserCredentials(b.config.NATS.CredsFile))
	} else if b.config.NATS.NKeySeedFile != "" {
		b.logger.Info("using NATS NKey authentication", "seedFile", b.config.NATS.NKeySeedFile)
		nkeyOpt, err := nats.NkeyOptionFromSeed(b.config.NATS.NKeySeedFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load NKey seed file: %w", err)
		}
		natsOptions = append(natsOptions, nkeyOpt)
	} else if b.config.NATS.Token != "" {
		b.logger.Info("using NATS token authentication")
		natsOptions = append(natsOptions, nats.Token(b.config.NATS.Token))
	} else if b.config.NATS.Username != "" {
		b.logger.Info("using NATS username/password authentication", "username", b.config.NATS.Username)
		natsOptions = append(natsOptions, nats.UserInfo(b.config.NATS.Username, b.config.NATS.Password))
	}

	if b.config.NATS.TLS.Enable {
		b.logger.Info("enabling TLS for NATS connection", "insecure", b.config.NATS.TLS.Insecure)

		tlsConfig := &tls.Config{
			InsecureSkipVerify: b.config.NATS.TLS.Insecure,
		}

		if b.config.NATS.TLS.CertFile != "" && b.config.NATS.TLS.KeyFile != "" {
			cert, err := tls.LoadX509KeyPair(b.config.NATS.TLS.CertFile, b.config.NATS.TLS.KeyFile)
			if err != nil {
				return nil, fmt.Errorf("failed to load NATS TLS client certificate: %w", err)
			}
			tlsConfig.Certificates = []tls.Certificate{cert}
			b.logger.Info("loaded NATS TLS client certificate", "certFile", b.config.NATS.TLS.CertFile)
		}

		if b.config.NATS.TLS.CAFile != "" {
			natsOptions = append(natsOptions, nats.RootCAs(b.config.NATS.TLS.CAFile))
			b.logger.Info("loaded NATS TLS CA certificate", "caFile", b.config.NATS.TLS.CAFile)
		}

		natsOptions = append(natsOptions, nats.Secure(tlsConfig))
	}

	return natsOptions, nil
}

// getAuthMethod returns a human-readable string describing the configured auth method
func (b *NATSBroker) getAuthMethod() string {
	if b.config.NATS.CredsFile != "" {
		return "creds_file"
	}
	if b.config.NATS.NKeySeedFile != "" {
		return "nkey"
	}
	if b.config.NATS.Token != "" {
		return "token"
	}
	if b.config.NATS.Username != "" {
		return "username/password"
	}
	return "none"
}

// KVStores returns a copy of the KV stores map
func (b *NATSBroker) KVStores() map[string]jetstream.KeyValue {
	stores := make(map[string]jetstream.KeyValue)
	for name, store := range b.kvStores {
		stores[name] = store
	}
	return stores
}

// Helper
// JetStream returns the JetStream interface
func (b *NATSBroker) JetStream() jetstream.JetStream {
	return b.jetStream
}

// Conn returns the NATS connection
func (b *NATSBroker) Conn() *nats.Conn {
	return b.natsConn
}

// ConsumerName returns the consumer name for a subject
func (b *NATSBroker) ConsumerName(subject string) string {
	b.consumersMu.RLock()
	name, exists := b.consumers[subject]
	b.consumersMu.RUnlock()
	if exists {
		return name
	}
	return b.generateConsumerName(subject)
}

// newActionMsg builds the NATS message for a rule action: the raw inbound
// payload on passthrough, the evaluated payload otherwise, plus any headers.
func newActionMsg(action *rule.NATSAction) *nats.Msg {
	msg := nats.NewMsg(action.Subject)
	if action.Passthrough {
		msg.Data = action.RawPayload
	} else {
		msg.Data = []byte(action.Payload)
	}
	if len(action.Headers) > 0 {
		msg.Header = make(nats.Header)
		for key, value := range action.Headers {
			msg.Header.Set(key, value)
		}
	}
	// A Nats-Msg-Id the rule sets itself wins over the generated one.
	if action.MsgID != "" && msg.Header.Get(jetstream.MsgIDHeader) == "" {
		if msg.Header == nil {
			msg.Header = make(nats.Header)
		}
		msg.Header.Set(jetstream.MsgIDHeader, action.MsgID)
	}
	return msg
}

// Publish publishes a NATS action on the shared ActionPublisher: the action's
// own mode when set, the configured global mode otherwise, with the configured
// retry policy. Used by the paths that publish without a SubscriptionManager of
// their own (the scheduler, and HTTP publishResponse).
func (b *NATSBroker) Publish(ctx context.Context, action *rule.NATSAction) error {
	return b.publisher.PublishWithRetry(ctx, action)
}

// ActionPublisher returns the shared publisher so features outside this package
// (the inbound gateway) publish actions exactly the way the router does.
func (b *NATSBroker) ActionPublisher() *ActionPublisher {
	return b.publisher
}

// AddAndStartSubscription creates a consumer and immediately starts a pull subscription.
// Used by RuleKVManager to dynamically add subscriptions at runtime.
func (b *NATSBroker) AddAndStartSubscription(subject string) error {
	if b.subscriptionMgr == nil {
		return errors.New("subscription manager not initialized")
	}

	if err := b.CreateConsumerForSubject(subject); err != nil {
		return fmt.Errorf("failed to create consumer for subject %q: %w", subject, err)
	}

	b.consumersMu.RLock()
	consumerName := b.consumers[subject]
	b.consumersMu.RUnlock()

	streamName, err := b.streamResolver.FindStreamForSubject(subject)
	if err != nil {
		return fmt.Errorf("failed to find stream for subject %q: %w", subject, err)
	}

	workers := b.config.NATS.Consumers.WorkerCount
	return b.subscriptionMgr.AddAndStartSubscription(b.ctx, streamName, consumerName, subject, workers)
}

// RemoveSubscription stops and removes a subscription for the given subject.
func (b *NATSBroker) RemoveSubscription(subject string) {
	if b.subscriptionMgr != nil {
		b.subscriptionMgr.RemoveSubscription(subject)
	}
}

// RefreshStreams re-discovers all JetStream streams.
// Used to pick up streams created after initial startup.
func (b *NATSBroker) RefreshStreams() error {
	return b.streamResolver.Refresh(b.ctx)
}

// Close shuts down the broker connections
func (b *NATSBroker) Close() error {
	b.logger.Info("closing NATS broker connections")

	var errors []error

	// Cancel context to stop all watchers and long-running operations
	b.cancel()

	// Stop subscription manager
	if b.subscriptionMgr != nil {
		b.subscriptionMgr.Stop()
	}

	// Stop all KV watchers explicitly (belt and suspenders with context cancellation).
	// b.cancel() above already cancelled b.ctx, so the goroutines exit instead of
	// re-creating once their channels close.
	b.kvWatchersMu.Lock()
	handles := b.kvWatchers
	b.kvWatchers = nil
	b.kvWatchersMu.Unlock()
	for i, h := range handles {
		if err := stopKVWatcher(h.current()); err != nil {
			errors = append(errors, fmt.Errorf("failed to stop KV watcher %d (bucket %s): %w", i, h.bucket, err))
		}
	}

	// Wait for all KV watcher goroutines to finish with a timeout
	kvWatcherDone := make(chan struct{})
	go func() {
		b.kvWatcherWg.Wait()
		close(kvWatcherDone)
	}()

	select {
	case <-kvWatcherDone:
		b.logger.Debug("all KV watcher goroutines stopped")
	case <-time.After(watcherShutdownTimeout):
		b.logger.Warn("timeout waiting for KV watcher goroutines to stop")
	}

	b.consumersMu.RLock()
	consumerCount := len(b.consumers)
	b.consumersMu.RUnlock()
	b.logger.Info("durable consumers remain in NATS for next startup", "consumerCount", consumerCount)

	// Leave discovery before the drain. Logged, not returned: discovery is
	// never a reason for shutdown to report failure.
	if b.service != nil {
		if err := b.service.Stop(); err != nil {
			b.logger.Warn("failed to stop NATS service discovery", "error", err)
		}
	}

	if b.natsConn != nil {
		b.logger.Info("draining NATS connection (publishing pending messages)")
		if err := b.natsConn.Drain(); err != nil {
			errors = append(errors, fmt.Errorf("failed to drain NATS connection: %w", err))
		} else {
			b.logger.Debug("NATS connection drained successfully")
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("errors during NATS broker shutdown: %v", errors)
	}

	b.logger.Info("successfully closed all NATS broker connections")
	return nil
}
