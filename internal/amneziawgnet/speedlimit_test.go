package amneziawgnet

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

// fakeClock drives a token bucket without sleeping.
type fakeClock struct {
	now    time.Time
	slept  []time.Duration
	bucket *tokenBucket
}

func newFakeClock(kbps int) *fakeClock {
	c := &fakeClock{now: time.Unix(1000, 0)}
	c.bucket = newTokenBucket(kbps, func() time.Time { return c.now })
	c.bucket.sleep = func(d time.Duration) {
		c.slept = append(c.slept, d)
		c.now = c.now.Add(d)
	}
	return c
}

func TestTokenBucketReserve(t *testing.T) {
	// 8 kbps = 1000 bytes/s.
	c := newFakeClock(8)
	b := c.bucket

	if d := b.reserve(100); d != 100*time.Millisecond {
		t.Fatalf("first 100 bytes reserve = %v, want 100ms", d)
	}
	c.now = c.now.Add(100 * time.Millisecond)
	if d := b.reserve(100); d != 100*time.Millisecond {
		t.Fatalf("second 100 bytes reserve = %v, want 100ms", d)
	}
	// A second of idle refills the burst (256 bytes at this rate), which the
	// next 256 bytes spend without waiting.
	c.now = c.now.Add(time.Second)
	if d := b.reserve(256); d != 0 {
		t.Fatalf("after idle reserve = %v, want 0", d)
	}
	// The burst is spent: the next reserve waits again.
	if d := b.reserve(100); d != 100*time.Millisecond {
		t.Fatalf("over-burst reserve = %v, want 100ms", d)
	}
}

func TestTokenBucketUnlimited(t *testing.T) {
	c := newFakeClock(0)
	if d := c.bucket.reserve(1 << 20); d != 0 {
		t.Fatalf("unlimited reserve = %v, want 0", d)
	}
}

func TestSpeedLimiterSharesOneBucketPerEmailAndDirection(t *testing.T) {
	l := NewSpeedLimiter()
	l.Set("alice@example.com", 8, 16)

	up1, up2 := l.up("alice@example.com"), l.up("alice@example.com")
	if up1 == nil || up1 != up2 {
		t.Fatalf("upload buckets = %p, %p, want the same non-nil bucket", up1, up2)
	}
	down := l.down("alice@example.com")
	if down == nil || down == up1 {
		t.Fatalf("download bucket = %p, want a distinct non-nil bucket", down)
	}
	if other := l.up("bob@example.com"); other != nil {
		t.Fatalf("unset client bucket = %p, want nil", other)
	}

	// A later Set updates the live bucket rather than replacing it.
	l.Set("alice@example.com", 32, 0)
	up1.mu.Lock()
	kbps := up1.kbps
	up1.mu.Unlock()
	if kbps != 32 {
		t.Fatalf("live bucket kbps = %d, want 32", kbps)
	}
	if l.down("alice@example.com") != nil {
		t.Fatal("cleared download limit still returns a bucket")
	}
}

func TestSpeedLimiterConcurrentSetAndBucket(t *testing.T) {
	l := NewSpeedLimiter()
	var wg sync.WaitGroup
	for i := 1; i <= 4; i++ {
		wg.Add(2)
		go func(kbps int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				l.Set("a@example.com", kbps, kbps)
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				l.up("a@example.com")
				l.down("a@example.com")
			}
		}()
	}
	wg.Wait()
}

func TestLimitedWriterWaitsBeforeWriting(t *testing.T) {
	c := newFakeClock(8)
	var buf bytes.Buffer
	w := limitedWriter{w: &buf, bucket: c.bucket}
	for i := 0; i < 2; i++ {
		if _, err := w.Write(make([]byte, 100)); err != nil {
			t.Fatal(err)
		}
	}
	if buf.Len() != 200 {
		t.Fatalf("wrote %d bytes, want 200", buf.Len())
	}
	want := []time.Duration{100 * time.Millisecond, 100 * time.Millisecond}
	if len(c.slept) != len(want) {
		t.Fatalf("slept %v, want %v", c.slept, want)
	}
	for i := range want {
		if c.slept[i] != want[i] {
			t.Fatalf("sleep %d = %v, want %v", i, c.slept[i], want[i])
		}
	}
}
