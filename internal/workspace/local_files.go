package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"devops-agent/internal/identity"
)

// Open every component relative to an already-open directory, without following
// symlinks. A separate Lstat check would allow a link swap before Open.
func LocalParent(root *os.Root, rel string, create bool) (*os.File, string, error) {
	if rel != "." && !SafePath(rel) {
		return nil, "", errors.New("路径无效或属于敏感文件")
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		fd, openErr := unix.Openat(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(openErr, unix.ENOENT) && create {
			if err = unix.Mkdirat(int(dir.Fd()), part, 0755); err != nil && !errors.Is(err, unix.EEXIST) {
				dir.Close()
				return nil, "", err
			}
			fd, openErr = unix.Openat(int(dir.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		dir.Close()
		if openErr != nil {
			return nil, "", &os.PathError{Op: "open", Path: rel, Err: openErr}
		}
		dir = os.NewFile(uintptr(fd), part)
	}
	return dir, parts[len(parts)-1], nil
}

func OpenLocalFile(root *os.Root, rel string) (*os.File, error) {
	dir, name, err := LocalParent(root, rel, false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return openLocalAt(dir, name)
}

func openLocalAt(dir *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), name), nil
}

// Version hashes are deliberately computed before redaction. Prefixing also
// invalidates persisted hashes produced by older versions of the client.
func LocalVersion(root *os.Root, rel string) (string, error) {
	f, err := OpenLocalFile(root, rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("只能读取普通文件")
	}
	b, err := io.ReadAll(io.LimitReader(f, (512<<10)+1))
	if err != nil {
		return "", err
	}
	if len(b) > 512<<10 {
		return "", errors.New("文件超过 512 KB")
	}
	return "raw-sha256:" + identity.Digest(b), nil
}

// Stage in the destination directory; failed writes never truncate the target.
func atomicLocalWrite(dir *os.File, name string, perm os.FileMode, write func(*os.File) (int, error)) (int, error) {
	return StageLocalWrite(dir, perm, write, func(tmp string) error { return unix.Renameat(int(dir.Fd()), tmp, int(dir.Fd()), name) })
}
func StageLocalWrite(dir *os.File, perm os.FileMode, write func(*os.File) (int, error), commit func(string) error) (int, error) {
	tmp := ".devops-agent-write-" + identity.NewID()
	fd, err := unix.Openat(int(dir.Fd()), tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return 0, err
	}
	f := os.NewFile(uintptr(fd), tmp)
	defer f.Close()
	defer unix.Unlinkat(int(dir.Fd()), tmp, 0)
	n, err := write(f)
	if err != nil {
		return n, err
	}
	if err = f.Chmod(perm); err != nil {
		return n, err
	}
	if err = f.Sync(); err != nil {
		return n, err
	}
	if err = f.Close(); err != nil {
		return n, err
	}
	if err = commit(tmp); err != nil {
		return n, err
	}
	return n, nil
}

func WriteLocal(root *os.Root, rel, content string) (int, error) {
	if !SafePath(rel) {
		return 0, errors.New("路径无效或属于敏感文件")
	}
	if len(content) > 512<<10 {
		return 0, errors.New("单次写入超过 512 KB")
	}
	if strings.ContainsRune(content, 0) {
		return 0, errors.New("内容包含二进制数据")
	}
	dir, name, err := LocalParent(root, rel, true)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	perm := os.FileMode(0644)
	f, err := openLocalAt(dir, name)
	if err == nil {
		info, statErr := f.Stat()
		f.Close()
		if statErr != nil {
			return 0, statErr
		}
		if !info.Mode().IsRegular() {
			return 0, errors.New("目标不是普通文件")
		}
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	return atomicLocalWrite(dir, name, perm, func(f *os.File) (int, error) { return f.WriteString(content) })
}

func DeleteLocal(root *os.Root, rel string) error {
	if !SafePath(rel) {
		return errors.New("路径无效或属于敏感文件")
	}
	dir, name, err := LocalParent(root, rel, false)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := openLocalAt(dir, name)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	f.Close()
	if err != nil {
		return err
	}
	flags := 0
	if info.IsDir() {
		flags = unix.AT_REMOVEDIR
	}
	if err = unix.Unlinkat(int(dir.Fd()), name, flags); err != nil {
		return &os.PathError{Op: "remove", Path: filepath.Clean(rel), Err: err}
	}
	return nil
}
