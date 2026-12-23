package broker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"rule-router/config"
	"rule-router/internal/httpclient"
	"rule-router/internal/logger"
	"rule-router/internal/rule"
)

// TestIsPermanent pins that the classification survives the wrapping an action
// error picks up on its way out of executeAction, so a 4xx terminates the
// message instead of NAKing it.
func TestIsPermanent(t *testing.T) {
	wrap := func(err error) error {
		return fmt.Errorf("failed to execute HTTP action: %w",
			fmt.Errorf("HTTP request failed after 1 attempts: %w", err))
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"404", wrap(&httpclient.StatusError{StatusCode: 404}), true},
		{"429", wrap(&httpclient.StatusError{StatusCode: 429}), false},
		{"503", wrap(&httpclient.StatusError{StatusCode: 503}), false},
		{"transport", wrap(errors.New("connection refused")), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPermanent(tt.err); got != tt.want {
				t.Errorf("isPermanent() = %v, want %v", got, tt.want)
			}
		})
	}
}

// fakeConsumer counts the iterators opened on it.
type fakeConsumer struct {
	jetstream.Consumer
	opened int
}

func (c *fakeConsumer) Messages(...jetstream.PullMessagesOpt) (jetstream.MessagesContext, error) {
	c.opened++
	return &fakeIterator{done: make(chan struct{})}, nil
}

// fakeIterator has no messages: Next blocks until the iterator is drained.
type fakeIterator struct {
	jetstream.MessagesContext
	done chan struct{}
}

func (i *fakeIterator) Next(...jetstream.NextOpt) (jetstream.Msg, error) {
	<-i.done
	return nil, jetstream.ErrMsgIteratorClosed
}

func (i *fakeIterator) Drain() { close(i.done) }

// TestStart_SkipsRunningSubscriptions pins that Start leaves alone what
// AddAndStartSubscription already started. Rules in the KV bucket at startup
// used to get a second iterator, and the first could never be stopped.
func TestStart_SkipsRunningSubscriptions(t *testing.T) {
	sm := NewSubscriptionManager(nil, nil, rule.NewProcessor(logger.NewNop()), logger.NewNop(), nil,
		&config.ConsumerConfig{}, &config.PublishConfig{})
	consumer := &fakeConsumer{}
	sub := &Subscription{Subject: "a", Consumer: consumer, Workers: 2}
	sm.subscriptions["a"] = sub

	if err := sm.startSubscription(context.Background(), sub); err != nil {
		t.Fatal(err)
	}
	if err := sm.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if consumer.opened != 1 {
		t.Errorf("opened %d iterators, want 1", consumer.opened)
	}

	removed := make(chan struct{})
	go func() { sm.RemoveSubscription("a"); close(removed) }()
	select {
	case <-removed:
	case <-time.After(5 * time.Second):
		t.Fatal("RemoveSubscription left a worker running")
	}
}
