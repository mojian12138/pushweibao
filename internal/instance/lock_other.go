//go:build !unix

package instance

// Lock is a no-op stand-in on platforms without flock support.
type Lock struct{}

func Acquire(path string) (*Lock, error) { return &Lock{}, nil }

func (l *Lock) Close() error { return nil }
