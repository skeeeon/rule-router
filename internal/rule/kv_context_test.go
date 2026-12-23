package rule

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	json "github.com/goccy/go-json"
	"github.com/nats-io/nats.go/jetstream"
	"rule-router/internal/logger"
)

// --- Mocks for NATS JetStream KeyValue Interface (Updated for nats.go v1.42.0+) ---

// mockKeyValueEntry implements the jetstream.KeyValueEntry interface for testing.
type mockKeyValueEntry struct {
	bucket string
	key    string
	value  []byte
}

func (m *mockKeyValueEntry) Bucket() string                  { return m.bucket }
func (m *mockKeyValueEntry) Key() string                     { return m.key }
func (m *mockKeyValueEntry) Value() []byte                   { return m.value }
func (m *mockKeyValueEntry) Revision() uint64                { return 1 }
func (m *mockKeyValueEntry) Created() time.Time              { return time.Now() }
func (m *mockKeyValueEntry) Delta() uint64                   { return 0 }
func (m *mockKeyValueEntry) Operation() jetstream.KeyValueOp { return jetstream.KeyValuePut }

// mockKeyValueStore implements the jetstream.KeyValue interface for testing.
// This version is compatible with the modern nats.go JetStream API.
type mockKeyValueStore struct {
	bucketName string
	store      map[string][]byte
	fail       bool // Flag to simulate infrastructure errors
}

func newMockKVStore(name string) *mockKeyValueStore {
	return &mockKeyValueStore{
		bucketName: name,
		store:      make(map[string][]byte),
	}
}

// --- Implemented Methods (Used by KVContext) ---

func (m *mockKeyValueStore) Get(ctx context.Context, key string) (jetstream.KeyValueEntry, error) {
	if m.fail {
		return nil, errors.New("simulated NATS error")
	}
	value, exists := m.store[key]
	if !exists {
		return nil, jetstream.ErrKeyNotFound
	}
	return &mockKeyValueEntry{bucket: m.bucketName, key: key, value: value}, nil
}

func (m *mockKeyValueStore) Put(ctx context.Context, key string, value []byte) (uint64, error) {
	m.store[key] = value
	return 1, nil
}

func (m *mockKeyValueStore) Bucket() string { return m.bucketName }

// --- Stub Methods (To satisfy the jetstream.KeyValue interface) ---

func (m *mockKeyValueStore) Create(ctx context.Context, key string, value []byte, opts ...jetstream.KVCreateOpt) (uint64, error) {
	if _, exists := m.store[key]; exists {
		return 0, jetstream.ErrKeyExists
	}
	return m.Put(ctx, key, value)
}

func (m *mockKeyValueStore) Update(ctx context.Context, key string, value []byte, last uint64) (uint64, error) {
	return m.Put(ctx, key, value)
}

func (m *mockKeyValueStore) PutString(ctx context.Context, key string, value string) (uint64, error) {
	return m.Put(ctx, key, []byte(value))
}

func (m *mockKeyValueStore) GetRevision(context.Context, string, uint64) (jetstream.KeyValueEntry, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) Delete(context.Context, string, ...jetstream.KVDeleteOpt) error {
	return errors.New("not implemented")
}

func (m *mockKeyValueStore) Purge(context.Context, string, ...jetstream.KVDeleteOpt) error {
	return errors.New("not implemented")
}

func (m *mockKeyValueStore) Watch(context.Context, string, ...jetstream.WatchOpt) (jetstream.KeyWatcher, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) WatchAll(context.Context, ...jetstream.WatchOpt) (jetstream.KeyWatcher, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) WatchFiltered(context.Context, []string, ...jetstream.WatchOpt) (jetstream.KeyWatcher, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) Keys(context.Context, ...jetstream.WatchOpt) ([]string, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) ListKeys(context.Context, ...jetstream.WatchOpt) (jetstream.KeyLister, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) ListKeysFiltered(context.Context, ...string) (jetstream.KeyLister, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) History(context.Context, string, ...jetstream.WatchOpt) ([]jetstream.KeyValueEntry, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) Status(context.Context) (jetstream.KeyValueStatus, error) {
	return nil, errors.New("not implemented")
}

func (m *mockKeyValueStore) PurgeDeletes(context.Context, ...jetstream.KVPurgeOpt) error {
	return errors.New("not implemented")
}

// --- Test Suite ---

// setupTestKVContext creates a KVContext with mock stores and a local cache.
func setupTestKVContext(t *testing.T) (*KVContext, *LocalKVCache) {
	t.Helper()

	// Mock NATS KV Stores
	store1 := newMockKVStore("device_config")
	store1.Put(context.Background(), "sensor-123", []byte(`{"threshold": 30, "location": "room-a"}`))
	store1.Put(context.Background(), "sensor.with.dots", []byte(`{"threshold": 40}`))

	store2 := newMockKVStore("customer_data")
	store2.Put(context.Background(), "cust-abc", []byte(`{"tier": "premium", "profile": {"name": "Acme Corp"}}`))

	// Add a store with primitives and arrays
	store3 := newMockKVStore("primitives")
	store3.Put(context.Background(), "api_key", []byte(`"sk-abc123"`))
	store3.Put(context.Background(), "rate_limit", []byte(`1000`))
	store3.Put(context.Background(), "is_enabled", []byte(`true`))
	store3.Put(context.Background(), "allowed_ips", []byte(`["10.0.0.1", "10.0.0.2"]`))

	stores := map[string]jetstream.KeyValue{
		"device_config": store1,
		"customer_data": store2,
		"primitives":    store3,
	}

	// Local Cache
	cache := NewLocalKVCache(logger.NewNop())

	// Pre-populate cache for some tests
	cache.Set("device_config", "sensor-123", map[string]any{"threshold": 30.0, "location": "room-a"})
	cache.Set("customer_data", "cust-abc", map[string]any{"tier": "premium", "profile": map[string]any{"name": "Acme Corp"}})

	return NewKVContext(stores, logger.NewNop(), cache), cache
}

func TestNewKVContext(t *testing.T) {
	t.Run("initializes successfully", func(t *testing.T) {
		kvCtx, _ := setupTestKVContext(t)
		if kvCtx == nil {
			t.Fatal("KVContext should not be nil")
		}
		if len(kvCtx.stores) != 3 {
			t.Errorf("Expected 3 KV stores, got %d", len(kvCtx.stores))
		}
		if !kvCtx.localCache.IsEnabled() {
			t.Error("Local cache should be enabled")
		}
	})
}

// Renamed and updated tests for new parsing logic
func TestParseKVField(t *testing.T) {
	kvCtx, _ := setupTestKVContext(t)

	tests := []struct {
		name       string
		field      string
		wantBucket string
		wantKey    string
		wantPath   []string
		wantErr    bool
	}{
		{"valid simple path", "@kv.device_config.sensor-123:threshold", "device_config", "sensor-123", []string{"threshold"}, false},
		{"valid deep path", "@kv.customer_data.cust-abc:profile.name", "customer_data", "cust-abc", []string{"profile", "name"}, false},
		{"valid array index", "@kv.customer_data.cust-abc:addresses.0.city", "customer_data", "cust-abc", []string{"addresses", "0", "city"}, false},
		{"valid key with dots", "@kv.device_config.sensor.temp.001:location", "device_config", "sensor.temp.001", []string{"location"}, false},
		{"valid with variables", "@kv.device_config.{device_id}:settings.{pref}", "device_config", "{device_id}", []string{"settings", "{pref}"}, false},
		// Test cases for optional path
		{"no colon - primitive", "@kv.primitives.api_key", "primitives", "api_key", []string{}, false},
		{"empty path after colon", "@kv.primitives.api_key:", "primitives", "api_key", []string{}, false},
		{"key with dots - no colon", "@kv.device_config.sensor.with.dots", "device_config", "sensor.with.dots", []string{}, false},
		// Error cases
		{"invalid no prefix", "kv.device_config.sensor-123:threshold", "", "", nil, true},
		{"invalid multiple colons", "@kv.device_config.sensor-123:path:extra", "", "", nil, true},
		{"invalid no key", "@kv.device_config.:threshold", "", "", nil, true},
		{"invalid no bucket", "@kv..sensor-123:threshold", "", "", nil, true},
		{"invalid bucket/key format with colon", "@kv.device_config:threshold", "", "", nil, true},
		{"invalid bucket/key format no colon", "@kv.device_config", "", "", nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bucket, key, path, err := kvCtx.parseKVField(tt.field)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseKVField() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if bucket != tt.wantBucket {
					t.Errorf("bucket = %q, want %q", bucket, tt.wantBucket)
				}
				if key != tt.wantKey {
					t.Errorf("key = %q, want %q", key, tt.wantKey)
				}
				if !reflect.DeepEqual(path, tt.wantPath) {
					t.Errorf("path = %v, want %v", path, tt.wantPath)
				}
			}
		})
	}
}

func TestGetField_Cache(t *testing.T) {
	kvCtx, _ := setupTestKVContext(t)

	t.Run("cache hit with path", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.device_config.sensor-123:threshold")
		if !ok {
			t.Fatal("Expected to find value in cache")
		}
		if val != 30.0 {
			t.Errorf("got %v, want 30.0", val)
		}
	})

	t.Run("cache hit with deep path", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.customer_data.cust-abc:profile.name")
		if !ok {
			t.Fatal("Expected to find value in cache")
		}
		if val != "Acme Corp" {
			t.Errorf("got %v, want 'Acme Corp'", val)
		}
	})

	t.Run("cache miss", func(t *testing.T) {
		_, ok := kvCtx.Field("@kv.device_config.non-existent-key:field")
		if ok {
			t.Error("Expected a cache miss, but found a value")
		}
	})

	t.Run("cache hit with invalid path", func(t *testing.T) {
		_, ok := kvCtx.Field("@kv.device_config.sensor-123:invalid.path")
		if ok {
			t.Error("Expected lookup to fail for invalid path on cached item")
		}
	})

	t.Run("cache disabled", func(t *testing.T) {
		kvCtx.localCache.SetEnabled(false)
		defer kvCtx.localCache.SetEnabled(true) // Restore for other tests

		// This should now be a cache miss and fall back to NATS (which will succeed)
		val, ok := kvCtx.Field("@kv.device_config.sensor-123:threshold")
		if !ok {
			t.Fatal("Expected to find value via NATS fallback")
		}
		if val != json.Number("30") {
			t.Errorf("got %v, want 30", val)
		}
	})
}

func TestGetField_NATSFallback(t *testing.T) {
	t.Run("successful nats lookup", func(t *testing.T) {
		kvCtx, cache := setupTestKVContext(t)
		cache.Clear() // Isolate this test

		val, ok := kvCtx.Field("@kv.device_config.sensor-123:location")
		if !ok {
			t.Fatal("Expected to find value via NATS")
		}
		if val != "room-a" {
			t.Errorf("got %v, want 'room-a'", val)
		}
	})

	t.Run("key not found in nats", func(t *testing.T) {
		kvCtx, cache := setupTestKVContext(t)
		cache.Clear() // Isolate this test

		_, ok := kvCtx.Field("@kv.device_config.not-a-sensor:field")
		if ok {
			t.Error("Expected lookup to fail for non-existent key")
		}
	})

	t.Run("bucket not configured", func(t *testing.T) {
		kvCtx, cache := setupTestKVContext(t)
		cache.Clear() // Isolate this test

		_, ok := kvCtx.Field("@kv.non_existent_bucket.key:field")
		if ok {
			t.Error("Expected lookup to fail for non-existent bucket")
		}
	})

	t.Run("nats infrastructure error", func(t *testing.T) {
		kvCtx, cache := setupTestKVContext(t)
		cache.Clear() // Isolate this test

		// Get the mock store and set it to fail
		mockStore := kvCtx.stores["device_config"].(*mockKeyValueStore)
		mockStore.fail = true
		defer func() { mockStore.fail = false }()

		_, ok := kvCtx.Field("@kv.device_config.sensor-123:location")
		if ok {
			t.Error("Expected lookup to fail on simulated NATS error")
		}
	})

	t.Run("value is not valid json", func(t *testing.T) {
		kvCtx, cache := setupTestKVContext(t)
		cache.Clear() // Isolate this test

		kvCtx.stores["device_config"].Put(context.Background(), "bad-json", []byte("not json"))
		_, ok := kvCtx.Field("@kv.device_config.bad-json:field")
		if ok {
			t.Error("Expected lookup to fail for non-JSON value")
		}
	})
}

// Test suite for primitive and array support
func TestGetField_PrimitivesAndArrays(t *testing.T) {
	kvCtx, cache := setupTestKVContext(t)
	cache.Clear() // Isolate this test from cache hits

	t.Run("get whole string primitive", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.primitives.api_key")
		if !ok {
			t.Fatal("Expected to get primitive string value")
		}
		if strVal, isStr := val.(string); !isStr || strVal != "sk-abc123" {
			t.Errorf("got %v (%T), want 'sk-abc123' (string)", val, val)
		}
	})

	t.Run("get whole number primitive", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.primitives.rate_limit")
		if !ok {
			t.Fatal("Expected to get primitive number value")
		}
		if val != json.Number("1000") {
			t.Errorf("got %v (%T), want json.Number 1000", val, val)
		}
	})

	t.Run("get whole boolean primitive", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.primitives.is_enabled")
		if !ok {
			t.Fatal("Expected to get primitive boolean value")
		}
		if boolVal, isBool := val.(bool); !isBool || !boolVal {
			t.Errorf("got %v (%T), want true (bool)", val, val)
		}
	})

	t.Run("get whole array", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.primitives.allowed_ips")
		if !ok {
			t.Fatal("Expected to get whole array value")
		}
		expected := []any{"10.0.0.1", "10.0.0.2"}
		if !reflect.DeepEqual(val, expected) {
			t.Errorf("got %v, want %v", val, expected)
		}
	})

	t.Run("get array element by index", func(t *testing.T) {
		val, ok := kvCtx.Field("@kv.primitives.allowed_ips:0")
		if !ok {
			t.Fatal("Expected to get array element by index")
		}
		if strVal, isStr := val.(string); !isStr || strVal != "10.0.0.1" {
			t.Errorf("got %v (%T), want '10.0.0.1' (string)", val, val)
		}
	})

	t.Run("get array element by index out of bounds", func(t *testing.T) {
		_, ok := kvCtx.Field("@kv.primitives.allowed_ips:5")
		if ok {
			t.Error("Expected out-of-bounds array access to fail")
		}
	})

	t.Run("fail to traverse path on primitive", func(t *testing.T) {
		_, ok := kvCtx.Field("@kv.primitives.api_key:some.path")
		if ok {
			t.Error("Expected path traversal on a primitive string to fail")
		}
	})
}

func TestResolveValue_KVNestedVariables(t *testing.T) {
	kvCtx, _ := setupTestKVContext(t)
	resolve := func(t *testing.T, path, payload string) (any, bool) {
		t.Helper()
		ctx, err := NewEvaluationContext([]byte(payload), nil, NewSubjectContext("events.device.sensor-123"), nil,
			NewSystemTimeProvider().CurrentContext(), kvCtx, nil, logger.NewNop())
		if err != nil {
			t.Fatal(err)
		}
		return ctx.ResolveValue(path)
	}

	tests := []struct {
		name, path, payload string
		want                any // nil: must not resolve
	}{
		{"message data", "@kv.device_config.{device_id}:location", `{"device_id":"sensor-123"}`, "room-a"},
		{"subject token", "@kv.device_config.{@subject.2}:location", `{}`, "room-a"},
		{"unresolved variable", "@kv.device_config.{missing_var}:location", `{}`, nil},
		{"key with dots", "@kv.device_config.{id}:threshold", `{"id":"sensor.with.dots"}`, json.Number("40")},
		{"unbalanced brace", "@kv.device_config.{id", `{"id":"sensor-123"}`, nil},
		{"value cannot add a path", "@kv.device_config.{id}", `{"id":"sensor-123:location"}`, nil},
		{"value is not expanded again", "@kv.device_config.{id}:location", `{"id":"{real}","real":"sensor-123"}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := resolve(t, tt.path, tt.payload)
			if ok != (tt.want != nil) {
				t.Fatalf("found = %v (value %v), want %v", ok, got, tt.want)
			}
			if ok && got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// A lookup must give the same answer whether or not the local cache is on. The
// two paths once decoded values differently.
func TestKVContext_CacheDoesNotChangeResults(t *testing.T) {
	tests := []struct {
		raw  string
		want any
	}{
		{"active", "active"},
		{"10.0.0.1", "10.0.0.1"},
		{"2024-01-01", "2024-01-01"},
		{"0012", "0012"},
		{"123 Main St", "123 Main St"},
		{"9007199254740993", json.Number("9007199254740993")},
		{`"quoted"`, "quoted"},
		{"true", true},
		{"", nil},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			store := newMockKVStore("b")
			store.store["k"] = []byte(tt.raw)
			stores := KVStores{"b": store}

			cache := NewLocalKVCache(logger.NewNop())
			cache.Set("b", "k", DecodeKVValue([]byte(tt.raw))) // as the watcher does
			for name, kv := range map[string]*KVContext{
				"cached": NewKVContext(nil, logger.NewNop(), cache),
				"direct": NewKVContext(stores, logger.NewNop(), nil),
			} {
				got, ok := kv.Field("@kv.b.k")
				if !ok || got != tt.want {
					t.Errorf("%s: got %v (%T) found=%v, want %v", name, got, got, ok, tt.want)
				}
			}
		})
	}
}

func TestDecodeJSON_Payloads(t *testing.T) {
	ctx := func(raw string) *EvaluationContext {
		c, err := NewEvaluationContext([]byte(raw), nil, NewSubjectContext("a"), nil,
			NewSystemTimeProvider().CurrentContext(), nil, nil, logger.NewNop())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if got, _ := ctx("10.0.0.1").ResolveValue("@value"); got != "10.0.0.1" {
		t.Errorf("plain-text payload: @value = %v, want it whole", got)
	}
	// Devices that terminate their JSON with a NUL must keep working.
	if got, _ := ctx("{\"a\":\"x\"}\x00").ResolveValue("a"); got != "x" {
		t.Errorf("object with trailing NUL: a = %v, want x", got)
	}
}
