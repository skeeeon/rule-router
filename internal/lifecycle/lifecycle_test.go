package lifecycle

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

type fakeApp struct{}

func (fakeApp) Run(context.Context) error { return nil }
func (fakeApp) Close() error              { return nil }

// A signal during startup must end it: createApp may be waiting for NATS, and
// the signal is otherwise read only once startup is over.
func TestStartApp_SignalEndsStartup(t *testing.T) {
	sigs := make(chan os.Signal, 1)
	sigs <- os.Interrupt

	result := make(chan error, 1)
	go func() {
		_, stopped, err := startApp(func(ctx context.Context) (Application, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}, sigs)
		if !stopped {
			t.Error("stopped = false, want true")
		}
		result <- err
	}()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a signal did not end startup")
	}
}

// An application that was created despite the signal still has to be shut down,
// so the signal must reach the main loop.
func TestStartApp_SignalKeptWhenAppWasCreated(t *testing.T) {
	sigs := make(chan os.Signal, 1)
	sigs <- os.Interrupt
	app, stopped, err := startApp(func(ctx context.Context) (Application, error) {
		<-ctx.Done()
		return fakeApp{}, nil
	}, sigs)
	if app == nil || !stopped || err != nil {
		t.Fatalf("startApp() = %v, %v, %v; want an app, true, nil", app, stopped, err)
	}
	if len(sigs) != 1 {
		t.Error("the signal was lost")
	}
}

func TestStartApp_NoSignal(t *testing.T) {
	want := errors.New("bad config")
	_, stopped, err := startApp(func(context.Context) (Application, error) { return nil, want }, make(chan os.Signal, 1))
	if stopped || !errors.Is(err, want) {
		t.Errorf("startApp() = %v, %v; want false, %v", stopped, err, want)
	}
}
