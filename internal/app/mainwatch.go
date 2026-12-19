package app

import (
	"context"
	"fmt"
	"log"
	"os"
	"runtime"
	"sync/atomic"
	"time"
)

// mainStallAfter is how long the main thread may not answer before its
// stacks are written: as long as Windows waits before it calls a window
// not responding.
const mainStallAfter = 5 * time.Second

// watchMainThread writes every goroutine's stack to file each time the main
// thread has not answered for after, until ctx ends, so a window that
// stopped responding leaves where it stood for its report to bring. post
// runs a function on the main thread.
func watchMainThread(ctx context.Context, post func(func()), file string, after time.Duration) {
	interval := max(after, time.Millisecond)
	var asking atomic.Bool
	var sentAt time.Time
	written := false
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if !asking.Load() {
			written = false
			sentAt = time.Now()
			asking.Store(true)
			post(func() {
				asking.Store(false)
			})
			continue
		}
		still := time.Since(sentAt)
		if still < after || written {
			continue
		}
		written = true
		still = still.Round(100 * time.Millisecond)
		var buf []byte
		for size := 256 << 10; ; size *= 2 {
			buf = make([]byte, size)
			n := runtime.Stack(buf, true)
			if n < len(buf) || size >= 16<<20 {
				buf = buf[:n]
				break
			}
		}
		head := fmt.Sprintf("%s: the main thread has not answered for %v\n\n", time.Now().Format(time.RFC3339), still)
		if err := os.WriteFile(file, append([]byte(head), buf...), 0o600); err != nil {
			log.Printf("douyin: main thread stalled %v: %v", still, err)
			continue
		}
		log.Printf("douyin: main thread stalled %v, stacks in %s", still, file)
	}
}
