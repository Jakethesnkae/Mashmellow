//go:build !js && !android && !ios

package remote

import (
	"io"
	"strconv"

	"go.bug.st/serial"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
	"github.com/Jakethesnkae/Mashmellow/internal/store"
)

// Computer says whether this device has a shell and serial ports of its own.
const Computer = true

func SerialPorts() ([]string, error) { return serial.GetPortsList() }

func startSerial(t *Terminal, h store.Item) (func(), error) {
	speed, err := strconv.Atoi(h.Data["speed"])
	if err != nil {
		speed = 115200
	}
	p, err := serial.Open(h.Data["addr"], &serial.Mode{BaudRate: speed, DataBits: 8})
	if err != nil {
		return nil, fault.New(502, "Could not open %s: %v", h.Data["addr"], err)
	}
	t.in, t.close, t.resize = p, func() { p.Close() }, func(int, int) {}
	return func() { io.Copy(t, p); p.Close() }, nil
}
