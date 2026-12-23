package broker

import (
	"context"
	"errors"
	"fmt"
	"net/textproto"
	"runtime/debug"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"rule-router/config"
	"rule-router/internal/deferred"
	"rule-router/internal/logger"
	"rule-router/internal/metrics"
	"rule-router/internal/rule"
)

// Timeout and retry constants for subscription operations
const (
	// subscriptionOperationTimeout is the maximum time for JetStream operations like getting streams/consumers
	subscriptionOperationTimeout = 30 * time.Second

	// minHeartbeatInterval is the minimum heartbeat duration for consumer health checks
	minHeartbeatInterval = 1 * time.Second

	// errorBackoffDelay is the delay after encountering errors to avoid tight retry loops
	errorBackoffDelay = 100 * time.Millisecond

	// deferredActionTimeout bounds execution of a trailing-throttle batch. The
	// triggering message was acknowledged when its window opened, so there is no
	// ack deadline to respect here — this only stops a wedged publish or HTTP
	// call from holding a goroutine forever.
	deferredActionTimeout = 30 * time.Second

	// retryNakDelay is how long JetStream holds a NAK'd message before
	// redelivering it. A plain NAK redelivers at once, so a message whose
	// downstream is briefly down would burn every maxDeliver attempt within
	// milliseconds — and each retry adds load to the struggling dependency.
	retryNakDelay = 5 * time.Second

	// drainSweepWait bounds each Next() while returning buffered messages on
	// shutdown. Buffered messages are already local and return at once; this
	// only covers waiting for the server to confirm the unsubscribe. Kept short
	// because subscriptions are swept one after another: with NATS unreachable
	// each sweep runs to this limit, and the NAKs could not be sent anyway.
	drainSweepWait = 100 * time.Millisecond

	// deferredFlushTimeout bounds the shutdown flush of pending trailing-throttle
	// batches. Anything still unstarted when it expires is dropped and logged.
	deferredFlushTimeout = 10 * time.Second

	// coreActionTimeout bounds all the actions of one core-delivered message.
	// The JetStream path gets its bound from the consumer's ack wait; core
	// delivery has no ack, so this is the equivalent ceiling — and, because a
	// core subscription processes messages one at a time, it is also the longest
	// one message can block its subject. Generous enough for a legitimate slow
	// HTTP action, short enough that a wedged one cannot silently drain the
	// subscription's pending buffer.
	coreActionTimeout = 30 * time.Second
)

// HTTPActionExecutor handles HTTP action execution. Implemented by httpclient.Executor.
// Defined here as an interface to keep the broker package decoupled from httpclient.
type HTTPActionExecutor interface {
	ExecuteHTTPAction(ctx context.Context, action *rule.HTTPAction) error
}

// SubscriptionManager manages JetStream pull subscriptions for rule subjects
// using the JetStream Messages() iterator pattern for optimal performance.
//
// ARCHITECTURE: This manager uses the "Messages() Iterator" pattern recommended by NATS.
// For each rule subject, it creates:
//   - ONE Messages() iterator with internal pre-buffering and optimization
//   - A pool of "worker" goroutines that call iter.Next() in a blocking loop
//
// This leverages JetStream's built-in optimizations while maintaining a work queue pattern.
type SubscriptionManager struct {
	natsConn      *nats.Conn
	jetStream     jetstream.JetStream
	logger        *logger.Logger
	metrics       *metrics.Metrics
	processor     *rule.Processor
	httpExecutor  HTTPActionExecutor
	consumerCfg   *config.ConsumerConfig
	publisher     *ActionPublisher
	coalescer     *deferred.Coalescer
	subscriptions map[string]*Subscription
	wg            sync.WaitGroup
	mu            sync.RWMutex
}

// SetHTTPExecutor sets the HTTP action executor for handling NATS-trigger + HTTP-action rules.
// When set, the SubscriptionManager executes HTTP actions instead of skipping them.
func (sm *SubscriptionManager) SetHTTPExecutor(exec HTTPActionExecutor) {
	sm.httpExecutor = exec
}

// Subscription represents a single JetStream pull consumer with Messages() iterator.
type Subscription struct {
	Subject      string
	ConsumerName string
	StreamName   string
	Consumer     jetstream.Consumer
	Workers      int                       // Number of concurrent workers
	iterator     jetstream.MessagesContext // Messages() iterator
	cancel       context.CancelFunc
	logger       *logger.Logger
	consumerCfg  *config.ConsumerConfig
	wg           sync.WaitGroup // tracks just this subscription's workers
	startMu      sync.Mutex     // serializes startSubscription
}

// NewSubscriptionManager creates a new subscription manager.
func NewSubscriptionManager(
	natsConn *nats.Conn,
	js jetstream.JetStream,
	processor *rule.Processor,
	logger *logger.Logger,
	metrics *metrics.Metrics,
	consumerConfig *config.ConsumerConfig,
	publishConfig *config.PublishConfig,
) *SubscriptionManager {
	sm := &SubscriptionManager{
		natsConn:      natsConn,
		jetStream:     js,
		logger:        logger,
		metrics:       metrics,
		processor:     processor,
		consumerCfg:   consumerConfig,
		publisher:     NewActionPublisher(natsConn, js, publishConfig, logger, metrics),
		subscriptions: make(map[string]*Subscription),
	}
	// The coalescer runs deferred batches through the same executeAction path as
	// the immediate route, so retry policy and metrics are identical. It closes
	// over sm so a later SetHTTPExecutor is picked up.
	sm.coalescer = deferred.New("jetstream", sm.executeAction, deferredActionTimeout, logger, metrics)
	return sm
}

// AddSubscription creates a consumer handle for a subject.
// It accepts a context for cancellation and timeout control.
func (sm *SubscriptionManager) AddSubscription(ctx context.Context, streamName, consumerName, subject string, workers int) error {
	// Use a timeout context for JetStream operations to prevent indefinite blocking
	opCtx, cancel := context.WithTimeout(ctx, subscriptionOperationTimeout)
	defer cancel()

	// Perform network calls OUTSIDE the lock to avoid blocking other goroutines
	stream, err := sm.jetStream.Stream(opCtx, streamName)
	if err != nil {
		return fmt.Errorf("failed to get stream %q: %w", streamName, err)
	}

	consumer, err := stream.Consumer(opCtx, consumerName)
	if err != nil {
		return fmt.Errorf("failed to get consumer %q: %w", consumerName, err)
	}

	sub := &Subscription{
		Subject:      subject,
		ConsumerName: consumerName,
		StreamName:   streamName,
		Consumer:     consumer,
		Workers:      workers,
		logger:       sm.logger,
		consumerCfg:  sm.consumerCfg,
	}

	// Only hold the lock for the map insert
	sm.mu.Lock()
	sm.subscriptions[subject] = sub
	sm.mu.Unlock()

	sm.logger.Debug("subscription added",
		"stream", streamName,
		"consumer", consumerName,
		"subject", subject,
		"workers", workers)

	return nil
}

// AddAndStartSubscription creates a consumer handle and immediately starts
// the iterator and worker pool. Used by RuleKVManager to add subscriptions
// at runtime without a separate Start() call.
func (sm *SubscriptionManager) AddAndStartSubscription(ctx context.Context, streamName, consumerName, subject string, workers int) error {
	sm.mu.RLock()
	_, exists := sm.subscriptions[subject]
	sm.mu.RUnlock()
	if exists {
		sm.logger.Debug("subscription already exists, skipping", "subject", subject)
		return nil
	}

	if err := sm.AddSubscription(ctx, streamName, consumerName, subject, workers); err != nil {
		return err
	}

	sm.mu.RLock()
	sub := sm.subscriptions[subject]
	sm.mu.RUnlock()

	return sm.startSubscription(ctx, sub)
}

// removeSubscriptionTimeout bounds how long RemoveSubscription will wait for
// in-flight workers to finish before logging a warning and returning.
const removeSubscriptionTimeout = 10 * time.Second

// RemoveSubscription stops and removes a subscription by subject.
// Stops the iterator, cancels the context, and waits for the subscription's
// workers to exit so we don't leave goroutines holding the (now-deleted)
// Subscription struct after this returns.
func (sm *SubscriptionManager) RemoveSubscription(subject string) {
	sm.mu.Lock()
	sub, exists := sm.subscriptions[subject]
	if !exists {
		sm.mu.Unlock()
		return
	}
	delete(sm.subscriptions, subject)
	sm.mu.Unlock()

	if sub.iterator != nil {
		sub.iterator.Drain()
	}
	if sub.cancel != nil {
		sub.cancel()
	}

	done := make(chan struct{})
	go func() {
		sub.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		sm.returnBuffered(sub)
		sm.logger.Debug("subscription removed", "subject", subject)
	case <-time.After(removeSubscriptionTimeout):
		sm.logger.Warn("subscription workers did not exit within timeout, abandoning",
			"subject", subject, "timeout", removeSubscriptionTimeout)
	}
}

// returnBuffered NAKs every message still in a drained iterator's buffer.
//
// The iterator pre-fetches up to fetchBatchSize messages. They count against
// the consumer's maxAckPending from the moment the server sends them, so
// discarding them (iterator.Stop) would hold that many slots — shared by
// every instance on the durable — until ackWaitTimeout expires: a rolling
// deploy would stall the consumer for its whole ack window. A plain NAK hands
// them straight back for another instance (or our replacement) to take.
//
// Call only after the iterator is drained and its workers have exited.
func (sm *SubscriptionManager) returnBuffered(sub *Subscription) {
	if sub.iterator == nil {
		return
	}
	returned := 0
	for {
		msg, err := sub.iterator.Next(jetstream.NextMaxWait(drainSweepWait))
		if err != nil {
			break
		}
		if nakErr := msg.Nak(); nakErr != nil {
			sm.logger.Warn("failed to return buffered message on shutdown",
				"subject", sub.Subject, "error", nakErr)
			continue
		}
		returned++
	}
	if returned > 0 {
		sm.logger.Info("returned buffered messages to the consumer",
			"subject", sub.Subject, "count", returned)
	}
}

// Start begins consuming messages from all subscriptions using Messages() iterator.
func (sm *SubscriptionManager) Start(ctx context.Context) error {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if len(sm.subscriptions) == 0 {
		return errors.New("no subscriptions configured")
	}

	sm.logger.Info("starting subscription manager with Messages() iterator pattern",
		"subscriptions", len(sm.subscriptions),
		"fetchBatchSize", sm.consumerCfg.FetchBatchSize,
		"fetchTimeout", sm.consumerCfg.FetchTimeout)

	for _, sub := range sm.subscriptions {
		if err := sm.startSubscription(ctx, sub); err != nil {
			return fmt.Errorf("failed to start subscription for %q: %w", sub.Subject, err)
		}
	}

	sm.logger.Info("all subscriptions started successfully")
	return nil
}

// startSubscription initializes a Messages() iterator and worker pool for a single subscription.
//
// It does nothing if the subscription is already running. KV rules loaded at
// startup are started as they arrive and then reached again by Start; a second
// iterator would double the workers and overwrite the only handle on the first,
// which nothing could then stop.
func (sm *SubscriptionManager) startSubscription(ctx context.Context, sub *Subscription) error {
	sub.startMu.Lock()
	defer sub.startMu.Unlock()
	if sub.iterator != nil {
		return nil
	}

	subCtx, cancel := context.WithCancel(ctx)
	sub.cancel = cancel

	// Calculate heartbeat duration: half of fetch timeout, minimum 1 second
	// This ensures we detect stalled connections before the fetch timeout expires
	heartbeatDuration := sm.consumerCfg.FetchTimeout / 2
	if heartbeatDuration < minHeartbeatInterval {
		heartbeatDuration = minHeartbeatInterval
	}

	sm.logger.Debug("creating Messages() iterator",
		"subject", sub.Subject,
		"pullMaxMessages", sm.consumerCfg.FetchBatchSize,
		"pullExpiry", sm.consumerCfg.FetchTimeout,
		"heartbeat", heartbeatDuration)

	// Create Messages() iterator with JetStream optimizations
	// This establishes a persistent pull subscription with internal pre-buffering
	iter, err := sub.Consumer.Messages(
		jetstream.PullMaxMessages(sm.consumerCfg.FetchBatchSize),
		jetstream.PullExpiry(sm.consumerCfg.FetchTimeout),
		jetstream.PullHeartbeat(heartbeatDuration),
	)
	if err != nil {
		cancel()
		return fmt.Errorf("failed to create Messages() iterator: %w", err)
	}

	// Store iterator for cleanup during shutdown
	sub.iterator = iter

	sm.logger.Info("Messages() iterator created successfully",
		"subject", sub.Subject,
		"stream", sub.StreamName,
		"consumer", sub.ConsumerName,
		"pullMaxMessages", sm.consumerCfg.FetchBatchSize,
		"pullExpiry", sm.consumerCfg.FetchTimeout,
		"heartbeat", heartbeatDuration)

	// Start worker pool - each worker calls iter.Next() in a blocking loop.
	// Workers are tracked by both the manager-wide wg (used by Stop) and the
	// per-subscription wg (used by RemoveSubscription).
	for i := 0; i < sub.Workers; i++ {
		sm.wg.Add(1)
		sub.wg.Add(1)
		go sm.messageWorker(subCtx, sub, i)
	}

	sm.logger.Info("subscription started with worker pool",
		"subject", sub.Subject,
		"workers", sub.Workers)

	return nil
}

// messageWorker continuously pulls messages from the iterator and processes them.
// This replaces both the fetcher and processingWorker pattern with a simpler approach
// that leverages JetStream's internal optimizations.
func (sm *SubscriptionManager) messageWorker(ctx context.Context, sub *Subscription, workerID int) {
	defer sm.wg.Done()
	defer sub.wg.Done()

	sm.logger.Debug("message worker started",
		"subject", sub.Subject,
		"workerID", workerID)

	for {
		// Check for context cancellation before blocking on Next()
		select {
		case <-ctx.Done():
			sm.logger.Debug("message worker context cancelled, shutting down",
				"subject", sub.Subject,
				"workerID", workerID)
			return
		default:
		}

		// Block until message available (key difference from channel-based approach)
		// JetStream handles all buffering, pre-fetching, and optimization internally
		msg, err := sub.iterator.Next()

		if err != nil {
			// Check for normal shutdown conditions first
			if ctx.Err() != nil {
				sm.logger.Debug("message worker detected context cancellation",
					"subject", sub.Subject,
					"workerID", workerID)
				return
			}

			// Check for iterator closed/stopped (normal shutdown)
			if errors.Is(err, jetstream.ErrMsgIteratorClosed) {
				sm.logger.Info("message iterator closed",
					"subject", sub.Subject,
					"workerID", workerID)
				return
			}

			// Log other errors but continue - JetStream will reconnect automatically
			sm.logger.Error("failed to get next message from iterator",
				"subject", sub.Subject,
				"workerID", workerID,
				"error", err,
				"errorType", fmt.Sprintf("%T", err))

			// Brief sleep on persistent errors to avoid tight loop
			time.Sleep(errorBackoffDelay)
			continue
		}

		// Shutting down: a message taken from the drained buffer would only run
		// its actions against a cancelled context and fail. Hand it straight back.
		if ctx.Err() != nil {
			if nakErr := msg.Nak(); nakErr != nil {
				sm.logger.Warn("failed to return message on shutdown",
					"subject", sub.Subject, "error", nakErr)
			}
			return
		}

		// Process message with full error handling and panic recovery
		sm.processMessageWithRecovery(ctx, msg, sub.Subject, workerID)
	}
}

// processMessageWithRecovery wraps message processing with panic recovery and error handling.
// This ensures a single malformed message cannot crash the entire worker.
func (sm *SubscriptionManager) processMessageWithRecovery(ctx context.Context, msg jetstream.Msg, subject string, workerID int) {
	// Defer panic recovery to catch any panics during message processing
	defer func() {
		if r := recover(); r != nil {
			sm.logger.Error("panic recovered in message worker",
				"panic", r,
				"subject", subject,
				"workerID", workerID,
				"stack", string(debug.Stack()))

			// Terminate poison message to prevent redelivery loop
			if termErr := msg.Term(); termErr != nil {
				sm.logger.Error("failed to terminate message after panic",
					"subject", subject,
					"error", termErr)
			}

			if sm.metrics != nil {
				sm.metrics.IncMessagesTotal("error")
			}
		}
	}()

	// Process the message through the rule engine
	if err := sm.processMessage(ctx, msg, subject); err != nil {
		var terminal *terminalError
		redeliver := !errors.As(err, &terminal)
		sm.logger.Error("failed to process message",
			"subject", subject,
			"workerID", workerID,
			"redeliver", redeliver,
			"error", err)

		if redeliver {
			// NAK so the message is redelivered; JetStream's MaxDeliver bounds the
			// attempts and dead-letters one that never succeeds. (Unparseable
			// payloads are handled leniently in the rule engine, not rejected here.)
			// The delay gives a failing downstream time to recover instead of
			// spending every attempt at once. A failure caused by shutdown
			// cancelling the actions is not the message's fault, so it goes back
			// immediately for another instance to pick up.
			var nakErr error
			if ctx.Err() != nil {
				nakErr = msg.Nak()
			} else {
				nakErr = msg.NakWithDelay(retryNakDelay)
			}
			if nakErr != nil {
				sm.logger.Error("failed to NAK message",
					"subject", subject,
					"error", nakErr)
			}
		} else if termErr := msg.Term(); termErr != nil {
			sm.logger.Error("failed to terminate message after permanent action failure",
				"subject", subject,
				"error", termErr)
		}

		if sm.metrics != nil {
			sm.metrics.IncMessagesTotal("error")
		}
	} else {
		// Message processed successfully, acknowledge it
		if ackErr := msg.Ack(); ackErr != nil {
			sm.logger.Error("failed to ACK message",
				"subject", subject,
				"error", ackErr)
		}
		if sm.metrics != nil {
			sm.metrics.IncMessagesTotal("processed")
		}
	}
}

// terminalError marks a message whose failed actions all failed permanently;
// processMessageWithRecovery terminates it instead of NAKing it.
type terminalError struct {
	err error
}

func (e *terminalError) Error() string { return e.err.Error() }
func (e *terminalError) Unwrap() error { return e.err }

// isPermanent reports whether a failed action would fail the same way on
// redelivery, e.g. an httpclient.StatusError for a 4xx. It matches by behavior
// so the broker does not import httpclient.
func isPermanent(err error) bool {
	var p interface{ Permanent() bool }
	return errors.As(err, &p) && p.Permanent()
}

// processMessage handles a single message through the rule engine.
func (sm *SubscriptionManager) processMessage(ctx context.Context, msg jetstream.Msg, triggerSubject string) error {
	start := time.Now()
	if sm.metrics != nil {
		sm.metrics.IncMessagesTotal("received")
	}

	sm.logger.Debug("processing message", "subject", msg.Subject(), "size", len(msg.Data()))

	// Extract headers, canonicalizing keys so rule template lookups are case-insensitive.
	headers := make(map[string]string)
	if msg.Headers() != nil {
		for key, values := range msg.Headers() {
			if len(values) > 0 {
				headers[textproto.CanonicalMIMEHeaderKey(key)] = values[0]
			}
		}
	}

	// Process through rule engine using O(1) KV rule lookup by trigger subject,
	// falling back to index-based pattern matching if no KV rules are loaded.
	// Only JetStream-mode rules are evaluated here; core-mode and reply rules
	// are served by the Responder's core subscriptions.
	outcome, err := sm.processor.ProcessForSubscription(triggerSubject, msg.Subject(), msg.Data(), headers, rule.JetStreamRuleFilter)
	if err != nil {
		// This error will be caught by the caller (processMessageWithRecovery) and handled appropriately.
		return fmt.Errorf("rule processing failed: %w", err)
	}

	// Actions held by a trailing-mode throttle go to the coalescer and fire when
	// their window closes, so the ack no longer waits on them — holding it would
	// just let AckWait expire mid-window and trigger a redelivery. That makes a
	// trailing action at-most-once: a crash inside the window loses the batch.
	//
	// Submitting before the immediate actions run is safe: if one of those fails
	// the message is NAK'd and redelivered, and the re-evaluated batch simply
	// replaces the pending one under the same key rather than emitting twice.
	for _, batch := range outcome.Deferred {
		sm.coalescer.Submit(batch)
	}

	// Bound action execution to the ack window so a slow publish or HTTP call
	// can't outlive redelivery and fire twice. If it can't finish in time the
	// message is NAK'd and redelivered cleanly instead of double-firing.
	actionCtx := ctx
	if aw := sm.consumerCfg.AckWaitTimeout; aw > 0 {
		var cancel context.CancelFunc
		actionCtx, cancel = context.WithTimeout(ctx, aw)
		defer cancel()
	}

	// Run every action even when one fails: the rules behind them are
	// independent, so one rule's broken endpoint must not starve the rest. Any
	// failure a redelivery might fix NAKs the message, which re-fires the
	// actions that succeeded — the usual at-least-once trade. If every failure
	// is permanent, redelivery would only repeat them, so the message is
	// terminated instead.
	// Give each NATS action a Nats-Msg-Id tied to this message's place in its
	// stream. A publish retried after a lost ack, or repeated when this message
	// is redelivered (NAK, crash before the ack), then carries the same ID, and
	// the output stream drops the repeat instead of storing it twice.
	if meta, err := msg.Metadata(); err == nil {
		for _, action := range outcome.Immediate {
			if action.NATS != nil && action.NATS.DedupeKey != "" {
				action.NATS.MsgID = fmt.Sprintf("%s:%d:%s", meta.Stream, meta.Sequence.Stream, action.NATS.DedupeKey)
			}
		}
	}

	var errs []error
	retryable := false
	for _, action := range outcome.Immediate {
		if err := sm.executeAction(actionCtx, action); err != nil {
			// Before the NAK, or the redelivery would find its own window open.
			action.ReleaseThrottle()
			errs = append(errs, err)
			retryable = retryable || !isPermanent(err)
		}
	}
	if len(errs) > 0 {
		err := errors.Join(errs...)
		if !retryable {
			return &terminalError{err: err}
		}
		return err
	}

	duration := time.Since(start)
	sm.logger.Debug("message processed", "subject", msg.Subject(),
		"duration", duration, "actionsPublished", len(outcome.Immediate), "actionsDeferred", len(outcome.Deferred))
	return nil
}

// executeAction runs one evaluated action on this manager's transports. Shared
// by the immediate path and the trailing-throttle coalescer so both get the same
// retry policy and metrics.
func (sm *SubscriptionManager) executeAction(ctx context.Context, action *rule.Action) error {
	switch {
	case action.NATS != nil:
		if err := sm.publisher.PublishWithRetry(ctx, action.NATS); err != nil {
			sm.logger.Error("failed to publish NATS action after retries",
				"actionSubject", action.NATS.Subject,
				"error", err)
			if sm.metrics != nil {
				sm.metrics.IncActionsTotal("error")
			}
			return fmt.Errorf("failed to publish NATS action: %w", err)
		}
		if sm.metrics != nil {
			sm.metrics.IncActionsTotal("success")
		}

	case action.HTTP != nil:
		if sm.httpExecutor == nil {
			sm.logger.Warn("HTTP action skipped - gateway feature not enabled",
				"url", action.HTTP.URL,
				"hint", "Enable features.gateway to handle HTTP actions")
			if sm.metrics != nil {
				sm.metrics.IncActionsTotal("skipped")
			}
			return nil
		}
		if err := sm.httpExecutor.ExecuteHTTPAction(ctx, action.HTTP); err != nil {
			sm.logger.Error("failed to execute HTTP action",
				"url", action.HTTP.URL,
				"method", action.HTTP.Method,
				"error", err)
			if sm.metrics != nil {
				sm.metrics.IncActionsTotal("error")
			}
			return fmt.Errorf("failed to execute HTTP action: %w", err)
		}
		if sm.metrics != nil {
			sm.metrics.IncActionsTotal("success")
		}

	case action.Respond != nil:
		// Defensive: reply rules are core-mode, so JetStreamRuleFilter should
		// keep their respond actions off this path. If one arrives there is
		// nothing to reply to — skip quietly.
		sm.logger.Debug("respond action on JetStream-delivered message has no reply target; skipping")

	default:
		sm.logger.Error("action has no NATS, HTTP, or respond configuration - this should never happen")
	}

	return nil
}

// Stop gracefully shuts down all subscriptions: it drains the iterators, waits
// for every worker to exit, NAKs what was still buffered, then flushes
// trailing-throttle batches. Failures at each step are logged and shutdown
// continues, so there is no error to report.
func (sm *SubscriptionManager) Stop() {
	sm.mu.Lock()
	sm.logger.Info("stopping all subscriptions", "count", len(sm.subscriptions))

	// Step 1: Drain all iterators. Unlike Stop, Drain keeps the pre-fetched
	// buffer readable so step 4 can hand it back rather than strand it.
	subs := make([]*Subscription, 0, len(sm.subscriptions))
	for _, sub := range sm.subscriptions {
		subs = append(subs, sub)
		if sub.iterator != nil {
			sub.iterator.Drain()
		}
	}

	// Step 2: Cancel contexts to unblock workers immediately
	for _, sub := range subs {
		if sub.cancel != nil {
			sub.cancel()
		}
	}
	sm.mu.Unlock()

	// Step 3: Wait for all workers to finish (outside lock to avoid deadlock)
	sm.logger.Debug("waiting for all workers to finish")
	sm.wg.Wait()

	// Step 4: Return still-buffered messages so they don't hold maxAckPending
	// slots until their ack wait expires.
	for _, sub := range subs {
		sm.returnBuffered(sub)
	}

	// Step 5: Flush trailing-throttle batches. Workers are done, so nothing new
	// arrives; this runs before the NATS connection closes so the settled value
	// still gets out.
	flushCtx, cancel := context.WithTimeout(context.Background(), deferredFlushTimeout)
	defer cancel()
	sm.coalescer.Stop(flushCtx)

	sm.logger.Info("all subscriptions stopped successfully")
}

// SubscriptionCount returns the number of active subscriptions.
func (sm *SubscriptionManager) SubscriptionCount() int {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return len(sm.subscriptions)
}
