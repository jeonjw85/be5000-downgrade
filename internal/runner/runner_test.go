package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/tftp"
)

type targetCall struct {
	stage int
	path  string
}

func baseDeps(events chan tftp.Event, out *bytes.Buffer) Deps {
	return Deps{
		Events: events,
		Out:    out,
		ErrOut: out,
		Lang:   i18n.LangEn,
		SetTarget: func(stage int, path string) {
		},
		BreakFW:  "break.bin",
		TargetFW: "target.bin",
		Wait: func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		},
		WaitEnter: func(ctx context.Context) error { return nil },
	}
}

func TestStage1And2CountdownAlerts(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	var targets []targetCall
	deps.SetTarget = func(stage int, path string) { targets = append(targets, targetCall{stage, path}) }
	var waits []time.Duration
	deps.Wait = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	if err := Run(context.Background(), []Stage{Stage1, Stage2}, false, deps); err != nil {
		t.Fatal(err)
	}
	wantTargets := []targetCall{{1, "break.bin"}, {2, "break.bin"}}
	if len(targets) != 2 || targets[0] != wantTargets[0] || targets[1] != wantTargets[1] {
		t.Fatalf("targets = %v", targets)
	}
	if n := strings.Count(out.String(), "UNPLUG THE POWER NOW"); n != 2 {
		t.Fatalf("alert count = %d, output:\n%s", n, out.String())
	}
	var sum time.Duration
	for _, w := range waits {
		sum += w
	}
	if sum != 17*time.Second {
		t.Fatalf("wait sum = %v, want 17s", sum)
	}
}

func TestFailedTransferDoesNotAdvanceStage(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventFailed, Stage: 1, Err: errors.New("timeout")}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	var targets []targetCall
	deps.SetTarget = func(stage int, path string) { targets = append(targets, targetCall{stage, path}) }
	if err := Run(context.Background(), []Stage{Stage1, Stage2}, false, deps); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].stage != 1 || targets[1].stage != 2 {
		t.Fatalf("targets = %v", targets)
	}
	if !strings.Contains(out.String(), "TFTP transfer failed") {
		t.Fatalf("missing failure message:\n%s", out.String())
	}
}

func TestSingleStageWaitsEnter(t *testing.T) {
	events := make(chan tftp.Event, 1)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	enters := 0
	deps.WaitEnter = func(ctx context.Context) error { enters++; return nil }
	if err := Run(context.Background(), []Stage{Stage1}, true, deps); err != nil {
		t.Fatal(err)
	}
	if enters != 1 {
		t.Fatalf("WaitEnter calls = %d", enters)
	}
	if !strings.Contains(out.String(), "press Enter") {
		t.Fatalf("missing enter prompt:\n%s", out.String())
	}
}

func TestStage3TimeoutKeepsWaitingAndCallsStopServers(t *testing.T) {
	events := make(chan tftp.Event, 1)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	deps.ReadyTimeout = 4 * time.Second
	deps.Poll = 2 * time.Second
	checks := 0
	deps.CheckReady = func(ctx context.Context) bool {
		checks++
		return checks >= 5
	}
	stopCalls := 0
	deps.StopServers = func() error { stopCalls++; return nil }
	if err := Run(context.Background(), []Stage{Stage3}, true, deps); err != nil {
		t.Fatal(err)
	}
	if checks != 5 || stopCalls != 1 {
		t.Fatalf("checks=%d stopCalls=%d", checks, stopCalls)
	}
	if n := strings.Count(out.String(), "No response from 192.168.31.1 yet"); n != 1 {
		t.Fatalf("timeout warning count = %d, output:\n%s", n, out.String())
	}
	if !strings.Contains(out.String(), "Do NOT unplug") || !strings.Contains(out.String(), "Blue blinking") {
		t.Fatalf("missing keep-power message:\n%s", out.String())
	}
}

func TestStage3CancelReturnsErrorWithoutStopServers(t *testing.T) {
	events := make(chan tftp.Event, 1)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	ctx, cancel := context.WithCancel(context.Background())
	deps.Poll = 2 * time.Second
	deps.CheckReady = func(ctx context.Context) bool { return false }
	deps.Wait = func(ctx context.Context, d time.Duration) error {
		cancel()
		return context.Canceled
	}
	stopCalls := 0
	deps.StopServers = func() error { stopCalls++; return nil }
	err := Run(ctx, []Stage{Stage3}, true, deps)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if stopCalls != 0 {
		t.Fatalf("StopServers called %d times", stopCalls)
	}
}

func TestXmirStageRunsOnlyWhenListed(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	deps.CheckReady = func(ctx context.Context) bool { return true }
	deps.StopServers = func() error { return nil }
	xmirCalls := 0
	deps.RunXmir = func(ctx context.Context) error { xmirCalls++; return nil }
	if err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3}, false, deps); err != nil {
		t.Fatal(err)
	}
	if xmirCalls != 0 {
		t.Fatalf("RunXmir called without stage 4")
	}

	events2 := make(chan tftp.Event, 4)
	events2 <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events2 <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	events2 <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	deps2 := baseDeps(events2, &out)
	deps2.CheckReady = func(ctx context.Context) bool { return true }
	var order []string
	deps2.StopServers = func() error { order = append(order, "stop"); return nil }
	sentinel := errors.New("xmir failed")
	deps2.RunXmir = func(ctx context.Context) error {
		order = append(order, "xmir")
		return sentinel
	}
	err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3, Stage4Xmir}, false, deps2)
	if !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want sentinel", err)
	}
	if len(order) != 2 || order[0] != "stop" || order[1] != "xmir" {
		t.Fatalf("order = %v", order)
	}
}

func TestTargetsUseCorrectFirmware(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	deps.CheckReady = func(ctx context.Context) bool { return true }
	deps.StopServers = func() error { return nil }
	deps.RunXmir = func(ctx context.Context) error { return nil }
	var targets []targetCall
	deps.SetTarget = func(stage int, path string) { targets = append(targets, targetCall{stage, path}) }
	if err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3, Stage4Xmir}, false, deps); err != nil {
		t.Fatal(err)
	}
	want := []targetCall{{1, "break.bin"}, {2, "break.bin"}, {3, "target.bin"}}
	if len(targets) != len(want) {
		t.Fatalf("targets = %v", targets)
	}
	for i := range want {
		if targets[i] != want[i] {
			t.Fatalf("targets = %v, want %v", targets, want)
		}
	}
}

func TestTransferProgressRendered(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventStarted, Stage: 1, Filename: "C0A81F01.img", Total: 1000}
	events <- tftp.Event{Kind: tftp.EventProgress, Stage: 1, Sent: 512, Total: 1000, Rate: 1.5}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1, Sent: 1000, Total: 1000}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	if err := Run(context.Background(), []Stage{Stage1}, true, deps); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"TFTP request from", "Transferring: 512 / 1000 bytes (1.50 MB/s)", "TFTP transfer complete"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in output:\n%s", want, got)
		}
	}
}

func TestVisualCuesForCriticalEvents(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1, Total: 30152712}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2, Total: 30152712}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3, Total: 31069192}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	deps.CheckReady = func(ctx context.Context) bool { return true }
	deps.StopServers = func() error { return nil }
	if err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3}, false, deps); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if n := strings.Count(got, "✅ TFTP transfer complete"); n != 3 {
		t.Fatalf("green check transfer complete count = %d, output:\n%s", n, got)
	}
	if n := strings.Count(got, "🚨"); n != 2 {
		t.Fatalf("alert icon count = %d, output:\n%s", n, got)
	}
	if !strings.Contains(got, "🔵") || !strings.Contains(got, "╔") {
		t.Fatalf("missing strong alert/keep-power cues:\n%s", got)
	}
}

func TestStage3WaitsForUserPowerCycle(t *testing.T) {
	events := make(chan tftp.Event, 1)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3, Total: 31069192}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	var order []string
	deps.WaitEnter = func(ctx context.Context) error {
		order = append(order, "enter")
		return nil
	}
	deps.CheckReady = func(ctx context.Context) bool {
		order = append(order, "check")
		return true
	}
	deps.StopServers = func() error { order = append(order, "stop"); return nil }
	if err := Run(context.Background(), []Stage{Stage3}, true, deps); err != nil {
		t.Fatal(err)
	}
	if len(order) < 3 || order[0] != "enter" || order[1] != "check" || order[2] != "stop" {
		t.Fatalf("order = %v, want enter -> check -> stop", order)
	}
	got := out.String()
	for _, want := range []string{"Do NOT unplug the power yet", "unplug the power, plug it back in to reboot", "press Enter"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in output:\n%s", want, got)
		}
	}
}

func TestEnterGateBetweenStages(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	var order []string
	deps.SetTarget = func(stage int, path string) { order = append(order, fmt.Sprintf("target%d", stage)) }
	deps.WaitEnter = func(ctx context.Context) error { order = append(order, "enter"); return nil }
	deps.CheckReady = func(ctx context.Context) bool { order = append(order, "check"); return true }
	deps.StopServers = func() error { order = append(order, "stop"); return nil }
	if err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3}, false, deps); err != nil {
		t.Fatal(err)
	}
	want := []string{"target1", "enter", "target2", "enter", "target3", "enter", "check", "stop"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
	if !strings.Contains(out.String(), "press Enter") {
		t.Fatalf("missing Enter prompt in output:\n%s", out.String())
	}
}

func TestXmirGateWaitsEnterBeforeRunXmir(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	var order []string
	deps.WaitEnter = func(ctx context.Context) error { order = append(order, "enter"); return nil }
	deps.CheckReady = func(ctx context.Context) bool { return true }
	deps.StopServers = func() error { order = append(order, "stop"); return nil }
	deps.RunXmir = func(ctx context.Context) error { order = append(order, "xmir"); return nil }
	if err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3, Stage4Xmir}, false, deps); err != nil {
		t.Fatal(err)
	}
	if len(order) < 3 {
		t.Fatalf("order = %v", order)
	}
	tail := order[len(order)-3:]
	want := []string{"stop", "enter", "xmir"}
	for i := range want {
		if tail[i] != want[i] {
			t.Fatalf("order tail = %v, want %v (full %v)", tail, want, order)
		}
	}
	if !strings.Contains(out.String(), "http://192.168.31.1") {
		t.Fatalf("missing xmir web setup hint before gate:\n%s", out.String())
	}
}

func TestNextStagePromptKeepsPowerOffUntilEnter(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 3}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	deps.CheckReady = func(ctx context.Context) bool { return true }
	deps.StopServers = func() error { return nil }
	gate1 := ""
	calls := 0
	deps.WaitEnter = func(ctx context.Context) error {
		calls++
		if calls == 1 {
			gate1 = out.String()
		}
		return nil
	}
	if err := Run(context.Background(), []Stage{Stage1, Stage2, Stage3}, false, deps); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("WaitEnter calls = %d, want 3", calls)
	}
	if strings.Contains(gate1, "holding Reset") {
		t.Fatalf("prompt before Enter tells the user to reconnect the router too early:\n%s", gate1)
	}
	if !strings.Contains(gate1, "power unplugged") || !strings.Contains(gate1, "press Enter") {
		t.Fatalf("prompt before Enter should leave the router off until Enter:\n%s", gate1)
	}
	final := out.String()
	if !strings.Contains(final, "Stage 2:") || strings.Count(final, "Release Reset") == 1 {
		t.Fatalf("stage 2 recovery instructions missing after Enter:\n%s", final)
	}
}

func TestBannerUsesConfiguredCutDurations(t *testing.T) {
	events := make(chan tftp.Event, 4)
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 1}
	events <- tftp.Event{Kind: tftp.EventDone, Stage: 2}
	var out bytes.Buffer
	deps := baseDeps(events, &out)
	deps.Cut1 = 3 * time.Second
	deps.Cut2 = 1500 * time.Millisecond
	if err := Run(context.Background(), []Stage{Stage1, Stage2}, false, deps); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "cut power at 3s") || !strings.Contains(got, "cut power at 1.5s") {
		t.Fatalf("banners do not use configured durations:\n%s", got)
	}
}
