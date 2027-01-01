// Package jsonfile keeps one value in memory and, safely, on disk.
package jsonfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// shortcut: the whole file is rewritten on every save, move to SQLite past a few thousand hosts.
type File[T any] struct {
	mu   sync.Mutex
	path string
	v    T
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
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &f.v); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", path, err)
	}
	return f, nil
}

// Read calls fn with the current value, which fn must not change or keep.
func (f *File[T]) Read(fn func(*T) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fn(&f.v)
}

// Change runs fn on a copy, and keeps the copy only once it is on disk.
func (f *File[T]) Change(fn func(*T) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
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
		if err := write(f.path, raw); err != nil {
			return fmt.Errorf("could not save: %w", err)
		}
	}
	f.v = next
	return nil
}

func write(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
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
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil { // so the new name survives a power cut, where the system can
		d.Sync()
		d.Close()
	}
	return nil
}
