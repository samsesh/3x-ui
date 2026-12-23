package amneziawgnet

import (
	"io"
	"sync"
	"time"
)

// speedLimiter is the process-wide registry shared by every embedded inbound:
// one bucket per client email and direction.
var speedLimiter = NewSpeedLimiter()

// SpeedLimiter keeps one shared token bucket per client email and direction,
// so a client's limit holds across TCP and UDP relays and across inbounds
// instead of being multiplied by the number of connections.
//
// Limits are configuration, not secrets: Set replaces a client's limits and a
// zero kbps means unlimited. Entries are kept after a client is removed from
// every inbound; the map is bounded by the number of client emails the panel
// has served, and a reused email gets its new limits on the next Set.
type SpeedLimiter struct {
	mu      sync.Mutex
	limits  map[string]speedLimit
	buckets map[string]*tokenBucket
	now     func() time.Time
}

type speedLimit struct{ up, down int } // kbps

// NewSpeedLimiter returns an empty limiter using the wall clock.
func NewSpeedLimiter() *SpeedLimiter {
	return &SpeedLimiter{
		limits:  map[string]speedLimit{},
		buckets: map[string]*tokenBucket{},
		now:     time.Now,
	}
}

// Set records a client's limits in kbps (0 = unlimited) and updates the live
// buckets, so a change applies to open connections too.
func (l *SpeedLimiter) Set(email string, upKbps, downKbps int) {
	if email == "" {
		return
	}
	if upKbps < 0 {
		upKbps = 0
	}
	if downKbps < 0 {
		downKbps = 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits[email] = speedLimit{up: upKbps, down: downKbps}
	for key, kbps := range map[string]int{email + "\x00up": upKbps, email + "\x00down": downKbps} {
		if b, ok := l.buckets[key]; ok {
			b.setKbps(kbps)
		}
	}
}

// up returns the upload bucket for email, or nil when it is unlimited.
func (l *SpeedLimiter) up(email string) *tokenBucket { return l.bucket(email, true) }

// down returns the download bucket for email, or nil when it is unlimited.
func (l *SpeedLimiter) down(email string) *tokenBucket { return l.bucket(email, false) }

func (l *SpeedLimiter) bucket(email string, up bool) *tokenBucket {
	if email == "" {
		return nil
	}
	key := email + "\x00down"
	if up {
		key = email + "\x00up"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	limit := l.limits[email]
	kbps := limit.down
	if up {
		kbps = limit.up
	}
	if kbps <= 0 {
		return nil
	}
	b, ok := l.buckets[key]
	if !ok {
		b = newTokenBucket(kbps, l.now)
		l.buckets[key] = b
	}
	return b
}

// tokenBucket is a byte token bucket: reserve takes the wait a caller must
// sleep before sending n bytes at the configured rate. The bucket is shared
// by every connection of one client and direction, so reserves from
// concurrent goroutines add up instead of each getting the full rate.
type tokenBucket struct {
	mu     sync.Mutex
	kbps   int
	tokens float64 // bytes, may go negative while callers are waiting
	last   time.Time
	now    func() time.Time
	sleep  func(time.Duration)
}

func newTokenBucket(kbps int, now func() time.Time) *tokenBucket {
	return &tokenBucket{kbps: kbps, now: now, sleep: time.Sleep}
}

func (b *tokenBucket) setKbps(kbps int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.kbps = kbps
}

// wait blocks until n bytes fit under the configured rate.
func (b *tokenBucket) wait(n int) {
	if n <= 0 {
		return
	}
	if d := b.reserve(n); d > 0 {
		b.sleep(d)
	}
}

func (b *tokenBucket) reserve(n int) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.kbps <= 0 {
		return 0
	}
	rate := float64(b.kbps) * 1000 / 8 // bytes per second
	now := b.now()
	if b.last.IsZero() {
		b.last = now
	}
	b.tokens = min(b.burst(rate), b.tokens+now.Sub(b.last).Seconds()*rate)
	b.last = now
	b.tokens -= float64(n)
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / rate * float64(time.Second))
}

// burst caps how much credit can pile up while idle: a quarter second of
// traffic, between one small packet and one copy buffer.
func (b *tokenBucket) burst(rate float64) float64 {
	return min(max(rate/4, 256), 32*1024)
}

// limitedWriter applies a token bucket before each write, so backpressure
// reaches whoever is feeding the writer.
type limitedWriter struct {
	w      io.Writer
	bucket *tokenBucket
}

func (w limitedWriter) Write(p []byte) (int, error) {
	w.bucket.wait(len(p))
	return w.w.Write(p)
}
