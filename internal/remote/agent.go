package remote

import (
	"io"
	"net"
	"os"
	"runtime"

	"golang.org/x/crypto/ssh/agent"

	"github.com/Jakethesnkae/Mashmellow/internal/fault"
)

// systemAgent reaches the SSH agent of this computer. It holds keys that
// cannot be copied out, such as those on a YubiKey.
func systemAgent() (agent.ExtendedAgent, io.Closer, error) {
	var c io.ReadWriteCloser
	var err error
	if runtime.GOOS == "windows" {
		c, err = os.OpenFile(`\\.\pipe\openssh-ssh-agent`, os.O_RDWR, 0)
	} else {
		c, err = net.Dial("unix", os.Getenv("SSH_AUTH_SOCK"))
	}
	if err != nil {
		return nil, nil, fault.New(409, "No SSH agent is running on this device, so its keys cannot be used.")
	}
	return agent.NewClient(c), c, nil
}
