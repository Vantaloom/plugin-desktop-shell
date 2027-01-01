package main

import (
	"context"
	"testing"
	"time"
)

func TestRendererReload(t *testing.T) {
	r := newRendererRecovery(t.TempDir())
	defer r.stop()
	reloads := make(chan bool, 2)
	r.start(context.Background(), func() { reloads <- true })
	for _, message := range []string{"WebVie2wProcess failed with kind 0", "WebVie2wProcess failed with kind 2", "WebVie2wProcess failed with kind 6", "unrelated"} {
		r.Error(message)
	}
	if r.timer != nil {
		t.Fatal("non-renderer exit scheduled recovery")
	}
	r.Error(frameExit)
	r.Error(rendererExit)
	select {
	case <-reloads:
	case <-time.After(3 * time.Second):
		t.Fatal("renderer exit did not schedule recovery")
	}
	if len(r.attempts) != 1 {
		t.Fatal("duplicate frame recovery")
	}
	r.stop()
	r.Error(frameExit)
	if len(r.attempts) != 1 {
		t.Fatal("scheduled after shutdown")
	}
}

func TestRendererRecoveryBudget(t *testing.T) {
	r := newRendererRecovery("")
	now := time.Now()
	for i, want := range []bool{true, true, true, false} {
		if r.allow(now.Add(time.Duration(i)*15*time.Second)) != want {
			t.Fatal(i)
		}
	}
	if !r.allow(now.Add(5 * time.Minute)) {
		t.Fatal("recovery budget did not expire")
	}
}
