package rule

import (
	"fmt"
	"sync"
	"time"
)

// sweepInterval bounds how often Claim walks the state map to evict expired
// entries. Eviction is opportunistic (piggybacked on Claim) rather than run on
// a background goroutine, since the Processor — and this ThrottleManager — is
// recreated on reload and a goroutine would need separate lifecycle management.
const sweepInterval = 5 * time.Minute

// ThrottleManager provides per-rule throttle state with fire-first semantics.
// The first message for a given key is allowed through immediately;
// subsequent messages within the window are suppressed.
// Thread-safe via a single mutex. State resets naturally on reload
// since Processor (and its ThrottleManager) is recreated.
//
// Each entry stores the moment its suppression window expires. High-cardinality
// keys (e.g. templated by order/device ID) would otherwise accumulate forever,
// so Claim periodically sweeps and drops expired entries.
type ThrottleManager struct {
	mu        sync.Mutex
	windows   map[string]*throttleWindow
	lastSweep time.Time
}

// throttleWindow is one open suppression window. Held by pointer so a release
// can tell the window it opened from a later one under the same key.
type throttleWindow struct {
	expires time.Time
}

// NewThrottleManager creates a new ThrottleManager.
func NewThrottleManager() *ThrottleManager {
	return &ThrottleManager{
		windows:   make(map[string]*throttleWindow),
		lastSweep: time.Now(),
	}
}

// Claim opens a window for key, or reports false if one is already open.
//
// The caller must call release if what the window was opened for then fails. A
// window that stayed open would suppress the failed message's own redelivery,
// and every later message until it expired, so nothing would get through at
// all. Calling release more than once, or after the window expired, is harmless.
func (tm *ThrottleManager) Claim(key string, window time.Duration) (release func(), ok bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	now := time.Now()
	tm.sweepExpired(now)

	if w, open := tm.windows[key]; open && now.Before(w.expires) {
		return nil, false
	}
	w := &throttleWindow{expires: now.Add(window)}
	tm.windows[key] = w

	return func() {
		tm.mu.Lock()
		defer tm.mu.Unlock()
		if tm.windows[key] == w {
			delete(tm.windows, key)
		}
	}, true
}

// sweepExpired drops entries whose suppression window has elapsed. It runs at
// most once per sweepInterval and assumes the caller holds tm.mu.
func (tm *ThrottleManager) sweepExpired(now time.Time) {
	if now.Sub(tm.lastSweep) < sweepInterval {
		return
	}
	for k, w := range tm.windows {
		if !now.Before(w.expires) {
			delete(tm.windows, k)
		}
	}
	tm.lastSweep = now
}

// ThrottleKey builds the composite key for throttle lookups.
// Format: "{phase}:{ruleIndex}:{resolvedKey}"
func ThrottleKey(phase string, ruleIndex int, resolvedKey string) string {
	return fmt.Sprintf("%s:%d:%s", phase, ruleIndex, resolvedKey)
}
