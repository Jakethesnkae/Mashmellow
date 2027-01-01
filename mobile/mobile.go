// Package mobile is the part of Mashmellow that the Android and iPhone apps
// call. gomobile turns it into a library for each of them.
package mobile

import (
	"sync"

	"github.com/Jakethesnkae/Mashmellow/internal/app"
)

var (
	mu   sync.Mutex
	url  string
	stop func()
)

// Start runs Mashmellow, once, and returns the address for the app to show.
func Start(dir, device string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		return url, nil
	}
	u, s, err := app.Start(dir, device)
	if err == nil {
		url, stop = u, s
	}
	return u, err
}

func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		stop()
		stop = nil
	}
}
