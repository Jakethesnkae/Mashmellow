//go:build unix && !android && !ios

package remote

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/creack/pty"
)

// startLocal opens the person's own shell, the way a terminal program does.
func startLocal(t *Terminal, cols, rows int) (func(), error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	c := exec.Command(shell)
	c.Args[0] = "-" + filepath.Base(shell) // a login shell, which reads the whole setup
	c.Dir, _ = os.UserHomeDir()
	c.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	if os.Getenv("LANG") == "" && os.Getenv("LC_ALL") == "" { // as for apps on a Mac
		c.Env = append(c.Env, "LANG=en_US.UTF-8")
	}
	f, err := pty.StartWithSize(c, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if err != nil {
		return nil, err
	}
	t.in = f
	t.resize = func(cols, rows int) { pty.Setsize(f, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}) }
	t.close = func() { c.Process.Signal(syscall.SIGHUP); f.Close() }
	return func() { io.Copy(t, f); f.Close(); c.Wait() }, nil
}
