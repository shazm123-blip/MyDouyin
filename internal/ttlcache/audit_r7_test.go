package ttlcache

import (
	"testing"
	"time"
)

func TestMixedTTLExpiresBeforeLRU(t *testing.T) {
	now := time.Unix(100, 0)
	c := NewWithClock[int, int](4, 6*time.Hour, func() time.Time { return now })
	c.Set(1, 1)
	c.SetWithTTL(2, 2, time.Minute)
	c.SetWithTTL(3, 3, 2*time.Minute)
	c.SetWithTTL(4, 4, 0)
	now = now.Add(time.Minute)
	c.SetWithTTL(5, 5, 0)
	now = now.Add(time.Minute)
	c.GetOrSet(6, 6)
	for _, k := range []int{1, 4, 5, 6} {
		if _, ok := c.Get(k); !ok {
			t.Fatalf("lost %d", k)
		}
	}
	c.Clear()
	c.now = func() time.Time { panic("non-expiring operations must not call clock") }
	for i := range 20 {
		c.SetWithTTL(i, i, 0)
		c.GetOrSet(i, 0)
		c.Get(i)
	}
}
