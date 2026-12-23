// WASM-compatible KV context — local cache only, no NATS/jetstream dependency.

//go:build js && wasm

package rule

import (
	"fmt"
	"strings"
	"sync"

	"rule-router/internal/logger"
)

// maxParseCacheSize bounds the parsed-field cache (see kv_context.go for the
// rationale). Kept in sync with the non-WASM build to avoid drift.
const maxParseCacheSize = 1024

// parsedKVField caches the result of parsing a KV field specification string.
type parsedKVField struct {
	bucket   string
	key      string
	jsonPath []string
}

// KVStores mirrors the non-WASM type alias so NewKVContext's signature matches
// across builds. WASM has no jetstream dependency, so we use any-valued map —
// nil is the only value callers actually pass in this build.
type KVStores = map[string]any

// KVContext provides access to KV data for rule evaluation.
// In WASM builds, only local cache is supported (no NATS KV stores).
type KVContext struct {
	logger     *logger.Logger
	localCache *LocalKVCache
	traverser  *JSONPathTraverser

	parseMu    sync.RWMutex              // guards parseCache (kept in sync with non-WASM build)
	parseCache map[string]*parsedKVField // bounded cache of parsed field specs
}

// NewKVContext creates a KV context backed by local cache only.
// The stores parameter is accepted for API compatibility but ignored in WASM.
func NewKVContext(stores KVStores, logger *logger.Logger, localCache *LocalKVCache) *KVContext {
	kvCtx := &KVContext{
		logger:     logger.With("component", "kv"),
		localCache: localCache,
		traverser:  defaultTraverser,
		parseCache: make(map[string]*parsedKVField),
	}

	cacheStatus := "disabled"
	if localCache != nil && localCache.IsEnabled() {
		cacheStatus = "enabled"
	}

	logger.Info("KV context initialized (WASM, cache-only)",
		"localCache", cacheStatus,
		"syntax", "@kv.bucket.key[:json.path]")
	return kvCtx
}

func (kv *KVContext) Field(field string) (any, bool) {
	bucket, key, jsonPath, err := kv.parseKVField(field)
	if err != nil {
		kv.logger.Debug("invalid KV field format", "field", field, "error", err)
		return nil, false
	}

	if kv.localCache != nil && kv.localCache.IsEnabled() {
		if cachedValue, found := kv.localCache.Get(bucket, key); found {
			if len(jsonPath) == 0 {
				return cachedValue, true
			}
			finalValue, err := kv.traverser.TraversePath(cachedValue, jsonPath)
			if err != nil {
				return nil, false
			}
			return finalValue, true
		}
	}

	return nil, false
}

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

	if !strings.Contains(remainder, ":") {
		bucketKeyParts := strings.SplitN(remainder, ".", 2)
		if len(bucketKeyParts) != 2 {
			return "", "", nil, fmt.Errorf("KV field without path must have 'bucket.key' format, got: %s", remainder)
		}
		bucket = bucketKeyParts[0]
		key = bucketKeyParts[1]
		if bucket == "" || key == "" {
			return "", "", nil, fmt.Errorf("KV bucket and key cannot be empty in field: %s", field)
		}
		return bucket, key, []string{}, nil
	}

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
	if bucket == "" || key == "" {
		return "", "", nil, fmt.Errorf("KV bucket and key cannot be empty in field: %s", field)
	}

	if jsonPathPart == "" {
		return bucket, key, []string{}, nil
	}

	jsonPath, err = SplitPathRespectingBraces(jsonPathPart)
	if err != nil {
		return "", "", nil, fmt.Errorf("invalid JSON path syntax in field %s: %w", field, err)
	}

	return bucket, key, jsonPath, nil
}

func (kv *KVContext) Buckets() []string {
	return []string{}
}
