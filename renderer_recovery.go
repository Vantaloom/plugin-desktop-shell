package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/logger"
)

// Wails v2.12 does not expose ProcessFailed to the application. Its Windows
// frontend forwards the kind verbatim to Logger.Error before handling it.
const (
	rendererExit = "WebVie2wProcess failed with kind 1"
	frameExit    = "WebVie2wProcess failed with kind 3"
)

type rendererRecovery struct {
	logger.Logger
	root     string
	mu       sync.Mutex
	reload   func()
	timer    *time.Timer
	last     time.Time
	attempts []time.Time
}

func newRendererRecovery(root string) *rendererRecovery {
	return &rendererRecovery{Logger: logger.NewDefaultLogger(), root: root}
}

func (r *rendererRecovery) start(ctx context.Context, reload func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reload = func() {
		if ctx.Err() == nil {
			reload()
		}
	}
}

func (r *rendererRecovery) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reload = nil
	if r.timer != nil {
		r.timer.Stop()
	}
}

func (r *rendererRecovery) Error(message string) {
	r.Logger.Error(message)
	if message != rendererExit && message != frameExit {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.reload == nil || !r.allow(now) {
		r.record(now, message, "suppressed")
		return
	}
	r.record(now, message, "scheduled")
	// Leave the COM callback before navigating. Reload the shell entry point,
	// so even an error document without the Wails JS runtime can bootstrap.
	r.timer = time.AfterFunc(750*time.Millisecond, func() {
		r.mu.Lock()
		reload := r.reload
		r.mu.Unlock()
		if reload != nil {
			reload()
		}
	})
}

// Coalesce frame and main renderer exits and stop a crash/reload loop.
func (r *rendererRecovery) allow(now time.Time) bool {
	if now.Sub(r.last) < 10*time.Second {
		return false
	}
	for len(r.attempts) > 0 && now.Sub(r.attempts[0]) >= 5*time.Minute {
		r.attempts = r.attempts[1:]
	}
	if len(r.attempts) >= 3 {
		return false
	}
	r.last = now
	r.attempts = append(r.attempts, now)
	return true
}

// Standalone windows run outside the plugin host. Only fixed failure kinds,
// timestamps and recovery decisions go into this bounded diagnostic file.
func (r *rendererRecovery) record(now time.Time, message, action string) {
	if r.root == "" {
		return
	}
	dir := filepath.Join(r.root, "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		r.Logger.Error("desktop: cannot create diagnostic directory")
		return
	}
	path := filepath.Join(dir, "desktop-renderer.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if info, err := os.Stat(path); err == nil && info.Size() >= 64*1024 {
		flags |= os.O_TRUNC
	}
	file, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		r.Logger.Error("desktop: cannot open renderer log")
		return
	}
	defer file.Close()
	if _, err := fmt.Fprintf(file, "at_ms=%d kind=%s recovery=%s\n", now.UnixMilli(), message[len(message)-1:], action); err != nil {
		r.Logger.Error("desktop: cannot write renderer log")
	}
}
