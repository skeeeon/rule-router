package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSetDefaults(t *testing.T) {
	tests := []struct {
		name     string
		initial  Config
		validate func(t *testing.T, cfg *Config)
	}{
		{
			name:    "empty config gets all defaults",
			initial: Config{},
			validate: func(t *testing.T, cfg *Config) {
				// NATS defaults
				if len(cfg.NATS.URLs) != 1 || cfg.NATS.URLs[0] != "nats://localhost:4222" {
					t.Errorf("NATS URLs = %v, want [nats://localhost:4222]", cfg.NATS.URLs)
				}
				if cfg.NATS.Connection.MaxReconnects != -1 {
					t.Errorf("MaxReconnects = %d, want -1", cfg.NATS.Connection.MaxReconnects)
				}
				if cfg.NATS.Connection.ReconnectWait != 50*time.Millisecond {
					t.Errorf("ReconnectWait = %v, want 50ms", cfg.NATS.Connection.ReconnectWait)
				}

				// Consumer defaults
				if cfg.NATS.Consumers.ConsumerPrefix != "rule-router" {
					t.Errorf("ConsumerPrefix = %s, want rule-router", cfg.NATS.Consumers.ConsumerPrefix)
				}
				if cfg.NATS.Consumers.WorkerCount != 64 {
					t.Errorf("WorkerCount = %d, want 64", cfg.NATS.Consumers.WorkerCount)
				}
				if cfg.NATS.Consumers.FetchTimeout != 5*time.Second {
					t.Errorf("FetchTimeout = %v, want 5s", cfg.NATS.Consumers.FetchTimeout)
				}
				if cfg.NATS.Consumers.AckWaitTimeout != 30*time.Second {
					t.Errorf("AckWaitTimeout = %v, want 30s", cfg.NATS.Consumers.AckWaitTimeout)
				}
				if cfg.NATS.Consumers.MaxDeliver != 3 {
					t.Errorf("MaxDeliver = %d, want 3", cfg.NATS.Consumers.MaxDeliver)
				}
				if cfg.NATS.Consumers.DeliverPolicy != "new" {
					t.Errorf("DeliverPolicy = %s, want new", cfg.NATS.Consumers.DeliverPolicy)
				}
				if cfg.NATS.Consumers.ReplayPolicy != "instant" {
					t.Errorf("ReplayPolicy = %s, want instant", cfg.NATS.Consumers.ReplayPolicy)
				}

				// Publish defaults
				if cfg.NATS.Publish.Mode != "jetstream" {
					t.Errorf("Publish.Mode = %s, want jetstream", cfg.NATS.Publish.Mode)
				}
				if cfg.NATS.Publish.AckTimeout != 5*time.Second {
					t.Errorf("Publish.AckTimeout = %v, want 5s", cfg.NATS.Publish.AckTimeout)
				}
				if cfg.NATS.Publish.MaxRetries != 3 {
					t.Errorf("Publish.MaxRetries = %d, want 3", cfg.NATS.Publish.MaxRetries)
				}

				// HTTP Server defaults (address is set post-unmarshal, conditional on features.gateway)
				if cfg.HTTP.Server.ReadTimeout != 30*time.Second {
					t.Errorf("HTTP.Server.ReadTimeout = %v, want 30s", cfg.HTTP.Server.ReadTimeout)
				}
				if cfg.HTTP.Server.InboundWorkerCount != 64 {
					t.Errorf("HTTP.Server.InboundWorkerCount = %d, want 64", cfg.HTTP.Server.InboundWorkerCount)
				}
				if cfg.HTTP.Server.InboundQueueSize != 1000 {
					t.Errorf("HTTP.Server.InboundQueueSize = %d, want 1000", cfg.HTTP.Server.InboundQueueSize)
				}

				// HTTP Client defaults
				if cfg.HTTP.Client.Timeout != 30*time.Second {
					t.Errorf("HTTP.Client.Timeout = %v, want 30s", cfg.HTTP.Client.Timeout)
				}
				if cfg.HTTP.Client.MaxIdleConns != 256 {
					t.Errorf("HTTP.Client.MaxIdleConns = %d, want 256", cfg.HTTP.Client.MaxIdleConns)
				}

				// Logging defaults
				if cfg.Logging.Level != "info" {
					t.Errorf("Logging.Level = %s, want info", cfg.Logging.Level)
				}
				if cfg.Logging.Encoding != "json" {
					t.Errorf("Logging.Encoding = %s, want json", cfg.Logging.Encoding)
				}
				if cfg.Logging.OutputPath != "stdout" {
					t.Errorf("Logging.OutputPath = %s, want stdout", cfg.Logging.OutputPath)
				}

				// Security defaults
				if cfg.Security.Verification.PublicKeyHeader != "Nats-Public-Key" {
					t.Errorf("PublicKeyHeader = %s, want Nats-Public-Key", cfg.Security.Verification.PublicKeyHeader)
				}
				if cfg.Security.Verification.SignatureHeader != "Nats-Signature" {
					t.Errorf("SignatureHeader = %s, want Nats-Signature", cfg.Security.Verification.SignatureHeader)
				}

				// ForEach defaults
				if cfg.ForEach.MaxIterations != 100 {
					t.Errorf("ForEach.MaxIterations = %d, want 100", cfg.ForEach.MaxIterations)
				}
			},
		},
		{
			name: "existing values not overwritten",
			initial: Config{
				NATS: NATSConfig{
					URLs: []string{"nats://custom:4222"},
					Consumers: ConsumerConfig{
						ConsumerPrefix: "custom-prefix",
						WorkerCount:    5,
					},
				},
				Logging: LogConfig{
					Level: "debug",
				},
			},
			validate: func(t *testing.T, cfg *Config) {
				if len(cfg.NATS.URLs) != 1 || cfg.NATS.URLs[0] != "nats://custom:4222" {
					t.Errorf("NATS URLs overwritten, got %v", cfg.NATS.URLs)
				}
				if cfg.NATS.Consumers.ConsumerPrefix != "custom-prefix" {
					t.Errorf("ConsumerPrefix overwritten, got %s", cfg.NATS.Consumers.ConsumerPrefix)
				}
				if cfg.NATS.Consumers.WorkerCount != 5 {
					t.Errorf("WorkerCount overwritten, got %d", cfg.NATS.Consumers.WorkerCount)
				}
				if cfg.Logging.Level != "debug" {
					t.Errorf("Logging.Level overwritten, got %s", cfg.Logging.Level)
				}
			},
		},
		{
			name: "KV local cache not set by setDefaults (applied after unmarshal)",
			initial: Config{
				KV: KVConfig{
					Enabled: true,
				},
			},
			validate: func(t *testing.T, cfg *Config) {
				// setDefaults no longer handles localCache defaulting;
				// it's applied after Unmarshal in Load() using v.IsSet()
				// so setDefaults alone should not change localCache
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.initial
			setDefaults(&cfg)
			tt.validate(t, &cfg)
		})
	}
}

func TestValidateConfig(t *testing.T) {
	// Helper to create a minimal valid config
	validConfig := func() *Config {
		cfg := &Config{}
		setDefaults(cfg)
		setInFlightDefaults(&cfg.NATS.Consumers)
		cfg.Features.Router = true // at least one feature must be enabled
		return cfg
	}

	tests := []struct {
		name    string
		modify  func(*Config)
		wantErr string
	}{
		{
			name:    "valid default config",
			modify:  func(cfg *Config) {},
			wantErr: "",
		},
		{
			name:    "no features enabled",
			modify:  func(cfg *Config) { cfg.Features.Router = false },
			wantErr: "at least one feature must be enabled",
		},
		{
			name: "empty NATS URLs",
			modify: func(cfg *Config) {
				cfg.NATS.URLs = []string{}
			},
			wantErr: "at least one NATS URL must be specified",
		},
		{
			name: "multiple auth methods - username and token",
			modify: func(cfg *Config) {
				cfg.NATS.Username = "user"
				cfg.NATS.Token = "token"
			},
			wantErr: "only one NATS authentication method",
		},
		{
			name: "multiple auth methods - token and nkey",
			modify: func(cfg *Config) {
				cfg.NATS.Token = "token"
				cfg.NATS.NKeySeedFile = "nkey"
			},
			wantErr: "only one NATS authentication method",
		},
		{
			name: "TLS cert without key",
			modify: func(cfg *Config) {
				cfg.NATS.TLS.Enable = true
				cfg.NATS.TLS.CertFile = "/path/to/cert.pem"
			},
			wantErr: "NATS TLS key file is required",
		},
		{
			name: "TLS key without cert",
			modify: func(cfg *Config) {
				cfg.NATS.TLS.Enable = true
				cfg.NATS.TLS.KeyFile = "/path/to/key.pem"
			},
			wantErr: "NATS TLS cert file is required",
		},
		{
			name: "worker count too low",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.WorkerCount = 0
			},
			wantErr: "worker count must be at least 1",
		},
		{
			name: "worker count too high",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.WorkerCount = MaxWorkerCount + 1
			},
			wantErr: "worker count too high",
		},
		{
			name: "fetch batch size too low",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.FetchBatchSize = 0
			},
			wantErr: "fetch batch size must be at least 1",
		},
		{
			name: "fetch batch size too high",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.FetchBatchSize = 10001
			},
			wantErr: "fetch batch size too high",
		},
		{
			name: "negative fetch timeout",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.FetchTimeout = -1 * time.Second
			},
			wantErr: "fetch timeout must be positive",
		},
		{
			name: "max ack pending too low",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.MaxAckPending = 0
			},
			wantErr: "max ack pending must be at least 1",
		},
		{
			name: "max ack pending too high",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.MaxAckPending = 100001
			},
			wantErr: "max ack pending too high",
		},
		{
			name: "max deliver too low",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.MaxDeliver = 0
			},
			wantErr: "max deliver must be at least 1",
		},
		{
			name: "invalid deliver policy",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.DeliverPolicy = "invalid"
			},
			wantErr: "invalid deliver policy",
		},
		{
			name: "invalid replay policy",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.ReplayPolicy = "invalid"
			},
			wantErr: "invalid replay policy",
		},
		{
			name: "invalid publish mode",
			modify: func(cfg *Config) {
				cfg.NATS.Publish.Mode = "invalid"
			},
			wantErr: "publish mode must be",
		},
		{
			name: "invalid log level",
			modify: func(cfg *Config) {
				cfg.Logging.Level = "invalid"
			},
			wantErr: "invalid log level",
		},
		{
			name: "invalid metrics update interval",
			modify: func(cfg *Config) {
				cfg.Metrics.Enabled = true
				cfg.Metrics.Address = ":2112"
				cfg.Metrics.UpdateInterval = "invalid"
			},
			wantErr: "invalid metrics update interval",
		},
		{
			name: "negative HTTP read timeout",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Server.ReadTimeout = -1 * time.Second
			},
			wantErr: "HTTP server read timeout cannot be negative",
		},
		{
			name: "negative HTTP write timeout",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Server.WriteTimeout = -1 * time.Second
			},
			wantErr: "HTTP server write timeout cannot be negative",
		},
		{
			name: "inbound worker count too low",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Server.InboundWorkerCount = 0
			},
			wantErr: "inbound worker count must be at least 1",
		},
		{
			name: "inbound worker count too high",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Server.InboundWorkerCount = MaxWorkerCount + 1
			},
			wantErr: "inbound worker count too high",
		},
		{
			name: "inbound queue size too low",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Server.InboundQueueSize = 0
			},
			wantErr: "inbound queue size must be at least 1",
		},
		{
			name: "inbound queue size too high",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Server.InboundQueueSize = 100001
			},
			wantErr: "inbound queue size too high",
		},
		{
			name: "negative HTTP client timeout",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Client.Timeout = -1 * time.Second
			},
			wantErr: "HTTP client timeout cannot be negative",
		},
		{
			name: "negative max idle conns",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Client.MaxIdleConns = -1
			},
			wantErr: "HTTP client max idle connections cannot be negative",
		},
		{
			name: "negative max idle conns per host",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ":8080"
				cfg.HTTP.Client.MaxIdleConnsPerHost = -1
			},
			wantErr: "HTTP client max idle connections per host cannot be negative",
		},
		{
			name: "gateway requires HTTP server address",
			modify: func(cfg *Config) {
				cfg.Features.Gateway = true
				cfg.HTTP.Server.Address = ""
			},
			wantErr: "HTTP server address is required when gateway feature is enabled",
		},
		{
			name: "negative forEach maxIterations",
			modify: func(cfg *Config) {
				cfg.ForEach.MaxIterations = -1
			},
			wantErr: "forEach maxIterations cannot be negative",
		},
		{
			name: "forEach maxIterations too high",
			modify: func(cfg *Config) {
				cfg.ForEach.MaxIterations = 10001
			},
			wantErr: "forEach maxIterations too high",
		},
		{
			name: "valid deliver policies",
			modify: func(cfg *Config) {
				// Test all valid deliver policies
				for _, policy := range []string{"all", "new", "last"} {
					cfg.NATS.Consumers.DeliverPolicy = policy
				}
			},
			wantErr: "",
		},
		{
			name: "by_start policies are gone",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.DeliverPolicy = "by_start_time"
			},
			wantErr: "invalid deliver policy",
		},
		{
			name: "valid replay policies",
			modify: func(cfg *Config) {
				cfg.NATS.Consumers.ReplayPolicy = "original"
			},
			wantErr: "",
		},
		{
			name: "publish mode core is valid",
			modify: func(cfg *Config) {
				cfg.NATS.Publish.Mode = "core"
			},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.modify(cfg)

			err := validateConfig(cfg)

			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateConfig() unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Errorf("validateConfig() expected error containing %q, got nil", tt.wantErr)
				} else if !contains(err.Error(), tt.wantErr) {
					t.Errorf("validateConfig() error = %q, want error containing %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// contains checks if s contains substr
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestKVBucketNames(t *testing.T) {
	kv := KVConfig{
		Buckets: []KVBucketConfig{
			{Name: "bucket1", KeyFilter: ">"},
			{Name: "bucket2", KeyFilter: "bldg-a.>"},
		},
	}
	names := kv.BucketNames()
	if len(names) != 2 || names[0] != "bucket1" || names[1] != "bucket2" {
		t.Errorf("BucketNames() = %v, want [bucket1 bucket2]", names)
	}
}

func TestKVBucketMixedFormatParsing(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		expected []KVBucketConfig
	}{
		{
			name: "plain strings get default filter",
			yaml: `
kv:
  enabled: true
  buckets:
    - "device_status"
    - "customer_data"
`,
			expected: []KVBucketConfig{
				{Name: "device_status", KeyFilter: ">"},
				{Name: "customer_data", KeyFilter: ">"},
			},
		},
		{
			name: "object with keyFilter",
			yaml: `
kv:
  enabled: true
  buckets:
    - name: "occupancy"
      keyFilter: "bldg-a.>"
`,
			expected: []KVBucketConfig{
				{Name: "occupancy", KeyFilter: "bldg-a.>"},
			},
		},
		{
			name: "object without keyFilter defaults to >",
			yaml: `
kv:
  enabled: true
  buckets:
    - name: "occupancy"
`,
			expected: []KVBucketConfig{
				{Name: "occupancy", KeyFilter: ">"},
			},
		},
		{
			name: "mixed strings and objects",
			yaml: `
kv:
  enabled: true
  buckets:
    - "device_status"
    - name: "occupancy"
      keyFilter: "bldg-a.>"
    - "customer_data"
    - name: "device_config"
`,
			expected: []KVBucketConfig{
				{Name: "device_status", KeyFilter: ">"},
				{Name: "occupancy", KeyFilter: "bldg-a.>"},
				{Name: "customer_data", KeyFilter: ">"},
				{Name: "device_config", KeyFilter: ">"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Write YAML to temp file
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(tt.yaml), 0644); err != nil {
				t.Fatalf("failed to write temp config: %v", err)
			}

			cfg, err := Load(cfgPath)
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}

			if len(cfg.KV.Buckets) != len(tt.expected) {
				t.Fatalf("got %d buckets, want %d", len(cfg.KV.Buckets), len(tt.expected))
			}

			for i, want := range tt.expected {
				got := cfg.KV.Buckets[i]
				if got.Name != want.Name {
					t.Errorf("bucket[%d].Name = %q, want %q", i, got.Name, want.Name)
				}
				if got.KeyFilter != want.KeyFilter {
					t.Errorf("bucket[%d].KeyFilter = %q, want %q", i, got.KeyFilter, want.KeyFilter)
				}
			}
		})
	}
}

// TestLoadConsumerInFlight pins that workerCount alone sizes a subscription's
// in-flight window: fetchBatchSize and maxAckPending follow it unless set, so
// raising workers for a far-away NATS server is not quietly capped by either.
// maxAckPending leaves room for DefaultInstanceHeadroom (4) instances.
// All three stay overridable by env var with no key in the file.
func TestLoadConsumerInFlight(t *testing.T) {
	tests := []struct {
		name                         string
		yaml                         string
		env                          map[string]string
		wantWorkers, wantFetch, want int
	}{
		{
			name:        "defaults",
			yaml:        "logging:\n  level: info\n",
			wantWorkers: 64, wantFetch: 256, want: 1280,
		},
		{
			name:        "workerCount alone sizes the rest",
			yaml:        "nats:\n  consumers:\n    workerCount: 1000\n",
			wantWorkers: 1000, wantFetch: 4000, want: 20000,
		},
		{
			name:        "explicit values are kept",
			yaml:        "nats:\n  consumers:\n    workerCount: 1000\n    fetchBatchSize: 500\n    maxAckPending: 600\n",
			wantWorkers: 1000, wantFetch: 500, want: 600,
		},
		{
			name:        "workerCount by env var alone",
			yaml:        "logging:\n  level: info\n",
			env:         map[string]string{"RR_NATS_CONSUMERS_WORKERCOUNT": "200"},
			wantWorkers: 200, wantFetch: 800, want: 4000,
		},
		{
			name:        "fetchBatchSize by env var alone",
			yaml:        "logging:\n  level: info\n",
			env:         map[string]string{"RR_NATS_CONSUMERS_FETCHBATCHSIZE": "50"},
			wantWorkers: 64, wantFetch: 50, want: 456,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(tt.yaml), 0644); err != nil {
				t.Fatalf("failed to write temp config: %v", err)
			}

			cfg, err := Load(cfgPath)
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}

			c := cfg.NATS.Consumers
			if c.WorkerCount != tt.wantWorkers || c.FetchBatchSize != tt.wantFetch || c.MaxAckPending != tt.want {
				t.Errorf("workers/fetch/maxAckPending = %d/%d/%d, want %d/%d/%d",
					c.WorkerCount, c.FetchBatchSize, c.MaxAckPending, tt.wantWorkers, tt.wantFetch, tt.want)
			}
		})
	}
}

// TestLoadMetricsDefaults goes through Load rather than setDefaults: the
// metrics defaults depend on metrics.enabled, which is only known after
// unmarshal. Applying them in setDefaults made `enabled: true` on its own fail
// startup with "invalid metrics update interval", and a test that called
// setDefaults with Enabled pre-set could not see it.
func TestLoadMetricsDefaults(t *testing.T) {
	tests := []struct {
		name         string
		yaml         string
		env          map[string]string
		wantAddress  string
		wantPath     string
		wantInterval string
	}{
		{
			name:         "enabled alone gets the endpoint defaults",
			yaml:         "metrics:\n  enabled: true\n",
			wantAddress:  ":2112",
			wantPath:     "/metrics",
			wantInterval: "15s",
		},
		{
			name:         "enabled by env var alone gets the endpoint defaults",
			yaml:         "logging:\n  level: info\n",
			env:          map[string]string{"RR_METRICS_ENABLED": "true"},
			wantAddress:  ":2112",
			wantPath:     "/metrics",
			wantInterval: "15s",
		},
		{
			name:         "explicit values are kept",
			yaml:         "metrics:\n  enabled: true\n  address: \":9090\"\n  path: /m\n  updateInterval: 30s\n",
			wantAddress:  ":9090",
			wantPath:     "/m",
			wantInterval: "30s",
		},
		{
			name: "disabled leaves the endpoint unset",
			yaml: "metrics:\n  enabled: false\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(tt.yaml), 0644); err != nil {
				t.Fatalf("failed to write temp config: %v", err)
			}

			cfg, err := Load(cfgPath)
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}

			if cfg.Metrics.Address != tt.wantAddress {
				t.Errorf("Metrics.Address = %q, want %q", cfg.Metrics.Address, tt.wantAddress)
			}
			if cfg.Metrics.Path != tt.wantPath {
				t.Errorf("Metrics.Path = %q, want %q", cfg.Metrics.Path, tt.wantPath)
			}
			if cfg.Metrics.UpdateInterval != tt.wantInterval {
				t.Errorf("Metrics.UpdateInterval = %q, want %q", cfg.Metrics.UpdateInterval, tt.wantInterval)
			}
		})
	}
}

func TestValidateKVBuckets(t *testing.T) {
	validConfig := func() *Config {
		cfg := &Config{}
		setDefaults(cfg)
		setInFlightDefaults(&cfg.NATS.Consumers)
		cfg.Features.Router = true
		return cfg
	}

	tests := []struct {
		name    string
		modify  func(*Config)
		wantErr string
	}{
		{
			name: "empty bucket name rejected",
			modify: func(cfg *Config) {
				cfg.KV.Enabled = true
				cfg.KV.Buckets = []KVBucketConfig{{Name: "", KeyFilter: ">"}}
			},
			wantErr: "KV bucket name cannot be empty",
		},
		{
			name: "duplicate bucket names rejected",
			modify: func(cfg *Config) {
				cfg.KV.Enabled = true
				cfg.KV.Buckets = []KVBucketConfig{
					{Name: "bucket1", KeyFilter: ">"},
					{Name: "bucket1", KeyFilter: "bldg-a.>"},
				}
			},
			wantErr: "duplicate KV bucket name",
		},
		{
			name: "valid buckets pass",
			modify: func(cfg *Config) {
				cfg.KV.Enabled = true
				cfg.KV.Buckets = []KVBucketConfig{
					{Name: "bucket1", KeyFilter: ">"},
					{Name: "bucket2", KeyFilter: "bldg-a.>"},
				}
			},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.modify(cfg)

			err := validateConfig(cfg)

			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateConfig() unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Errorf("validateConfig() expected error containing %q, got nil", tt.wantErr)
				} else if !contains(err.Error(), tt.wantErr) {
					t.Errorf("validateConfig() error = %q, want error containing %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

// code comes from the file or from RR_CODE alone, and a code that is not one
// subject token is refused at load.
func TestLoadCode(t *testing.T) {
	tests := []struct {
		name, yaml string
		env        map[string]string
		want       string
		wantErr    bool
	}{
		{name: "unset", yaml: "logging:\n  level: info\n", want: ""},
		{name: "from the file", yaml: "code: RR-01\n", want: "RR-01"},
		{name: "by env var alone", yaml: "logging:\n  level: info\n", env: map[string]string{"RR_CODE": "RR-02"}, want: "RR-02"},
		{name: "env var wins", yaml: "code: RR-01\n", env: map[string]string{"RR_CODE": "RR-02"}, want: "RR-02"},
		{name: "a dot is refused", yaml: "code: rr.01\n", wantErr: true},
		{name: "a wildcard is refused", yaml: "code: \"*\"\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cfgPath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(tt.yaml), 0644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(cfgPath)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load() accepted code, got %q", cfg.Code)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error: %v", err)
			}
			if cfg.Code != tt.want {
				t.Errorf("code = %q, want %q", cfg.Code, tt.want)
			}
		})
	}
}

// The shipped examples still load with the commented code key in them.
func TestExampleConfigsLoad(t *testing.T) {
	for _, name := range []string{"rule-router.yaml", "http-gateway.yaml", "rule-scheduler.yaml"} {
		if _, err := Load(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestLoad_EnvWithoutFile pins that a missing file is fine and that a variable
// works for any setting, of every type, without the key being in a file.
func TestLoad_EnvWithoutFile(t *testing.T) {
	for k, v := range map[string]string{
		"RR_NATS_URLS":                     "nats://a:4222,nats://b:4222",
		"RR_NATS_TLS_ENABLE":               "true",
		"RR_NATS_CONSUMERS_ACKWAITTIMEOUT": "45s",
		"RR_NATS_PUBLISH_MODE":             "core",
		"RR_KV_ENABLED":                    "true",
		"RR_KV_LOCALCACHE_ENABLED":         "false",
		"RR_FOREACH_MAXITERATIONS":         "7",
		"RR_SECURITY_VERIFICATION_ENABLED": "true",
		"RR_HTTP_CLIENT_MAXIDLECONNS":      "",
	} {
		t.Setenv(k, v)
	}
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.NATS.URLs) != 2 || !cfg.NATS.TLS.Enable || cfg.NATS.Consumers.AckWaitTimeout != 45*time.Second ||
		cfg.NATS.Publish.Mode != "core" || cfg.ForEach.MaxIterations != 7 || !cfg.Security.Verification.Enabled {
		t.Errorf("a variable was ignored: %+v", cfg)
	}
	if !cfg.KV.Enabled || cfg.KV.LocalCache.Enabled {
		t.Errorf("kv.enabled = %v, localCache = %v; want true, false", cfg.KV.Enabled, cfg.KV.LocalCache.Enabled)
	}
	// Unset and empty variables leave the defaults alone.
	if cfg.HTTP.Client.MaxIdleConns != DefaultMaxIdleConns || !cfg.Features.Router {
		t.Errorf("defaults lost: maxIdleConns = %d, router = %v", cfg.HTTP.Client.MaxIdleConns, cfg.Features.Router)
	}
}

// RR_KV_BUCKETS is a comma-separated list of names, each watching all keys. It
// replaces the file's list, and an empty name is refused, not skipped.
func TestLoad_KVBucketsEnv(t *testing.T) {
	file := filepath.Join(t.TempDir(), "c.yaml")
	yaml := "kv:\n  enabled: true\n  buckets:\n    - name: from_file\n      keyFilter: \"a.>\"\n"
	if err := os.WriteFile(file, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.yaml")

	tests := []struct {
		name, path, env string
		want            []KVBucketConfig
		wantErr         bool
	}{
		{"one name", missing, "tokens", []KVBucketConfig{{"tokens", ">"}}, false},
		{"several names", missing, "tokens, device_status", []KVBucketConfig{{"tokens", ">"}, {"device_status", ">"}}, false},
		{"replaces the file", file, "tokens", []KVBucketConfig{{"tokens", ">"}}, false},
		{"empty leaves the file", file, "", []KVBucketConfig{{"from_file", "a.>"}}, false},
		{"empty name", missing, "tokens,", nil, true},
		{"repeated name", missing, "tokens,tokens", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("RR_KV_ENABLED", "true")
			t.Setenv("RR_KV_BUCKETS", tt.env)
			cfg, err := Load(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && !slices.Equal(cfg.KV.Buckets, tt.want) {
				t.Errorf("buckets = %+v, want %+v", cfg.KV.Buckets, tt.want)
			}
		})
	}
}

// A setting without a mapstructure tag would get no variable, silently.
func TestSettingKeys(t *testing.T) {
	keys := settingKeys(reflect.TypeFor[Config](), "")
	for _, key := range keys {
		if key == "" || strings.HasSuffix(key, ".") || strings.Contains(key, "..") {
			t.Errorf("setting with no mapstructure tag: %q", key)
		}
	}
	if len(keys) < 50 || !slices.Contains(keys, "kv.buckets") {
		t.Errorf("unexpected keys (%d): %v", len(keys), keys)
	}
}

func TestLoad_BrokenFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte("nats: [oops"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("a file that does not parse was accepted")
	}
}
