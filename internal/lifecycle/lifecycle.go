package lifecycle

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"rule-router/internal/logger"
)

// runStopTimeout bounds how long shutdown waits for Application.Run to return
// after its context is cancelled, before closing shared resources anyway. Sized
// above the slowest feature stop (gocron's job drain, HTTP server shutdown) so
// a healthy app always unwinds cleanly, while a wedged one still exits.
const runStopTimeout = 30 * time.Second

// RunWithReload runs an application with automatic reload support on SIGHUP.
// It handles the complete lifecycle including:
// - Initial startup
// - Signal handling (SIGTERM, SIGINT, SIGHUP)
// - Graceful shutdown on SIGTERM/SIGINT
// - Reload on SIGHUP
// - Error propagation
//
// The createApp function is called on initial startup and each reload to
// create a fresh application instance. If createApp returns an error on initial
// startup, the process exits. Its context ends when a shutdown signal arrives
// before it has returned; it must then return promptly.
//
// The validate function, if non-nil, is called on each SIGHUP *before* the
// running application is torn down. If it returns an error, the reload is
// aborted and the current application keeps serving — a bad rule edit can no
// longer take down a running process. This mirrors the fail-safe, keep-last-good
// behavior the KV rule watcher already provides. Pass nil to disable pre-checks.
//
// Example usage:
//
//	createApp := func(ctx context.Context) (Application, error) {
//	    return app.NewRouterApp(ctx, cfg, rulesPath)
//	}
//	err := lifecycle.RunWithReload(createApp, validate, logger)
func RunWithReload(
	createApp func(context.Context) (Application, error),
	validate func() error,
	log *logger.Logger,
) error {
	log = log.With("component", "lifecycle")
	reloadCount := 0

	for {
		// Log reload attempt (skip for initial startup)
		if reloadCount > 0 {
			log.Info("initiating application reload",
				"reloadCount", reloadCount)
		}

		// Create signal channels for shutdown and reload. Armed before createApp
		// so a signal during a slow startup isn't handled by the default (fatal)
		// disposition.
		shutdownSig := make(chan os.Signal, 1)
		reloadSig := make(chan os.Signal, 1)

		signal.Notify(shutdownSig, os.Interrupt, syscall.SIGTERM)
		signal.Notify(reloadSig, syscall.SIGHUP)

		// Create application instance
		startTime := time.Now()
		application, stopped, err := startApp(createApp, shutdownSig)
		if stopped && err != nil {
			log.Info("shutdown signal received during startup - exiting", "startup", err)
			signal.Stop(shutdownSig)
			signal.Stop(reloadSig)
			return nil
		}
		if err != nil {
			// Cleanup signal handlers before returning
			signal.Stop(shutdownSig)
			signal.Stop(reloadSig)
			close(shutdownSig)
			close(reloadSig)

			if reloadCount > 0 {
				log.Error("FATAL: failed to reload application",
					"reloadCount", reloadCount,
					"error", err)
				log.Info("process will exit - fix the error and restart")
			}
			return fmt.Errorf("failed to create application: %w", err)
		}

		if reloadCount > 0 {
			duration := time.Since(startTime)
			log.Info("application reload completed successfully",
				"reloadCount", reloadCount,
				"duration", duration)
		}

		// Run application in goroutine so we can handle signals
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- application.Run(ctx)
		}()

		// Wait for a signal or application error. The inner loop keeps the current
		// application running across SIGHUPs whose new rules fail validation, so a
		// rejected reload never tears anything down.
		var shouldReload bool
		var runErr error
		var runReturned bool

	waitLoop:
		for {
			select {
			case sig := <-shutdownSig:
				log.Info("shutdown signal received - initiating graceful shutdown",
					"signal", sig)
				shouldReload = false
				break waitLoop

			case <-reloadSig:
				log.Info("SIGHUP received - validating new rules before reload")
				if validate != nil {
					if err := validate(); err != nil {
						log.Error("reload aborted: new rules failed validation; keeping current rules",
							"error", err)
						continue // stay on the current application
					}
				}
				log.Info("new rules validated - draining in-flight messages and reloading")
				shouldReload = true
				reloadCount++
				break waitLoop

			case runErr = <-errCh:
				log.Error("application stopped with error",
					"error", runErr,
					"reloadCount", reloadCount)
				shouldReload = false
				runReturned = true
				break waitLoop
			}
		}

		// Cancel context to stop application
		cancel()

		// Wait for Run to unwind before closing anything. Run owns the orderly
		// stop of each feature (cron jobs finishing their publishes, HTTP servers
		// draining); Close tears down the shared resources those stops depend on,
		// starting with the NATS connection. Closing first leaves in-flight work
		// publishing into a connection that is already draining.
		if !runReturned {
			select {
			case stopErr := <-errCh:
				// Deliberately not promoted to runErr: this is the unwind of an
				// already-decided shutdown or reload, not the reason for it.
				if stopErr != nil {
					log.Error("application run loop returned an error while stopping", "error", stopErr)
				}
			case <-time.After(runStopTimeout):
				log.Warn("timeout waiting for application run loop to stop; closing anyway",
					"timeout", runStopTimeout)
			}
		}

		// Stop listening for signals and cleanup channels
		signal.Stop(shutdownSig)
		signal.Stop(reloadSig)
		close(shutdownSig)
		close(reloadSig)

		// Gracefully close application
		log.Info("closing application")
		closeStart := time.Now()
		if closeErr := application.Close(); closeErr != nil {
			log.Error("error during application close",
				"error", closeErr,
				"duration", time.Since(closeStart))
			// Continue anyway - we're shutting down or reloading
		} else {
			log.Info("application closed successfully",
				"duration", time.Since(closeStart))
		}

		// Exit or reload
		if !shouldReload {
			log.Info("shutdown complete")
			return runErr
		}

		log.Info("reloading rules and re-establishing connections")
		// Loop continues to reload
	}
}

// startApp runs createApp, ending its context if a shutdown signal arrives
// first: startup can wait for NATS without limit, and nothing else reads the
// signal until it is over. stopped reports that a signal arrived. If the
// application was created all the same, the signal goes back on the channel, so
// the caller shuts it down the ordinary way.
func startApp(createApp func(context.Context) (Application, error), shutdownSig chan os.Signal) (application Application, stopped bool, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		application, err = createApp(ctx)
	}()

	select {
	case <-done:
		return application, false, err
	case sig := <-shutdownSig:
		cancel()
		<-done
		if err == nil {
			select {
			case shutdownSig <- sig:
			default: // a second signal is already waiting
			}
		}
		return application, true, err
	}
}
