//go:build js || android || ios

package remote

import (
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

const Computer = false

var errPhone = fault.New(400, "That only works in the app on a computer.")

func SerialPorts() ([]string, error)                         { return nil, errPhone }
func startSerial(*Terminal, store.Item) (func(), error)      { return nil, errPhone }
func startLocal(t *Terminal, cols, rows int) (func(), error) { return nil, errPhone }
