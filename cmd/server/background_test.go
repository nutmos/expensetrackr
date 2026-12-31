package main

import (
	"context"
	"testing"
)

// TestStartBackground: stop cancels the job and returns only once it has, so
// the store can be closed after it.
func TestStartBackground(t *testing.T) {
	started, stopped := make(chan struct{}), false
	stop := startBackground(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		stopped = true
	})
	<-started
	stop()
	if !stopped {
		t.Error("stop returned before the job")
	}
}
