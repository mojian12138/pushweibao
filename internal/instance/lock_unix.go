//go:build unix

// Package instance prevents two server processes from sharing one database
// and sending the same reminders twice.
package instance

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Lock is an exclusive advisory lock on a file next to the database.
type Lock struct {
	file *os.File
}

// Acquire takes a non-blocking exclusive lock. It fails immediately when
// another process already holds it, so a service manager that retries can
// report a clear error instead of corrupting state or double-sending.
func Acquire(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("另一个程序实例正在运行（锁文件 %s）：%w", path, err)
	}
	_ = file.Truncate(0)
	_, _ = file.Seek(0, 0)
	_, _ = fmt.Fprintf(file, "%d\n", os.Getpid())
	_ = file.Sync()
	return &Lock{file: file}, nil
}

// Close releases the lock. The lock file is left in place: removing it while
// locked would let a second process create a new inode and acquire a lock
// that does not conflict with this one.
func (l *Lock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}
