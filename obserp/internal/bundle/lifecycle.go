package bundle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var errStackStopped = errors.New("native stack startup was stopped")

type stackContextKey struct{}

// A launch owns handles it actually created, never another launcher's PID files.
type stackLifecycle struct {
	mu                               sync.Mutex
	data, origin                     string
	cancel                           context.CancelFunc
	lease                            *os.File
	closed, startupDone, cleanupDone bool
	done                             chan struct{}
	erpExited                        chan struct{}
	cleanups                         []func()
}

func beginStack(ctx context.Context, data string) (context.Context, *stackLifecycle, error) {
	running.Lock()
	defer running.Unlock()
	if running.stopped {
		return nil, nil, errStackStopped
	}
	if previous := running.lifecycle; previous != nil {
		select {
		case <-previous.done:
		default:
			return nil, nil, errors.New("this launcher already owns a native stack")
		}
	}
	if err := privateDirectory(secretsDir(data)); err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(secretsDir(data))
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	path := filepath.Join(secretsDir(data), "stack.lock")
	if stat, err := os.Lstat(path); err == nil && (!stat.Mode().IsRegular() || stat.Mode()&os.ModeSymlink != 0) {
		return nil, nil, errors.New("native stack lock must be a private regular file")
	}
	file, err := root.OpenFile("stack.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, nil, err
	}
	if err = hardenCreated(path); err == nil {
		err = lockStackFile(file)
	}
	if err != nil {
		_ = file.Close()
		return nil, nil, errors.New("โปรไฟล์นี้เปิดอยู่แล้ว ให้กลับไปที่หน้าต่าง obserp เดิม • another launcher already owns this native profile")
	}
	ctx, cancel := context.WithCancel(ctx)
	life := &stackLifecycle{data: data, cancel: cancel, lease: file, done: make(chan struct{}), erpExited: make(chan struct{})}
	running.lifecycle = life
	return context.WithValue(ctx, stackContextKey{}, life), life, nil
}

func stackFromContext(ctx context.Context) *stackLifecycle {
	life, _ := ctx.Value(stackContextKey{}).(*stackLifecycle)
	return life
}
func currentStack() *stackLifecycle {
	running.Lock()
	defer running.Unlock()
	return running.lifecycle
}

// WaitForERPExit lets a serving CLI release its lease when an explicit stop
// terminates the child that made this stack ready.
func WaitForERPExit(ctx context.Context) {
	if life := currentStack(); life != nil {
		select {
		case <-ctx.Done():
		case <-life.erpExited:
		}
	}
}

func (s *stackLifecycle) checkOpen() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errStackStopped
	}
	return nil
}
func (s *stackLifecycle) add(cleanup func()) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if !s.closed {
		s.cleanups = append(s.cleanups, cleanup)
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	cleanup()
	return errStackStopped
}
func (s *stackLifecycle) completeLocked() {
	if s.closed && s.startupDone && s.cleanupDone && s.lease != nil {
		_ = s.lease.Close()
		s.lease = nil
		close(s.done)
	}
}
func (s *stackLifecycle) finishStartup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startupDone = true
	s.completeLocked()
}
func (s *stackLifecycle) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	cleanups := s.cleanups
	s.cleanups = nil
	s.cancel()
	s.mu.Unlock()
	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
	s.mu.Lock()
	s.cleanupDone = true
	s.completeLocked()
	s.mu.Unlock()
}

func postgresProcess(data string) (processRecord, error) {
	body, err := os.ReadFile(filepath.Join(data, "postmaster.pid"))
	if err != nil {
		return processRecord{}, err
	}
	lines := strings.Split(string(body), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil {
		return processRecord{}, err
	}
	identity, err := processIdentity(pid)
	return processRecord{PID: pid, Identity: identity}, err
}
func sameProcess(record processRecord) bool {
	identity, err := processIdentity(record.PID)
	return err == nil && identity == record.Identity
}
