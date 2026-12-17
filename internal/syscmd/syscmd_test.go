package syscmd

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestExecRunCapturesOutput(t *testing.T) {
	out, stderr, err := (Exec{}).Run(context.Background(), "", "/bin/echo", "hi")
	if err != nil || strings.TrimSpace(string(out)) != "hi" || len(stderr) != 0 {
		t.Fatalf("got out=%q stderr=%q err=%v", out, stderr, err)
	}
}

func TestExecRunReturnsExitError(t *testing.T) {
	_, stderr, err := (Exec{}).Run(context.Background(), "", "sh", "-c", "echo boom >&2; exit 3")
	if err == nil || !strings.Contains(string(stderr), "boom") {
		t.Fatalf("got stderr=%q err=%v", stderr, err)
	}
}

func TestExecRunInteractiveExitError(t *testing.T) {
	err := (Exec{}).RunInteractive(context.Background(), "", nil, "sh", "-c", "exit 3")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestExecStartBackgroundStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := (Exec{}).StartBackground(ctx, "", "sh", "-c", "sleep 30")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := p.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done did not close")
	}
}
