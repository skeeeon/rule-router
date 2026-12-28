// Package rulebucket creates the KV bucket that holds the rules, for the router
// and for rule-cli.
package rulebucket

import (
	"context"
	"errors"

	"github.com/nats-io/nats.go/jetstream"
)

const (
	// maxBytesRequired is the server's error code when the account refuses a
	// bucket without a maximum size. Synadia Cloud accounts do.
	maxBytesRequired jetstream.ErrorCode = 10113

	maxBytes = 64 << 20
)

// Create makes the bucket. It gets a maximum size only when the account asks for
// one: a bucket that reaches its size refuses writes.
func Create(ctx context.Context, js jetstream.JetStream, bucket string) (jetstream.KeyValue, error) {
	cfg := jetstream.KeyValueConfig{Bucket: bucket}
	kv, err := js.CreateKeyValue(ctx, cfg)
	var apiErr *jetstream.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode == maxBytesRequired {
		cfg.MaxBytes = maxBytes
		return js.CreateKeyValue(ctx, cfg)
	}
	return kv, err
}
