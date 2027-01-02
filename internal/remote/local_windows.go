package remote

import (
	"io"
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startLocal opens PowerShell in a pseudo console.
func startLocal(t *Terminal, cols, rows int) (func(), error) {
	shell, err := exec.LookPath("pwsh.exe")
	if err != nil {
		if shell, err = exec.LookPath("powershell.exe"); err != nil {
			return nil, err
		}
	}
	line, err := windows.UTF16PtrFromString(`"` + shell + `" -NoLogo`)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	dir, err := windows.UTF16PtrFromString(home)
	if err != nil || home == "" {
		dir = nil
	}

	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	var con windows.Handle
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, windows.Handle(inR.Fd()), windows.Handle(outW.Fd()), 0, &con)
	inR.Close() // the console has its own copies
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return nil, err
	}
	var shut sync.RWMutex // resizing a console that is gone would crash
	gone := false
	end := func() {
		shut.Lock()
		defer shut.Unlock()
		if !gone {
			gone = true
			windows.ClosePseudoConsole(con)
		}
	}
	fail := func(err error) (func(), error) {
		go io.Copy(io.Discard, outR)
		end()
		inW.Close()
		outR.Close()
		return nil, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail(err)
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&con)), unsafe.Sizeof(con)); err != nil {
		return fail(err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES // or it would write to our own output
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT, nil, dir, &si.StartupInfo, &pi); err != nil {
		return fail(err)
	}
	windows.CloseHandle(pi.Thread)
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.CloseHandle(pi.Process)
		end() // which ends the output below
	}()
	t.in, t.close = inW, end
	t.resize = func(cols, rows int) {
		shut.RLock()
		defer shut.RUnlock()
		if !gone {
			windows.ResizePseudoConsole(con, windows.Coord{X: int16(cols), Y: int16(rows)})
		}
	}
	return func() { io.Copy(t, outR); outR.Close(); inW.Close() }, nil
}
