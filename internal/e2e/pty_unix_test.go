//go:build unix

package e2e

import "github.com/creack/pty"

var openPTY = pty.Open
