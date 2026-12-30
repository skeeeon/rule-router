package broker

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nats-io/nats.go"
	"rule-router/internal/logger"
)

func TestIsUnreachable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"connection refused", nats.ErrNoServers, true},
		{"timeout", nats.ErrTimeout, true},
		{"dial", &net.OpError{Op: "dial", Err: errors.New("refused")}, true},
		{"name does not resolve", &net.OpError{Op: "dial", Err: &net.DNSError{Name: "nats"}}, true},
		{"reset while reading", fmt.Errorf("wrapped: %w", &net.OpError{Op: "read", Err: errors.New("reset")}), true},
		{"closed during the handshake", io.EOF, true},
		{"rejected credentials", nats.ErrAuthorization, false},
		{"revoked credentials", nats.ErrAuthRevoked, false},
		{"missing creds file", &fs.PathError{Op: "open", Path: "x.creds", Err: fs.ErrNotExist}, false},
		{"TLS alert from the server", &net.OpError{Op: "remote error", Err: tls.AlertError(42)}, false},
		{"TLS required", nats.ErrSecureConnWanted, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isUnreachable(tt.err); got != tt.want {
				t.Errorf("isUnreachable(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// synctest's fake clock makes hours of waiting instant.
func TestConnectWithRetry(t *testing.T) {
	b := &NATSBroker{logger: logger.NewNop()}

	t.Run("waits hours for an unreachable server", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			start, conn := time.Now(), &nats.Conn{}
			attempts := 0
			nc, err := b.connectWithRetry(t.Context(), func() (*nats.Conn, error) {
				attempts++
				if time.Since(start) < 3*time.Hour {
					return nil, nats.ErrNoServers
				}
				return conn, nil
			})
			if err != nil || nc != conn {
				t.Fatalf("connectWithRetry() = %v, %v", nc, err)
			}
			if late := time.Since(start) - 3*time.Hour; late > initialConnectMaxWait {
				t.Errorf("connected %v after the server came up", late)
			}
			if limit := int(3*time.Hour/initialConnectMaxWait) + 10; attempts > limit {
				t.Errorf("%d attempts, want at most %d: the wait does not grow", attempts, limit)
			}
		})
	})

	t.Run("gives up on refusals, however long it waited before", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			_, err := b.connectWithRetry(t.Context(), func() (*nats.Conn, error) {
				attempts++
				if attempts <= 50 {
					return nil, nats.ErrNoServers
				}
				return nil, nats.ErrAuthorization
			})
			if !errors.Is(err, nats.ErrAuthorization) || attempts != 50+initialConnectMaxRefusals {
				t.Errorf("err = %v after %d attempts", err, attempts)
			}
		})
	})

	t.Run("stops at once when startup is cancelled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(time.Hour, cancel)
			start := time.Now()
			_, err := b.connectWithRetry(ctx, func() (*nats.Conn, error) { return nil, nats.ErrNoServers })
			if !errors.Is(err, context.Canceled) || time.Since(start) != time.Hour {
				t.Errorf("err = %v after %v", err, time.Since(start))
			}
		})
	})
}
