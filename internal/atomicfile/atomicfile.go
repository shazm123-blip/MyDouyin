// Package atomicfile replaces files whole: a reader, or the next run after a
// crash, finds the old content or the new, never part of either.
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

// Write replaces path with data, making its directory if need be. It writes
// a temp file of its own beside path, so writers of the same file never
// share one (#941), and renames it over path.
func Write(path string, data []byte, perm os.FileMode) error {
	return WriteFunc(path, perm, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
}

// WriteFunc streams one atomic replacement. The callback owns neither the
// file nor the final rename. It may seek back to fill a checksum header.
func WriteFunc(path string, perm os.FileMode, write func(*os.File) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = write(f)
	if err == nil {
		err = syncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// renameAttempts and renameBackoff bound Rename's retries: waits of 25, 50,
// 75, 100 and 125 ms, under 400 ms in all.
const renameAttempts = 6

var renameBackoff = 25 * time.Millisecond

// syncFile is (*os.File).Sync; tests swap it.
var syncFile = func(f *os.File) error { return f.Sync() }

// rename is os.Rename; tests swap it.
var rename = os.Rename

func transientRename(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		// A filesystem abstraction may report a generic sharing refusal.
		return errors.Is(err, fs.ErrPermission)
	}
	if runtime.GOOS == "windows" {
		// ERROR_ACCESS_DENIED, ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION.
		return errno == 5 || errno == 32 || errno == 33
	}
	return errno == syscall.EBUSY || errno == syscall.EINTR || errno == syscall.EAGAIN
}

// Rename is os.Rename retried for a moment. On Windows a rename over a file
// another process holds open (Defender's scan, the search indexer, a reader
// without FILE_SHARE_DELETE) fails with "Access is denied" or a sharing
// violation until it lets go (#941). Permanent filesystem errors fail at once.
func Rename(src, dst string) error {
	var err error
	for attempt := range renameAttempts {
		if err = rename(src, dst); err == nil || !transientRename(err) {
			return err
		}
		if attempt < renameAttempts-1 {
			time.Sleep(renameBackoff * time.Duration(attempt+1))
		}
	}
	return err
}

// Writer writes one file in the background, so a caller on the UI thread
// never waits on the disk, a scan or Rename's retries. Writes never overlap
// and only the latest data waiting is written.
type Writer struct {
	path  string
	perm  os.FileMode
	onErr func(error) // called on the writing goroutine

	mu      sync.Mutex
	pending []byte
	busy    bool
	idle    *sync.Cond
}

// NewWriter writes path with perm; onErr, if not nil, hears of each failed
// write.
func NewWriter(path string, perm os.FileMode, onErr func(error)) *Writer {
	w := &Writer{path: path, perm: perm, onErr: onErr}
	w.idle = sync.NewCond(&w.mu)
	return w
}

// Save queues data to replace the file, in place of any data still queued.
// The caller must not change data after.
func (w *Writer) Save(data []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending = data
	if !w.busy {
		w.busy = true
		go w.run()
	}
}

func (w *Writer) run() {
	w.mu.Lock()
	for w.pending != nil {
		data := w.pending
		w.pending = nil
		w.mu.Unlock()
		if err := Write(w.path, data, w.perm); err != nil && w.onErr != nil {
			w.onErr(err)
		}
		w.mu.Lock()
	}
	w.busy = false
	w.idle.Broadcast()
	w.mu.Unlock()
}

// Flush waits until what was saved is written, as before the app quits.
func (w *Writer) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for w.busy {
		w.idle.Wait()
	}
}
