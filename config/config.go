// Package config defines the unified rule-router configuration and loads it
// from YAML via Viper, layering RR_-prefixed environment variables over the
// file. A single Config covers every feature in the binary (router, gateway,
// scheduler); the features block selects which of them run.
//
// Defaults and validation limits are exported as constants so callers can
// reference the same values the loader applies.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

// Default timeout and configuration constants
const (
	// DefaultNATSURL is the default NATS server URL
	DefaultNATSURL = "nats://localhost:4222"

	// DefaultReconnectWait is the default delay between NATS reconnection attempts
	DefaultReconnectWait = 50 * time.Millisecond

	// DefaultFetchTimeout is the default timeout for JetStream fetch operations
	DefaultFetchTimeout = 5 * time.Second

	// DefaultAckWaitTimeout is the default timeout for message acknowledgement
	DefaultAckWaitTimeout = 30 * time.Second

	// DefaultPublishAckTimeout is the default timeout for publish acknowledgement
	DefaultPublishAckTimeout = 5 * time.Second

	// DefaultRetryBaseDelay is the default base delay for publish retries
	DefaultRetryBaseDelay = 50 * time.Millisecond

	// DefaultHTTPReadTimeout is the default read timeout for HTTP server
	DefaultHTTPReadTimeout = 30 * time.Second

	// DefaultHTTPWriteTimeout is the default write timeout for HTTP server
	DefaultHTTPWriteTimeout = 30 * time.Second

	// DefaultHTTPIdleTimeout is the default idle timeout for HTTP server
	DefaultHTTPIdleTimeout = 120 * time.Second

	// DefaultHTTPShutdownGracePeriod is the default graceful shutdown period for HTTP server
	DefaultHTTPShutdownGracePeriod = 30 * time.Second

	// DefaultHTTPClientTimeout is the default timeout for HTTP client requests
	DefaultHTTPClientTimeout = 30 * time.Second

	// DefaultHTTPIdleConnTimeout is the default idle connection timeout for HTTP client
	DefaultHTTPIdleConnTimeout = 90 * time.Second

	// DefaultMaxHeaderBytes is the default maximum header size (1MB)
	DefaultMaxHeaderBytes = 1 << 20

	// DefaultMetricsReadHeaderTimeout bounds how long the metrics/health server
	// waits for a request's headers. Without it that listener holds connections
	// open indefinitely (Slowloris). No WriteTimeout is set on purpose: a large
	// scrape over a slow connection must not be truncated mid-response.
	DefaultMetricsReadHeaderTimeout = 10 * time.Second

	// DefaultMetricsIdleTimeout bounds how long an idle keep-alive connection to
	// the metrics/health server is retained.
	DefaultMetricsIdleTimeout = 120 * time.Second
)

// Default numeric configuration values
const (
	// DefaultWorkerCount is the default number of consumer workers per
	// subscription. Each worker waits on a synchronous publish (or an outbound
	// HTTP call), so throughput is roughly workers / round-trip time. Against a
	// local server bench/run.sh kept gaining up to about 512 (8-core machine);
	// the default stays modest because every subscribed subject gets this many
	// workers and 4× as many buffered messages. fetchBatchSize and
	// maxAckPending follow it unless set (see setInFlightDefaults).
	DefaultWorkerCount = 64

	// DefaultInstanceHeadroom is how many instances sharing one durable the
	// derived maxAckPending leaves room for (see setInFlightDefaults).
	DefaultInstanceHeadroom = 4

	// DefaultMaxDeliver is the default maximum delivery attempts per message
	DefaultMaxDeliver = 3

	// DefaultPublishMaxRetries is the default maximum publish retry attempts
	DefaultPublishMaxRetries = 3

	// DefaultMaxIdleConns is the default maximum idle HTTP connections
	DefaultMaxIdleConns = 256

	// DefaultMaxIdleConnsPerHost is the default maximum idle connections per
	// host. Matches DefaultWorkerCount: with fewer, workers calling one host
	// open a fresh TCP/TLS connection per request.
	DefaultMaxIdleConnsPerHost = 64

	// DefaultInboundWorkerCount is the default number of gateway workers
	// draining the fire-and-forget webhook queue.
	DefaultInboundWorkerCount = 64

	// DefaultForEachMaxIterations is the default maximum forEach iterations
	DefaultForEachMaxIterations = 100

	// DefaultInboundQueueSize is the default HTTP inbound queue size
	DefaultInboundQueueSize = 1000
)

// Validation limits
const (
	// MaxWorkerCount is the maximum allowed worker count: a quarter of
	// MaxFetchBatchSize, so the fetch batch derived from it always fits.
	MaxWorkerCount = MaxFetchBatchSize / 4

	// MaxFetchBatchSize is the maximum allowed fetch batch size
	MaxFetchBatchSize = 10000

	// MaxAckPending is the maximum allowed pending acknowledgements
	MaxAckPending = 100000

	// MaxForEachIterations is the maximum allowed forEach iterations
	MaxForEachIterations = 10000

	// MaxInboundQueueSize is the maximum allowed inbound queue size
	MaxInboundQueueSize = 100000
)

// Default string configuration values
const (
	// DefaultConsumerPrefix is the default prefix for consumer names
	DefaultConsumerPrefix = "rule-router"

	// DefaultPublishMode is the default NATS publish mode
	DefaultPublishMode = "jetstream"

	// DefaultDeliverPolicy is the default consumer deliver policy
	DefaultDeliverPolicy = "new"

	// DefaultReplayPolicy is the default consumer replay policy
	DefaultReplayPolicy = "instant"

	// DefaultLogLevel is the default logging level
	DefaultLogLevel = "info"

	// DefaultLogEncoding is the default log encoding format
	DefaultLogEncoding = "json"

	// DefaultLogOutput is the default log output destination
	DefaultLogOutput = "stdout"

	// DefaultMetricsAddress is the default metrics server address
	DefaultMetricsAddress = ":2112"

	// DefaultMetricsPath is the default metrics endpoint path
	DefaultMetricsPath = "/metrics"

	// DefaultMetricsUpdateInterval is how often the system gauges refresh
	DefaultMetricsUpdateInterval = "15s"

	// DefaultHTTPServerAddress is the default HTTP server address
	DefaultHTTPServerAddress = ":8080"

	// DefaultPublicKeyHeader is the default header for NKey public key
	DefaultPublicKeyHeader = "Nats-Public-Key"

	// DefaultSignatureHeader is the default header for NKey signature
	DefaultSignatureHeader = "Nats-Signature"
)

// FeaturesConfig controls which application features are enabled in the unified binary.
// When no features block is present in config, Router defaults to true for backward compatibility.
type FeaturesConfig struct {
	Router    bool `json:"router" yaml:"router" mapstructure:"router"`
	Gateway   bool `json:"gateway" yaml:"gateway" mapstructure:"gateway"`
	Scheduler bool `json:"scheduler" yaml:"scheduler" mapstructure:"scheduler"`
}

// Config represents the unified configuration for rule-router
type Config struct {
	// Code is this instance's Thing code on Stone-Age.io. When set, service
	// discovery carries it as metadata "code", the key the console joins a
	// running service to its Thing on. Optional: off the platform there is no
	// Thing. RR_CODE sets it too.
	Code string `json:"code,omitempty" yaml:"code,omitempty" mapstructure:"code"`

	Features FeaturesConfig `json:"features,omitempty" yaml:"features,omitempty" mapstructure:"features"`
	NATS     NATSConfig     `json:"nats" yaml:"nats" mapstructure:"nats"`
	HTTP     HTTPConfig     `json:"http,omitempty" yaml:"http,omitempty" mapstructure:"http"`
	Logging  LogConfig      `json:"logging" yaml:"logging" mapstructure:"logging"`
	Metrics  MetricsConfig  `json:"metrics" yaml:"metrics" mapstructure:"metrics"`
	KV       KVConfig       `json:"kv" yaml:"kv" mapstructure:"kv"`
	Security SecurityConfig `json:"security" yaml:"security" mapstructure:"security"`
	ForEach  ForEachConfig  `json:"forEach" yaml:"forEach" mapstructure:"forEach"`
}

// ForEachConfig contains configuration for array iteration operations
type ForEachConfig struct {
	MaxIterations int `json:"maxIterations" yaml:"maxIterations" mapstructure:"maxIterations"`
}

// HTTPConfig contains HTTP server and client configuration for http-gateway
type HTTPConfig struct {
	Server HTTPServerConfig `json:"server" yaml:"server" mapstructure:"server"`
	Client HTTPClientConfig `json:"client" yaml:"client" mapstructure:"client"`
}

// HTTPServerConfig configures the inbound HTTP server
type HTTPServerConfig struct {
	Address             string        `json:"address" yaml:"address" mapstructure:"address"`
	ReadTimeout         time.Duration `json:"readTimeout" yaml:"readTimeout" mapstructure:"readTimeout"`
	WriteTimeout        time.Duration `json:"writeTimeout" yaml:"writeTimeout" mapstructure:"writeTimeout"`
	IdleTimeout         time.Duration `json:"idleTimeout" yaml:"idleTimeout" mapstructure:"idleTimeout"`
	MaxHeaderBytes      int           `json:"maxHeaderBytes" yaml:"maxHeaderBytes" mapstructure:"maxHeaderBytes"`
	ShutdownGracePeriod time.Duration `json:"shutdownGracePeriod" yaml:"shutdownGracePeriod" mapstructure:"shutdownGracePeriod"`
	InboundWorkerCount  int           `json:"inboundWorkerCount" yaml:"inboundWorkerCount" mapstructure:"inboundWorkerCount"`
	InboundQueueSize    int           `json:"inboundQueueSize" yaml:"inboundQueueSize" mapstructure:"inboundQueueSize"`
}

// HTTPClientConfig configures the outbound HTTP client
type HTTPClientConfig struct {
	Timeout             time.Duration `json:"timeout" yaml:"timeout" mapstructure:"timeout"`
	MaxIdleConns        int           `json:"maxIdleConns" yaml:"maxIdleConns" mapstructure:"maxIdleConns"`
	MaxIdleConnsPerHost int           `json:"maxIdleConnsPerHost" yaml:"maxIdleConnsPerHost" mapstructure:"maxIdleConnsPerHost"`
	IdleConnTimeout     time.Duration `json:"idleConnTimeout" yaml:"idleConnTimeout" mapstructure:"idleConnTimeout"`
	TLS                 HTTPClientTLS `json:"tls,omitempty" yaml:"tls,omitempty" mapstructure:"tls"`
}

// HTTPClientTLS configures TLS settings for the outbound HTTP client
type HTTPClientTLS struct {
	InsecureSkipVerify bool `json:"insecureSkipVerify" yaml:"insecureSkipVerify" mapstructure:"insecureSkipVerify"`
}

// NATSConfig contains NATS connection and JetStream configuration
type NATSConfig struct {
	URLs         []string `json:"urls" yaml:"urls" mapstructure:"urls"`
	Username     string   `json:"username" yaml:"username" mapstructure:"username"`
	Password     string   `json:"password" yaml:"password" mapstructure:"password"`
	Token        string   `json:"token" yaml:"token" mapstructure:"token"`
	NKeySeedFile string   `json:"nkeySeedFile" yaml:"nkeySeedFile" mapstructure:"nkeySeedFile"`
	CredsFile    string   `json:"credsFile" yaml:"credsFile" mapstructure:"credsFile"`

	TLS struct {
		Enable   bool   `json:"enable" yaml:"enable" mapstructure:"enable"`
		CertFile string `json:"certFile" yaml:"certFile" mapstructure:"certFile"`
		KeyFile  string `json:"keyFile" yaml:"keyFile" mapstructure:"keyFile"`
		CAFile   string `json:"caFile" yaml:"caFile" mapstructure:"caFile"`
		Insecure bool   `json:"insecure" yaml:"insecure" mapstructure:"insecure"`
	} `json:"tls" yaml:"tls" mapstructure:"tls"`

	Consumers  ConsumerConfig   `json:"consumers" yaml:"consumers" mapstructure:"consumers"`
	Connection ConnectionConfig `json:"connection" yaml:"connection" mapstructure:"connection"`
	Publish    PublishConfig    `json:"publish" yaml:"publish" mapstructure:"publish"`
}

// ConsumerConfig contains JetStream consumer configuration
type ConsumerConfig struct {
	ConsumerPrefix string        `json:"consumerPrefix" yaml:"consumerPrefix" mapstructure:"consumerPrefix"`
	WorkerCount    int           `json:"workerCount" yaml:"workerCount" mapstructure:"workerCount"`
	FetchBatchSize int           `json:"fetchBatchSize" yaml:"fetchBatchSize" mapstructure:"fetchBatchSize"`
	FetchTimeout   time.Duration `json:"fetchTimeout" yaml:"fetchTimeout" mapstructure:"fetchTimeout"`
	MaxAckPending  int           `json:"maxAckPending" yaml:"maxAckPending" mapstructure:"maxAckPending"`
	AckWaitTimeout time.Duration `json:"ackWaitTimeout" yaml:"ackWaitTimeout" mapstructure:"ackWaitTimeout"`
	MaxDeliver     int           `json:"maxDeliver" yaml:"maxDeliver" mapstructure:"maxDeliver"`
	DeliverPolicy  string        `json:"deliverPolicy" yaml:"deliverPolicy" mapstructure:"deliverPolicy"`
	ReplayPolicy   string        `json:"replayPolicy" yaml:"replayPolicy" mapstructure:"replayPolicy"`
}

// ConnectionConfig contains NATS connection settings
type ConnectionConfig struct {
	MaxReconnects int           `json:"maxReconnects" yaml:"maxReconnects" mapstructure:"maxReconnects"`
	ReconnectWait time.Duration `json:"reconnectWait" yaml:"reconnectWait" mapstructure:"reconnectWait"`
}

// PublishConfig contains NATS publish configuration
type PublishConfig struct {
	Mode           string        `json:"mode" yaml:"mode" mapstructure:"mode"`
	AckTimeout     time.Duration `json:"ackTimeout" yaml:"ackTimeout" mapstructure:"ackTimeout"`
	MaxRetries     int           `json:"maxRetries" yaml:"maxRetries" mapstructure:"maxRetries"`
	RetryBaseDelay time.Duration `json:"retryBaseDelay" yaml:"retryBaseDelay" mapstructure:"retryBaseDelay"`
}

// LogConfig contains logging configuration
type LogConfig struct {
	Level      string `json:"level" yaml:"level" mapstructure:"level"`
	Encoding   string `json:"encoding" yaml:"encoding" mapstructure:"encoding"`
	OutputPath string `json:"outputPath" yaml:"outputPath" mapstructure:"outputPath"`
}

// MetricsConfig contains metrics server configuration
type MetricsConfig struct {
	Enabled        bool   `json:"enabled" yaml:"enabled" mapstructure:"enabled"`
	Address        string `json:"address" yaml:"address" mapstructure:"address"`
	Path           string `json:"path" yaml:"path" mapstructure:"path"`
	UpdateInterval string `json:"updateInterval" yaml:"updateInterval" mapstructure:"updateInterval"`
	// Pprof mounts net/http/pprof under /debug/pprof/ on the metrics server.
	// Off by default: profiles expose internals and CPU/trace profiles are
	// costly to serve, so enable it only on a port you do not expose.
	Pprof bool `json:"pprof" yaml:"pprof" mapstructure:"pprof"`
}

// KVBucketConfig defines a KV bucket with an optional key filter pattern.
// In YAML, buckets can be specified as plain strings (all keys) or objects with a keyFilter.
type KVBucketConfig struct {
	Name      string `json:"name" yaml:"name" mapstructure:"name"`
	KeyFilter string `json:"keyFilter,omitempty" yaml:"keyFilter,omitempty" mapstructure:"keyFilter"`
}

// KVRulesConfig configures optional KV-based rule storage.
// When enabled, rules are loaded from a NATS KV bucket instead of YAML files,
// and a watcher hot-reloads on any change.
type KVRulesConfig struct {
	Enabled       bool   `json:"enabled" yaml:"enabled" mapstructure:"enabled"`
	Bucket        string `json:"bucket" yaml:"bucket" mapstructure:"bucket"`
	AutoProvision bool   `json:"autoProvision" yaml:"autoProvision" mapstructure:"autoProvision"`
}

// KVConfig contains Key-Value store configuration
type KVConfig struct {
	Enabled    bool             `json:"enabled" yaml:"enabled" mapstructure:"enabled"`
	Buckets    []KVBucketConfig `json:"buckets" yaml:"buckets" mapstructure:"buckets"`
	Rules      KVRulesConfig    `json:"rules" yaml:"rules" mapstructure:"rules"`
	LocalCache struct {
		Enabled bool `json:"enabled" yaml:"enabled" mapstructure:"enabled"`
	} `json:"localCache" yaml:"localCache" mapstructure:"localCache"`
}

// BucketNames returns just the bucket name strings for consumers that don't need the filter.
func (kv *KVConfig) BucketNames() []string {
	names := make([]string, len(kv.Buckets))
	for i, b := range kv.Buckets {
		names[i] = b.Name
	}
	return names
}

// SecurityConfig contains security-related configuration
type SecurityConfig struct {
	Verification VerificationConfig `json:"verification" yaml:"verification" mapstructure:"verification"`
}

// VerificationConfig contains signature verification settings
type VerificationConfig struct {
	Enabled         bool   `json:"enabled" yaml:"enabled" mapstructure:"enabled"`
	PublicKeyHeader string `json:"publicKeyHeader" yaml:"publicKeyHeader" mapstructure:"publicKeyHeader"`
	SignatureHeader string `json:"signatureHeader" yaml:"signatureHeader" mapstructure:"signatureHeader"`
}

// settingKeys lists the dotted key of every setting in t that one environment
// variable can hold: scalars, string lists, and kv.buckets, whose entries may
// be plain names (kvBucketDecodeHook). Any other list of objects has no such
// form and would come from the file only.
func settingKeys(t reflect.Type, prefix string) []string {
	var keys []string
	for i := range t.NumField() {
		field := t.Field(i)
		key := prefix + field.Tag.Get("mapstructure")
		switch {
		case field.Type.Kind() == reflect.Struct:
			keys = append(keys, settingKeys(field.Type, key+".")...)
		case field.Type.Kind() == reflect.Slice && field.Type.Elem().Kind() == reflect.Struct &&
			field.Type.Elem() != reflect.TypeFor[KVBucketConfig]():
		default:
			keys = append(keys, key)
		}
	}
	return keys
}

// Load reads the configuration file at path, if there is one, and layers RR_*
// environment variables over it.
func Load(path string) (*Config, error) {
	v := viper.New()

	// Set the config file path and type
	v.SetConfigFile(path)
	ext := filepath.Ext(path)
	v.SetConfigType(strings.TrimPrefix(ext, "."))

	// Configure environment variable handling
	v.SetEnvPrefix("RR") // e.g., RR_NATS_URLS
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_")) // Allows RR_HTTP_SERVER_ADDRESS

	// AutomaticEnv only resolves keys Viper already knows about, which are the
	// ones in the file: defaults here are applied to the struct (setDefaults),
	// not to Viper. Bind every setting so its RR_* variable always works.
	for _, key := range settingKeys(reflect.TypeFor[Config](), "") {
		_ = v.BindEnv(key) // errors only when called without a key
	}

	// The file is optional: defaults and RR_* variables can be all there is.
	if err := v.ReadInConfig(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config Config

	// Set defaults first
	setDefaults(&config)

	// Unmarshal the configuration into the struct. This merges all sources:
	// file, environment variables, and any bound flags.
	// Custom decode hook allows KV buckets as plain strings or objects.
	decodeHook := mapstructure.ComposeDecodeHookFunc(
		kvBucketDecodeHook(),
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
	)
	if err := v.Unmarshal(&config, viper.DecodeHook(decodeHook)); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	// Default empty KeyFilter to ">" (watch all keys)
	for i := range config.KV.Buckets {
		if config.KV.Buckets[i].KeyFilter == "" {
			config.KV.Buckets[i].KeyFilter = ">"
		}
	}

	// Default KV rules bucket name
	if config.KV.Rules.Enabled && config.KV.Rules.Bucket == "" {
		config.KV.Rules.Bucket = "rules"
	}

	// Apply defaults that depend on other config values (must run after unmarshal).

	// Sized from the configured workerCount, so this must run after unmarshal.
	setInFlightDefaults(&config.NATS.Consumers)

	// Default features.router to true when no features block is present (backward compat)
	if !v.IsSet("features.router") && !v.IsSet("features.gateway") && !v.IsSet("features.scheduler") {
		config.Features.Router = true
	}

	// Default HTTP server address only when gateway feature is enabled
	if config.Features.Gateway && config.HTTP.Server.Address == "" {
		config.HTTP.Server.Address = DefaultHTTPServerAddress
	}

	// Default the metrics endpoint only when metrics are enabled. This cannot
	// live in setDefaults: Enabled is still false there, so `metrics.enabled:
	// true` alone used to start with no update interval and fail.
	if config.Metrics.Enabled {
		if config.Metrics.Address == "" {
			config.Metrics.Address = DefaultMetricsAddress
		}
		if config.Metrics.Path == "" {
			config.Metrics.Path = DefaultMetricsPath
		}
		if config.Metrics.UpdateInterval == "" {
			config.Metrics.UpdateInterval = DefaultMetricsUpdateInterval
		}
	}

	// Default localCache to enabled when KV is enabled, unless explicitly set to false.
	if config.KV.Enabled && !v.IsSet("kv.localCache.enabled") {
		config.KV.LocalCache.Enabled = true
	}

	// Run final validation
	if err := validateConfig(&config); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return &config, nil
}

// setInFlightDefaults sizes fetchBatchSize and maxAckPending from workerCount
// when they are not set, so workerCount is the one knob for how many messages
// a subscription keeps in flight. The consumer asks the server for more once
// half its buffer is gone, so a buffer of 4× workers brings two messages per
// worker each round trip. (2× would be just enough at a distance, but measured
// a few percent slower on a local server.)
//
// One instance holds its buffer plus one message per worker unacked. The
// maxAckPending limit belongs to the consumer, though, and every instance on
// the durable shares it, so the default leaves room for DefaultInstanceHeadroom
// instances. Sized to exactly one, a second instance would only split the
// first one's slots, and the consumer would sit at its limit whenever there
// is a backlog, so hitting it would no longer signal a problem.
func setInFlightDefaults(c *ConsumerConfig) {
	if c.FetchBatchSize == 0 {
		c.FetchBatchSize = 4 * c.WorkerCount
	}
	if c.MaxAckPending == 0 {
		c.MaxAckPending = DefaultInstanceHeadroom * (c.FetchBatchSize + c.WorkerCount)
	}
}

// setDefaults applies default values to the configuration. fetchBatchSize and
// maxAckPending are left alone: they follow workerCount, which is only known
// after unmarshal (see setInFlightDefaults).
func setDefaults(cfg *Config) {
	// NATS defaults
	if len(cfg.NATS.URLs) == 0 {
		cfg.NATS.URLs = []string{DefaultNATSURL}
	}
	if cfg.NATS.Connection.MaxReconnects == 0 {
		cfg.NATS.Connection.MaxReconnects = -1
	}
	if cfg.NATS.Connection.ReconnectWait == 0 {
		cfg.NATS.Connection.ReconnectWait = DefaultReconnectWait
	}

	// Consumer defaults
	if cfg.NATS.Consumers.ConsumerPrefix == "" {
		cfg.NATS.Consumers.ConsumerPrefix = DefaultConsumerPrefix
	}
	if cfg.NATS.Consumers.WorkerCount == 0 {
		cfg.NATS.Consumers.WorkerCount = DefaultWorkerCount
	}
	if cfg.NATS.Consumers.FetchTimeout == 0 {
		cfg.NATS.Consumers.FetchTimeout = DefaultFetchTimeout
	}
	if cfg.NATS.Consumers.AckWaitTimeout == 0 {
		cfg.NATS.Consumers.AckWaitTimeout = DefaultAckWaitTimeout
	}
	if cfg.NATS.Consumers.MaxDeliver == 0 {
		cfg.NATS.Consumers.MaxDeliver = DefaultMaxDeliver
	}
	if cfg.NATS.Consumers.DeliverPolicy == "" {
		cfg.NATS.Consumers.DeliverPolicy = DefaultDeliverPolicy
	}
	if cfg.NATS.Consumers.ReplayPolicy == "" {
		cfg.NATS.Consumers.ReplayPolicy = DefaultReplayPolicy
	}

	// Publish defaults
	if cfg.NATS.Publish.Mode == "" {
		cfg.NATS.Publish.Mode = DefaultPublishMode
	}
	if cfg.NATS.Publish.AckTimeout == 0 {
		cfg.NATS.Publish.AckTimeout = DefaultPublishAckTimeout
	}
	if cfg.NATS.Publish.MaxRetries == 0 {
		cfg.NATS.Publish.MaxRetries = DefaultPublishMaxRetries
	}
	if cfg.NATS.Publish.RetryBaseDelay == 0 {
		cfg.NATS.Publish.RetryBaseDelay = DefaultRetryBaseDelay
	}

	// HTTP Server defaults (address is set post-unmarshal, conditional on features.gateway)
	if cfg.HTTP.Server.ReadTimeout == 0 {
		cfg.HTTP.Server.ReadTimeout = DefaultHTTPReadTimeout
	}
	if cfg.HTTP.Server.WriteTimeout == 0 {
		cfg.HTTP.Server.WriteTimeout = DefaultHTTPWriteTimeout
	}
	if cfg.HTTP.Server.IdleTimeout == 0 {
		cfg.HTTP.Server.IdleTimeout = DefaultHTTPIdleTimeout
	}
	if cfg.HTTP.Server.MaxHeaderBytes == 0 {
		cfg.HTTP.Server.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	if cfg.HTTP.Server.ShutdownGracePeriod == 0 {
		cfg.HTTP.Server.ShutdownGracePeriod = DefaultHTTPShutdownGracePeriod
	}

	// HTTP Client defaults
	if cfg.HTTP.Client.Timeout == 0 {
		cfg.HTTP.Client.Timeout = DefaultHTTPClientTimeout
	}
	if cfg.HTTP.Client.MaxIdleConns == 0 {
		cfg.HTTP.Client.MaxIdleConns = DefaultMaxIdleConns
	}
	if cfg.HTTP.Client.MaxIdleConnsPerHost == 0 {
		cfg.HTTP.Client.MaxIdleConnsPerHost = DefaultMaxIdleConnsPerHost
	}
	if cfg.HTTP.Client.IdleConnTimeout == 0 {
		cfg.HTTP.Client.IdleConnTimeout = DefaultHTTPIdleConnTimeout
	}
	if cfg.HTTP.Server.InboundWorkerCount == 0 {
		cfg.HTTP.Server.InboundWorkerCount = DefaultInboundWorkerCount
	}
	if cfg.HTTP.Server.InboundQueueSize == 0 {
		cfg.HTTP.Server.InboundQueueSize = DefaultInboundQueueSize
	}

	// Logging defaults
	if cfg.Logging.Level == "" {
		cfg.Logging.Level = DefaultLogLevel
	}
	if cfg.Logging.Encoding == "" {
		cfg.Logging.Encoding = DefaultLogEncoding
	}
	if cfg.Logging.OutputPath == "" {
		cfg.Logging.OutputPath = DefaultLogOutput
	}

	// Metrics defaults are applied after unmarshal, conditional on metrics.enabled

	// Security defaults
	if cfg.Security.Verification.PublicKeyHeader == "" {
		cfg.Security.Verification.PublicKeyHeader = DefaultPublicKeyHeader
	}
	if cfg.Security.Verification.SignatureHeader == "" {
		cfg.Security.Verification.SignatureHeader = DefaultSignatureHeader
	}

	// ForEach defaults
	if cfg.ForEach.MaxIterations == 0 {
		cfg.ForEach.MaxIterations = DefaultForEachMaxIterations
	}
}

// validateConfig validates the configuration
// codePattern is a Thing code: one NATS subject token, as the platform allows.
var codePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func validateConfig(cfg *Config) error {
	if cfg.Code != "" && !codePattern.MatchString(cfg.Code) {
		return fmt.Errorf("code %q must contain only letters, digits, dashes and underscores", cfg.Code)
	}

	// NATS validation
	if len(cfg.NATS.URLs) == 0 {
		return errors.New("at least one NATS URL must be specified")
	}

	// Authentication validation
	authCount := 0
	if cfg.NATS.Username != "" {
		authCount++
	}
	if cfg.NATS.Token != "" {
		authCount++
	}
	if cfg.NATS.NKeySeedFile != "" {
		authCount++
	}
	if cfg.NATS.CredsFile != "" {
		authCount++
	}
	if authCount > 1 {
		return errors.New("only one NATS authentication method should be specified")
	}

	// TLS validation
	if cfg.NATS.TLS.Enable {
		if cfg.NATS.TLS.CertFile != "" && cfg.NATS.TLS.KeyFile == "" {
			return errors.New("NATS TLS key file is required when a cert file is provided")
		}
		if cfg.NATS.TLS.KeyFile != "" && cfg.NATS.TLS.CertFile == "" {
			return errors.New("NATS TLS cert file is required when a key file is provided")
		}
	}

	if cfg.NATS.CredsFile != "" {
		if _, err := os.Stat(cfg.NATS.CredsFile); os.IsNotExist(err) {
			return fmt.Errorf("NATS creds file does not exist: %s", cfg.NATS.CredsFile)
		}
	}

	// Consumer validation with bounds checking
	if cfg.NATS.Consumers.WorkerCount < 1 {
		return errors.New("worker count must be at least 1")
	}
	if cfg.NATS.Consumers.WorkerCount > MaxWorkerCount {
		return fmt.Errorf("worker count too high (%d), maximum is %d", cfg.NATS.Consumers.WorkerCount, MaxWorkerCount)
	}
	if cfg.NATS.Consumers.FetchBatchSize < 1 {
		return errors.New("fetch batch size must be at least 1")
	}
	if cfg.NATS.Consumers.FetchBatchSize > MaxFetchBatchSize {
		return fmt.Errorf("fetch batch size too high (%d), maximum is %d", cfg.NATS.Consumers.FetchBatchSize, MaxFetchBatchSize)
	}
	if cfg.NATS.Consumers.FetchTimeout <= 0 {
		return errors.New("fetch timeout must be positive")
	}
	if cfg.NATS.Consumers.MaxAckPending < 1 {
		return errors.New("max ack pending must be at least 1")
	}
	if cfg.NATS.Consumers.MaxAckPending > MaxAckPending {
		return fmt.Errorf("max ack pending too high (%d), maximum is %d", cfg.NATS.Consumers.MaxAckPending, MaxAckPending)
	}
	if cfg.NATS.Consumers.MaxDeliver < 1 {
		return errors.New("max deliver must be at least 1")
	}

	validDeliverPolicies := map[string]bool{
		"all": true, "new": true, "last": true,
	}
	if !validDeliverPolicies[cfg.NATS.Consumers.DeliverPolicy] {
		return fmt.Errorf("invalid deliver policy: %s (use all, new or last)", cfg.NATS.Consumers.DeliverPolicy)
	}

	validReplayPolicies := map[string]bool{"instant": true, "original": true}
	if !validReplayPolicies[cfg.NATS.Consumers.ReplayPolicy] {
		return fmt.Errorf("invalid replay policy: %s", cfg.NATS.Consumers.ReplayPolicy)
	}

	// Publish validation
	if cfg.NATS.Publish.Mode != "jetstream" && cfg.NATS.Publish.Mode != "core" {
		return fmt.Errorf("publish mode must be 'jetstream' or 'core', got: %s", cfg.NATS.Publish.Mode)
	}

	validLogLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}
	if !validLogLevels[cfg.Logging.Level] {
		return fmt.Errorf("invalid log level: %s", cfg.Logging.Level)
	}

	// Metrics validation
	if cfg.Metrics.Enabled {
		if cfg.Metrics.UpdateInterval != "" {
			if _, err := time.ParseDuration(cfg.Metrics.UpdateInterval); err != nil {
				return fmt.Errorf("invalid metrics update interval %q: %w", cfg.Metrics.UpdateInterval, err)
			}
		}
	}

	// Validate at least one feature is enabled
	if !cfg.Features.Router && !cfg.Features.Gateway && !cfg.Features.Scheduler {
		return errors.New("at least one feature must be enabled (router, gateway, or scheduler)")
	}

	// HTTP server validation (only when gateway feature is enabled)
	if cfg.Features.Gateway {
		if cfg.HTTP.Server.Address == "" {
			return errors.New("HTTP server address is required when gateway feature is enabled")
		}
		if cfg.HTTP.Server.ReadTimeout < 0 {
			return errors.New("HTTP server read timeout cannot be negative")
		}
		if cfg.HTTP.Server.WriteTimeout < 0 {
			return errors.New("HTTP server write timeout cannot be negative")
		}
		if cfg.HTTP.Server.InboundWorkerCount < 1 {
			return errors.New("inbound worker count must be at least 1")
		}
		if cfg.HTTP.Server.InboundWorkerCount > MaxWorkerCount {
			return fmt.Errorf("inbound worker count too high (%d), maximum is %d", cfg.HTTP.Server.InboundWorkerCount, MaxWorkerCount)
		}
		if cfg.HTTP.Server.InboundQueueSize < 1 {
			return errors.New("inbound queue size must be at least 1")
		}
		if cfg.HTTP.Server.InboundQueueSize > MaxInboundQueueSize {
			return fmt.Errorf("inbound queue size too high (%d), maximum is %d", cfg.HTTP.Server.InboundQueueSize, MaxInboundQueueSize)
		}
		if cfg.HTTP.Client.Timeout < 0 {
			return errors.New("HTTP client timeout cannot be negative")
		}
		if cfg.HTTP.Client.MaxIdleConns < 0 {
			return errors.New("HTTP client max idle connections cannot be negative")
		}
		if cfg.HTTP.Client.MaxIdleConnsPerHost < 0 {
			return errors.New("HTTP client max idle connections per host cannot be negative")
		}
	}

	// KV bucket validation
	if cfg.KV.Enabled {
		seen := make(map[string]bool, len(cfg.KV.Buckets))
		for _, bucket := range cfg.KV.Buckets {
			if bucket.Name == "" {
				return errors.New("KV bucket name cannot be empty")
			}
			if seen[bucket.Name] {
				return fmt.Errorf("duplicate KV bucket name: %q", bucket.Name)
			}
			seen[bucket.Name] = true
		}
	}

	// KV rules validation
	if cfg.KV.Rules.Enabled {
		if cfg.KV.Rules.Bucket == "" {
			return errors.New("KV rules bucket name cannot be empty when KV rules are enabled")
		}
	}

	// ForEach validation
	if cfg.ForEach.MaxIterations < 0 {
		return errors.New("forEach maxIterations cannot be negative (use 0 for unlimited)")
	}
	if cfg.ForEach.MaxIterations > MaxForEachIterations {
		return fmt.Errorf("forEach maxIterations too high (%d), maximum is %d", cfg.ForEach.MaxIterations, MaxForEachIterations)
	}

	return nil
}

// kvBucketDecodeHook returns a mapstructure decode hook that allows KV buckets
// to be specified as plain strings (converted to KVBucketConfig with default filter)
// or as objects with name and optional keyFilter. A single string for the whole
// list is RR_KV_BUCKETS: comma-separated names. Splitting it here is needed
// because StringToSliceHookFunc only splits into a []string.
func kvBucketDecodeHook() mapstructure.DecodeHookFuncType {
	return func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if to == reflect.TypeFor[[]KVBucketConfig]() && from.Kind() == reflect.String {
			names := strings.Split(data.(string), ",")
			for i := range names {
				names[i] = strings.TrimSpace(names[i])
			}
			return names, nil
		}
		if to != reflect.TypeOf(KVBucketConfig{}) {
			return data, nil
		}
		if from.Kind() == reflect.String {
			return map[string]any{
				"name":      data,
				"keyFilter": ">",
			}, nil
		}
		return data, nil
	}
}
