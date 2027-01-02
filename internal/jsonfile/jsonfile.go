// Package jsonfile keeps one value in memory and, safely, on disk.
package jsonfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// shortcut: the whole file is rewritten on every save, move to SQLite past a few thousand hosts.
type File[T any] struct {
	mu   sync.Mutex
	path string
	v    T
	seen os.FileInfo // the file as v was read from or written to it
}

// Open reads the file, or starts from first. An empty path keeps it in memory.
func Open[T any](path string, first T) (*File[T], error) {
	f := &File[T]{path: path, v: first}
	if path == "" {
		return f, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return f, f.reload()
}

// reload picks up what another program, or a restored backup, put in the file,
// so that the next save does not undo it.
func (f *File[T]) reload() error {
	if f.path == "" {
		return nil
	}
	now, err := os.Stat(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if f.seen != nil && f.seen.ModTime().Equal(now.ModTime()) && f.seen.Size() == now.Size() {
		return nil
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		return err
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return fmt.Errorf("%s is damaged: %w", f.path, err)
	}
	f.v, f.seen = v, now
	return nil
}

// Read calls fn with the current value, which fn must not change or keep.
func (f *File[T]) Read(fn func(*T) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.reload(); err != nil {
		return err
	}
	return fn(&f.v)
}

// Change runs fn on a copy, and keeps the copy only once it is on disk.
func (f *File[T]) Change(fn func(*T) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.reload(); err != nil {
		return err
	}
	raw, err := json.Marshal(f.v)
	if err != nil {
		return err
	}
	var next T
	if err := json.Unmarshal(raw, &next); err != nil {
		return err
	}
	if err := fn(&next); err != nil {
		return err
	}
	if f.path != "" {
		if raw, err = json.Marshal(next); err != nil {
			return err
		}
		if err := Write(f.path, raw); err != nil {
			return fmt.Errorf("could not save: %w", err)
		}
		if f.seen, err = os.Stat(f.path); err != nil {
			return err
		}
	}
	f.v = next
	return nil
}

// Write replaces a file so that a crash leaves the old or the new one, never half.
func Write(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*") // a name of its own, in case another program saves too
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // gone already, unless something failed
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	for range 20 { // on Windows, a virus scanner may be looking at the file just now
		if err = os.Rename(tmp, path); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil { // so the new name survives a power cut, where the system can
		d.Sync()
		d.Close()
	}
	return nil
}
