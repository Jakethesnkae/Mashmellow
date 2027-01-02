//go:build !unix

package e2e

import (
	"errors"
	"os"
)

func openPTY() (*os.File, *os.File, error) { return nil, nil, errors.ErrUnsupported }
