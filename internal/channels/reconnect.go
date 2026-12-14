package channels

import (
	"context"
	"errors"
	"math"
	"runtime/debug"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ErrConnectorConfig stops retries until the user reloads the configuration.
var ErrConnectorConfig = errors.New("connector configuration rejected")

// ErrConnectorDependency backs off while a shared dependency is unavailable.
var ErrConnectorDependency = errors.New("connector coordination unavailable")

// Recover on the goroutine that calls the connector. Never include the panic
// value in logs or returned errors, as it can contain customer credentials.
func recoverConnectorPanic(err *error) {
	if recover() != nil {
		logger.WithFields("stack", string(debug.Stack())).Error("channels: isolated connector panic")
		*err = errors.New("connector panicked")
	}
}

// ReconnectingConnector wraps a Connector with automatic reconnection
// using exponential backoff.
type ReconnectingConnector struct {
	inner   Connector
	factory func() (Connector, error) // re-creates the connector on reconnect
	config  ReconnectConfig

	// mu guards inner and status: Start swaps inner on reconnect while Stop
	// (e.g. the tenant-pause sweep) and Send run on other goroutines.
	mu     sync.RWMutex
	status ConnectorStatus
}

func (rc *ReconnectingConnector) setStatus(status ConnectorStatus) {
	rc.mu.Lock()
	rc.status = status
	rc.mu.Unlock()
}

func (rc *ReconnectingConnector) current() Connector {
	rc.mu.RLock()
	defer rc.mu.RUnlock()
	return rc.inner
}

// ReconnectConfig configures reconnection behavior.
type ReconnectConfig struct {
	InitialDelay time.Duration // Default: 1s
	MaxDelay     time.Duration // Default: 5m
	MaxRetries   int           // 0 = unlimited
	Multiplier   float64       // Default: 2.0
}

// DefaultReconnectConfig returns sensible defaults.
func DefaultReconnectConfig() ReconnectConfig {
	return ReconnectConfig{
		InitialDelay: 1 * time.Second,
		MaxDelay:     5 * time.Minute,
		MaxRetries:   5, // quarantine rapid failures until the configuration changes
		Multiplier:   2.0,
	}
}

// NewReconnectingConnector wraps a connector with auto-reconnect.
func NewReconnectingConnector(inner Connector, factory func() (Connector, error), config ReconnectConfig) *ReconnectingConnector {
	if config.InitialDelay <= 0 {
		config.InitialDelay = 1 * time.Second
	}
	if config.MaxDelay <= 0 {
		config.MaxDelay = 5 * time.Minute
	}
	if config.Multiplier <= 0 {
		config.Multiplier = 2.0
	}

	return &ReconnectingConnector{
		inner:   inner,
		factory: factory,
		config:  config,
		status:  StatusDisconnected,
	}
}

// minStableDuration is the minimum time Start must run before we consider
// the connection to have been successfully established. If Start returns
// faster than this, we treat it as an immediate failure and apply backoff.
const minStableDuration = 30 * time.Second

func (rc *ReconnectingConnector) Start(ctx context.Context) (err error) {
	// A panic during Start or recreation is terminal for this connector.
	// Retrying the same code could leak workers from a partial startup.
	defer func() {
		if err != nil && ctx.Err() == nil {
			rc.setStatus(StatusError)
		}
	}()
	defer recoverConnectorPanic(&err)
	attempt := 0
	delay := rc.config.InitialDelay

	for {
		rc.setStatus(StatusConnecting)

		startedAt := time.Now()
		err := rc.current().Start(ctx)
		uptime := time.Since(startedAt)

		// Check if context was cancelled (graceful shutdown)
		if ctx.Err() != nil {
			rc.setStatus(StatusDisconnected)
			return ctx.Err()
		}

		// Connection dropped
		rc.setStatus(StatusError)
		if errors.Is(err, ErrConnectorConfig) {
			return err
		}

		// If the connection was stable (ran for a meaningful duration),
		// reset backoff — this was a real disconnect, not a startup failure.
		if uptime >= minStableDuration {
			attempt = 0
			delay = rc.config.InitialDelay
		}

		if !errors.Is(err, ErrConnectorDependency) {
			attempt++
		}

		if rc.config.MaxRetries > 0 && attempt >= rc.config.MaxRetries {
			logger.WithFields("attempts", attempt, "error", err).
				Error("channels: max reconnect attempts reached, giving up")
			if err == nil {
				return errors.New("connector exited repeatedly")
			}
			return err
		}

		logger.WithFields("attempt", attempt, "delay_s", delay.Seconds(), "uptime_s", uptime.Seconds(), "error", err).
			Warn("channels: connector disconnected, reconnecting")

		// Wait with exponential backoff
		select {
		case <-ctx.Done():
			rc.setStatus(StatusDisconnected)
			return ctx.Err()
		case <-time.After(delay):
		}

		// Exponential backoff for next attempt
		delay = time.Duration(float64(delay) * rc.config.Multiplier)
		if delay > rc.config.MaxDelay {
			delay = rc.config.MaxDelay
		}

		// Try to re-create the connector
		if rc.factory != nil {
			newConn, err := rc.factory()
			if err != nil {
				logger.WithError(err).Warn("channels: failed to recreate connector")
				continue
			}
			rc.mu.Lock()
			rc.inner = newConn
			rc.mu.Unlock()
		}
	}
}

func (rc *ReconnectingConnector) Stop(ctx context.Context) (err error) {
	defer recoverConnectorPanic(&err)
	rc.setStatus(StatusDisconnected)
	return rc.current().Stop(ctx)
}

func (rc *ReconnectingConnector) Send(ctx context.Context, channelRef string, threadRef string, msg OutboundMessage) (string, error) {
	return rc.current().Send(ctx, channelRef, threadRef, msg)
}

func (rc *ReconnectingConnector) SendTyping(ctx context.Context, channelRef string) error {
	return rc.current().SendTyping(ctx, channelRef)
}

func (rc *ReconnectingConnector) EditMessage(ctx context.Context, channelRef string, messageRef string, msg OutboundMessage) error {
	return rc.current().EditMessage(ctx, channelRef, messageRef, msg)
}

func (rc *ReconnectingConnector) Status() ConnectorStatus {
	rc.mu.RLock()
	status, inner := rc.status, rc.inner
	rc.mu.RUnlock()
	if status == StatusError {
		return StatusError
	}
	return inner.Status()
}

func (rc *ReconnectingConnector) Platform() Platform {
	return rc.current().Platform()
}

// backoffDelay calculates the backoff delay for a given attempt.
func backoffDelay(attempt int, initial, max time.Duration, multiplier float64) time.Duration {
	delay := time.Duration(float64(initial) * math.Pow(multiplier, float64(attempt)))
	if delay > max {
		delay = max
	}
	return delay
}
