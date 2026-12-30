// Package natsconnect makes a process's first connection to NATS, waiting for a
// server that is not up yet. It is shared by rule-router and nats-auth-manager
// so both start the same way.
package natsconnect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/nats-io/nats.go"
	"rule-router/internal/logger"
)

const (
	// The first connect to a server that cannot be reached is retried until it
	// answers: exiting would only leave the restart to a supervisor, and some
	// (Nex) give up after a few. The wait doubles from retryWait up to maxWait.
	retryWait = 2 * time.Second
	maxWait   = 15 * time.Second

	// maxRefusals bounds the other failures (rejected or unreadable
	// credentials, TLS), which waiting rarely fixes, so that a misconfiguration
	// still ends in an error. They are retried a few times, retryWait apart,
	// because a server that is still starting or a credential that is being
	// rotated can cause them too.
	maxRefusals = 10
)

// Connect connects to urls (comma-separated), waiting as long as no server can
// be reached. startCtx ends that wait; it does not affect the connection once
// this returns. The caller must trap the shutdown signals and end startCtx on
// one, or the process cannot be stopped cleanly while it waits.
func Connect(startCtx context.Context, log *logger.Logger, urls string, opts ...nats.Option) (*nats.Conn, error) {
	return connectWithRetry(startCtx, log, func() (*nats.Conn, error) {
		return nats.Connect(urls, opts...)
	})
}

// connectWithRetry calls connect until it succeeds, startCtx ends, or it has
// failed maxRefusals times for a reason other than an unreachable server.
func connectWithRetry(startCtx context.Context, log *logger.Logger, connect func() (*nats.Conn, error)) (*nats.Conn, error) {
	refusals := 0
	unreachableWait := retryWait
	for attempt := 1; ; attempt++ {
		if err := startCtx.Err(); err != nil {
			return nil, fmt.Errorf("stopped before NATS was reachable: %w", err)
		}
		nc, err := connect()
		if err == nil {
			return nc, nil
		}

		wait := retryWait
		if isUnreachable(err) {
			wait = unreachableWait
			unreachableWait = min(2*unreachableWait, maxWait)
			log.Warn("NATS is not reachable, waiting for it",
				"attempt", attempt,
				"retryWait", wait,
				"error", err)
		} else {
			refusals++
			if refusals >= maxRefusals {
				return nil, fmt.Errorf("NATS connect failed %d times: %w", refusals, err)
			}
			log.Warn("NATS connect failed, retrying",
				"failures", refusals,
				"maxFailures", maxRefusals,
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
