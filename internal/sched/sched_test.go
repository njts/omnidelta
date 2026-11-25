package sched

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestTickerRunsAtStartAndDebounces(t *testing.T) {
	var ticks atomic.Int32
	tk := &Ticker{Tick: func(context.Context) { ticks.Add(1) }, Every: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { tk.Run(ctx); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for ticks.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if ticks.Load() != 1 {
		t.Fatalf("ticks at start = %d", ticks.Load())
	}
	if tk.Now(ctx) {
		t.Error("a second tick within a minute ran")
	}
	cancel()
	<-done
}

func TestKeepAwakeDoesNothingOutsideASprite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	KeepAwake(ctx, nil, "x", func() bool { return true }) // no socket here: returns at once
	if time.Since(start) > 500*time.Millisecond {
		t.Error("KeepAwake waited outside a Sprite")
	}
}
