package remote

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"sync"

	"github.com/pkg/sftp"

	"github.com/Jakethesnkae/Mashmellow/internal/crypt"
	"github.com/Jakethesnkae/Mashmellow/internal/fault"
)

type File struct {
	Name     string `json:"name"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Mode     string `json:"mode"`
	Modified string `json:"modified"`
}

func (c *conn) files() (*sftp.Client, error) {
	c.sftpMu.Lock()
	defer c.sftpMu.Unlock()
	if c.sftp != nil {
		return c.sftp, nil
	}
	// Uploads go to a temporary name first, so writing out of order is safe.
	s, err := sftp.NewClient(c.Client, sftp.UseConcurrentWrites(true))
	if err != nil {
		return nil, err
	}
	c.sftp = s
	go func() {
		s.Wait()
		c.sftpMu.Lock()
		c.sftp = nil
		c.sftpMu.Unlock()
	}()
	return s, nil
}

func (m *Manager) files(vault, host string) (*sftp.Client, func(), error) {
	s, c, err := on(m, vault, host, (*conn).files)
	var f *fault.Error
	if errors.As(err, &f) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, fault.New(502, "That host does not offer file transfer: %v", err)
	}
	return s, m.hold(c), nil
}

func fileErr(err error) error {
	switch {
	case err == nil:
		return nil
	case os.IsNotExist(err):
		return fault.New(404, "That file or folder does not exist.")
	case os.IsPermission(err):
		return fault.New(403, "The host does not let this user do that.")
	}
	return fault.New(502, "The host said: %v", err)
}

func (m *Manager) List(vault, host, dir string) (string, []File, error) {
	s, done, err := m.files(vault, host)
	if err != nil {
		return "", nil, err
	}
	defer done()
	if dir == "" {
		dir = "."
	}
	full, err := s.RealPath(dir)
	if err != nil {
		return "", nil, fileErr(err)
	}
	infos, err := s.ReadDir(full)
	if err != nil {
		return "", nil, fileErr(err)
	}
	out := make([]File, len(infos))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 64)
	for n, i := range infos {
		out[n] = File{i.Name(), i.IsDir(), i.Size(), i.Mode().String(), i.ModTime().UTC().Format("2006-01-02T15:04:05Z")}
		if i.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		slots <- struct{}{} // ask where links lead all at once, not one by one
		wg.Go(func() {
			if t, err := s.Stat(path.Join(full, i.Name())); err == nil {
				out[n].Dir = t.IsDir()
			}
			<-slots
		})
	}
	wg.Wait()
	sort.Slice(out, func(a, b int) bool {
		if out[a].Dir != out[b].Dir {
			return out[a].Dir
		}
		return out[a].Name < out[b].Name
	})
	return full, out, nil
}

// Download calls start with the size before the first byte is written.
func (m *Manager) Download(vault, host, file string, w io.Writer, start func(size int64)) error {
	s, done, err := m.files(vault, host)
	if err != nil {
		return err
	}
	defer done()
	f, err := s.Open(file)
	if err != nil {
		return fileErr(err)
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return fileErr(err)
	}
	if i.IsDir() {
		return fault.New(400, "Folders cannot be downloaded yet. Open it and pick files.")
	}
	start(i.Size())
	_, err = io.Copy(w, f)
	return err
}

// Upload writes next to the target first, so a broken upload never leaves half
// a file under the real name.
func (m *Manager) Upload(vault, host, file string, r io.Reader) error {
	s, done, err := m.files(vault, host)
	if err != nil {
		return err
	}
	defer done()
	return upload(s, file, r)
}

func upload(s *sftp.Client, file string, r io.Reader) error {
	mode := fs.FileMode(0o644)
	if i, err := s.Stat(file); err == nil {
		if i.IsDir() {
			return fault.New(409, "There is already a folder with that name.")
		}
		mode = i.Mode().Perm()
		if real, err := s.RealPath(file); err == nil {
			file = real // replace what a link points to, not the link
		}
	}
	tmp := file + ".part-" + crypt.NewID()[:8]
	f, err := s.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL)
	if err != nil {
		return fileErr(err)
	}
	if err = s.Chmod(tmp, mode); err == nil { // before the contents, which may be private
		_, err = f.ReadFromWithConcurrency(r, 0)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if err = s.PosixRename(tmp, file); err != nil {
			err = s.Rename(tmp, file) // servers without the extension, new files only
		}
	}
	if err != nil {
		s.Remove(tmp)
		return fileErr(err)
	}
	return nil
}

// isRoot catches every spelling of "the whole disk" or "the home folder itself".
func isRoot(p string) bool { return path.Clean("/"+p) == "/" }

// FileOp is mkdir, rename, chmod or delete.
func (m *Manager) FileOp(vault, host, op, file, to string) error {
	if isRoot(file) {
		return fault.New(400, "Pick a file or folder first.")
	}
	s, done, err := m.files(vault, host)
	if err != nil {
		return err
	}
	defer done()
	switch op {
	case "mkdir":
		return fileErr(s.Mkdir(file))
	case "rename":
		if _, err := s.Lstat(to); err == nil {
			return fault.New(409, "That name is already used.")
		}
		return fileErr(s.Rename(file, to))
	case "chmod":
		n, err := strconv.ParseUint(to, 8, 12)
		if err != nil {
			return fault.New(400, "Use numbers such as 644 or 755.")
		}
		return fileErr(s.Chmod(file, fs.FileMode(n)))
	case "delete":
		i, err := s.Lstat(file)
		if err != nil {
			return fileErr(err)
		}
		if i.IsDir() {
			return fileErr(s.RemoveAll(file))
		}
		return fileErr(s.Remove(file))
	}
	return fault.New(400, "Unknown action.")
}

// Copy sends one file straight from host to host, through this server.
func (m *Manager) Copy(fromVault, from, file, toVault, to, dir string) error {
	src, done, err := m.files(fromVault, from)
	if err != nil {
		return err
	}
	defer done()
	dst, done2, err := m.files(toVault, to)
	if err != nil {
		return err
	}
	defer done2()
	f, err := src.Open(file)
	if err != nil {
		return fileErr(err)
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil || i.IsDir() {
		return fault.New(400, "Pick a file, not a folder.")
	}
	// Reading ahead through a pipe is many times faster than piece by piece.
	r, w := io.Pipe()
	defer r.Close()
	go func() {
		_, err := f.WriteTo(w)
		w.CloseWithError(err)
	}()
	return upload(dst, path.Join(dir, path.Base(file)), r)
}
