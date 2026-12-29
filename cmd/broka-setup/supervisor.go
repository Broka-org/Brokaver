package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Each controller owns its child. A PID read from disk is never signalled.
type child struct {
	cmd     *exec.Cmd
	done    chan struct{}
	version int64
}
type supervisor struct {
	sync.Mutex
	children map[string]*child
	retry    map[string]time.Time
	closing  bool
}

var manager = supervisor{children: map[string]*child{}, retry: map[string]time.Time{}}

func marker(id string) string { return filepath.Join(*target, id+".enabled") }
func enabled(id string) bool {
	info, e := os.Lstat(marker(id))
	return e == nil && info.Mode().IsRegular()
}
func (m *supervisor) versions() map[string]int64 {
	m.Lock()
	defer m.Unlock()
	v := map[string]int64{}
	for id, p := range m.children {
		select {
		case <-p.done:
		default:
			v[id] = p.version
		}
	}
	return v
}
func (m *supervisor) stop(id string) error {
	p := m.children[id]
	if p == nil {
		return nil
	}
	select {
	case <-p.done:
		delete(m.children, id)
		return nil
	default:
	}
	if e := p.cmd.Process.Signal(syscall.SIGTERM); e != nil && !errors.Is(e, os.ErrProcessDone) {
		return e
	}
	select {
	case <-p.done:
		delete(m.children, id)
		return nil
	case <-time.After(18 * time.Second):
		return errors.New("shutdown pending")
	}
}
func (m *supervisor) start(id string, s state) error {
	if m.closing {
		return denied
	}
	if p := m.children[id]; p != nil {
		select {
		case <-p.done:
			delete(m.children, id)
		default:
			return nil
		}
	}
	if e := verified(s, id); e != nil {
		return e
	}
	addr := s.Env["LISTEN"]
	host, _, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" {
		return denied
	}
	listener, e := net.Listen("tcp", addr)
	if e != nil {
		return errors.New("port in use by another process")
	}
	listener.Close()
	cmd := exec.Command(s.File, "serve")
	cmd.Env = env(s)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = os.Stderr
	if cmd.Start() != nil {
		return denied
	}
	p := &child{cmd, make(chan struct{}), s.Version}
	m.children[id] = p
	go func() { _ = cmd.Wait(); close(p.done) }()
	// Readiness must come from the configured loopback port. Never follow redirects.
	client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		select {
		case <-p.done:
			return errors.New("startup failed. Check service logs")
		case <-time.After(150 * time.Millisecond):
		}
		r, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				return nil
			}
		}
	}
	_ = m.stop(id)
	return errors.New("service readiness check timed out")
}
func (m *supervisor) control(id, op string, s state) (string, error) {
	m.Lock()
	defer m.Unlock()
	if op == "stop" {
		if e := os.Remove(marker(id)); e != nil && !errors.Is(e, os.ErrNotExist) {
			return "", denied
		}
		return id + " ○", m.stop(id)
	}
	if op == "restart" {
		if e := m.stop(id); e != nil {
			return "", e
		}
	}
	if e := m.start(id, s); e != nil {
		return "", e
	}
	if e := atomic(marker(id), []byte("enabled\n"), 0600); e != nil {
		_ = m.stop(id)
		return "", denied
	}
	return fmt.Sprintf("%s · v%d ●", id, m.children[id].version), nil
}
func (m *supervisor) monitor(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		m.Lock()
		for _, id := range services {
			if !enabled(id) || time.Now().Before(m.retry[id]) {
				continue
			}
			if s, e := current(id); e == nil {
				if m.start(id, s) != nil {
					m.retry[id] = time.Now().Add(time.Minute)
				}
			}
		}
		m.Unlock()
		select {
		case <-ctx.Done():
			m.Lock()
			m.closing = true
			for _, id := range services {
				_ = m.stop(id)
			}
			m.Unlock()
			return
		case <-ticker.C:
		}
	}
}
