//go:build !js

package rule

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"rule-router/internal/logger"
)

// Timeout constants for KV operations
const (
	// kvLookupTimeout is the maximum time to wait for a KV store lookup
	kvLookupTimeout = 5 * time.Second
)

// maxParseCacheSize bounds the parsed-field cache. Static KV specs
// (e.g. "@kv.bucket.key:path") resolve to the same string every evaluation
// and benefit from caching; there are only as many distinct static specs as
// appear across all rules, so they fit comfortably under this cap and stay
// cached. Templated specs (e.g. "@kv.customers.{customer_id}:tier") resolve to
// a different string per message — they never hit the cache anyway, so once the
// cap is reached we simply stop adding, which keeps the map bounded.
const maxParseCacheSize = 1024

// parsedKVField caches the result of parsing a KV field specification string,
// avoiding repeated SplitN/SplitPathRespectingBraces on the same resolved field.
type parsedKVField struct {
	bucket   string
	key      string
	jsonPath []string
}

// KVStores is the typed bucket map used by the non-WASM build. The WASM build
// aliases this name to a no-op type so NewKVContext has the same signature
// across both builds — preventing the silent drift CLAUDE.md warns about.
type KVStores = map[string]jetstream.KeyValue

// KVContext provides access to NATS Key-Value stores for rule evaluation and templating
// Now includes local cache support for improved performance
type KVContext struct {
	stores     map[string]jetstream.KeyValue
	logger     *logger.Logger
	localCache *LocalKVCache      // Local cache for performance optimization
	traverser  *JSONPathTraverser // Shared JSON path traversal

	parseMu    sync.RWMutex              // guards parseCache (shared across worker goroutines)
	parseCache map[string]*parsedKVField // bounded cache of parsed field specs
}

// NewKVContext creates a new KV context with the provided KV stores and optional local cache
func NewKVContext(stores KVStores, logger *logger.Logger, localCache *LocalKVCache) *KVContext {
	kvCtx := &KVContext{
		stores:     make(map[string]jetstream.KeyValue),
		logger:     logger.With("component", "kv"),
		localCache: localCache,
		traverser:  defaultTraverser,
		parseCache: make(map[string]*parsedKVField),
	}

	// Copy the stores map to avoid external modification
	for bucket, store := range stores {
		kvCtx.stores[bucket] = store
	}

	cacheStatus := "disabled"
	if localCache != nil && localCache.IsEnabled() {
		cacheStatus = "enabled"
	}

	// Updated log message to reflect new syntax support
	logger.Info("KV context initialized with optional path syntax",
		"bucketCount", len(kvCtx.stores),
		"buckets", kvCtx.getBucketNames(),
		"localCache", cacheStatus,
		"syntax", "@kv.bucket.key[:json.path]")
	return kvCtx
}

// Field retrieves a value from KV store (cache first, then NATS KV fallback).
// Nested variables must already be expanded; see EvaluationContext.ResolveValue.
// Supports format: "@kv.bucket_name.key_name[:json.path.to.field]"
// The colon (:) delimiter is now optional.
// Returns the value and whether it was found successfully
func (kv *KVContext) Field(field string) (any, bool) {
	// Use the renamed and updated parser
	bucket, key, jsonPath, err := kv.parseKVField(field)
	if err != nil {
		kv.logger.Debug("invalid KV field format", "field", field, "error", err)
		return nil, false
	}

	// Enhanced logging
	kv.logger.Debug("looking up KV field with optional path syntax",
		"field", field,
		"bucket", bucket,
		"key", key,
		"jsonPath", jsonPath,
		"hasPath", len(jsonPath) > 0)

	// Try local cache first for maximum performance
	if kv.localCache != nil && kv.localCache.IsEnabled() {
		if cachedValue, found := kv.localCache.Get(bucket, key); found {
			kv.logger.Debug("KV cache hit", "bucket", bucket, "key", key)

			// If no path, return the whole value. Otherwise, traverse.
			if len(jsonPath) == 0 {
				return cachedValue, true
			}

			// Process JSON path using shared traverser
			finalValue, err := kv.traverser.TraversePath(cachedValue, jsonPath)
			if err != nil {
				kv.logger.Debug("JSON path traversal failed on cached value",
					"bucket", bucket, "key", key, "jsonPath", jsonPath, "error", err)
				return nil, false
			}
			return finalValue, true
		}

		kv.logger.Debug("KV cache miss", "bucket", bucket, "key", key)
	}

	// Cache miss or cache disabled - fallback to NATS KV
	kv.logger.Debug("falling back to NATS KV lookup", "bucket", bucket, "key", key)
	return kv.getFromNATSKV(bucket, key, jsonPath)
}

// getFromNATSKV performs direct NATS KV lookup (fallback when cache misses)
func (kv *KVContext) getFromNATSKV(bucket, key string, jsonPath []string) (any, bool) {
	// Check if the bucket exists in our configured stores
	store, exists := kv.stores[bucket]
	if !exists {
		kv.logger.Warn("KV bucket not configured",
			"bucket", bucket,
			"key", key,
			"availableBuckets", kv.getBucketNames(),
			"impact", "KV lookup will fail")
		return nil, false
	}

	// Create context with timeout for KV operations
	ctx, cancel := context.WithTimeout(context.Background(), kvLookupTimeout)
	defer cancel()

	// Perform the KV lookup
	entry, err := store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			kv.logger.Warn("KV key does not exist in bucket",
				"bucket", bucket,
				"key", key,
				"jsonPath", jsonPath,
				"impact", "Rule will use empty value")
			return nil, false
		}

		// All other errors are infrastructure problems
		kv.logger.Error("NATS KV lookup failed - infrastructure issue",
			"bucket", bucket,
			"key", key,
			"error", err,
			"errorType", fmt.Sprintf("%T", err),
			"impact", "Rule will use empty value - investigate NATS connectivity/permissions")
		return nil, false
	}

	value := DecodeKVValue(entry.Value())

	// Populate the cache after a successful lazy-load
	if kv.localCache != nil && kv.localCache.IsEnabled() {
		kv.localCache.Set(bucket, key, value)
		kv.logger.Debug("populated KV cache on first read (lazy-load)", "bucket", bucket, "key", key)
	}

	// Skip traversal if path is empty, returning the entire value
	if len(jsonPath) == 0 {
		kv.logger.Debug("KV lookup returning entire value (no path)",
			"bucket", bucket,
			"key", key,
			"valueType", fmt.Sprintf("%T", value))
		return value, true
	}

	value, err = kv.traverser.TraversePath(value, jsonPath)
	if err != nil {
		kv.logger.Warn("JSON path traversal failed on NATS value",
			"bucket", bucket,
			"key", key,
			"jsonPath", jsonPath,
			"error", err,
			"impact", "KV lookup will fail")
		return nil, false
	}

	kv.logger.Debug("NATS KV lookup with JSON path successful",
		"bucket", bucket,
		"key", key,
		"jsonPath", jsonPath,
		"value", value)
	return value, true
}

// Updated to handle optional JSON path
// parseKVField parses a KV field specification with an optional colon delimiter.
// Format: "@kv.bucket.key[:json.path.to.field]"
// If no colon is present, the entire value is returned (jsonPath is empty).
// If a colon is present with no path, the entire value is also returned.
func (kv *KVContext) parseKVField(field string) (bucket, key string, jsonPath []string, err error) {
	kv.parseMu.RLock()
	cached, ok := kv.parseCache[field]
	kv.parseMu.RUnlock()
	if ok {
		return cached.bucket, cached.key, cached.jsonPath, nil
	}

	bucket, key, jsonPath, err = kv.parseKVFieldUncached(field)
	if err != nil {
		return "", "", nil, err
	}

	kv.parseMu.Lock()
	// Bounded: stop adding once full. Static specs (the ones that actually
	// benefit) populate early and stay; per-message templated specs that would
	// grow the map without ever being reused are simply not cached.
	if len(kv.parseCache) < maxParseCacheSize {
		kv.parseCache[field] = &parsedKVField{bucket: bucket, key: key, jsonPath: jsonPath}
	}
	kv.parseMu.Unlock()

	return bucket, key, jsonPath, nil
}

// parseKVFieldUncached performs the actual parse without consulting the cache.
func (kv *KVContext) parseKVFieldUncached(field string) (bucket, key string, jsonPath []string, err error) {
	if !strings.HasPrefix(field, "@kv.") {
		return "", "", nil, fmt.Errorf("KV field must start with '@kv.', got: %s", field)
	}

	remainder := field[4:]

	// Handle optional colon
	if !strings.Contains(remainder, ":") {
		// No colon: entire remainder is bucket.key, path is empty
		bucketKeyParts := strings.SplitN(remainder, ".", 2)
		if len(bucketKeyParts) != 2 {
			return "", "", nil, fmt.Errorf("KV field without path must have 'bucket.key' format, got: %s", remainder)
		}
		bucket = bucketKeyParts[0]
		key = bucketKeyParts[1]

		if bucket == "" {
			return "", "", nil, fmt.Errorf("KV bucket name cannot be empty in field: %s", field)
		}
		if key == "" {
			return "", "", nil, fmt.Errorf("KV key name cannot be empty in field: %s", field)
		}

		return bucket, key, []string{}, nil // Return empty path slice
	}

	// Has colon: parse normally
	if strings.Count(remainder, ":") > 1 {
		return "", "", nil, fmt.Errorf("KV field must contain at most one ':' delimiter, got: %s", field)
	}

	colonIndex := strings.Index(remainder, ":")
	bucketKeyPart := remainder[:colonIndex]
	jsonPathPart := remainder[colonIndex+1:]

	bucketKeyParts := strings.SplitN(bucketKeyPart, ".", 2)
	if len(bucketKeyParts) != 2 {
		return "", "", nil, fmt.Errorf("KV field must have 'bucket.key' before ':', got: %s", bucketKeyPart)
	}

	bucket = bucketKeyParts[0]
	key = bucketKeyParts[1]

	if bucket == "" {
		return "", "", nil, fmt.Errorf("KV bucket name cannot be empty in field: %s", field)
	}
	if key == "" {
		return "", "", nil, fmt.Errorf("KV key name cannot be empty in field: %s", field)
	}

	// Empty path after colon is a valid way to get the whole value
	if jsonPathPart == "" {
		return bucket, key, []string{}, nil // Return empty path slice
	}

	jsonPath, err = SplitPathRespectingBraces(jsonPathPart)
	if err != nil {
		return "", "", nil, fmt.Errorf("invalid JSON path syntax in field %s: %w", field, err)
	}

	kv.logger.Debug("parsed KV field with colon delimiter",
		"field", field,
		"bucket", bucket,
		"key", key,
		"jsonPath", jsonPath)

	return bucket, key, jsonPath, nil
}

// getBucketNames returns a list of configured bucket names for logging
func (kv *KVContext) getBucketNames() []string {
	names := make([]string, 0, len(kv.stores))
	for bucket := range kv.stores {
		names = append(names, bucket)
	}
	return names
}

// Buckets returns the names of all configured KV buckets
func (kv *KVContext) Buckets() []string {
	return kv.getBucketNames()
}
