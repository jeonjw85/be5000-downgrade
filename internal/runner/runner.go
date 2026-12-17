package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/tftp"
	"github.com/jeonjw85/be5000-downgrade/internal/ui"
)

type Stage int

const (
	Stage1     Stage = 1
	Stage2     Stage = 2
	Stage3     Stage = 3
	Stage4Xmir Stage = 4
)

type Deps struct {
	Events       <-chan tftp.Event
	SetTarget    func(stage int, path string)
	BreakFW      string
	TargetFW     string
	CheckReady   func(ctx context.Context) bool
	StopServers  func() error
	RunXmir      func(ctx context.Context) error
	Out, ErrOut  io.Writer
	Lang         i18n.Lang
	Cut1, Cut2   time.Duration
	ReadyTimeout time.Duration
	Tick, Poll   time.Duration
	Wait         func(ctx context.Context, d time.Duration) error
	WaitEnter    func(ctx context.Context) error
}

func defaultWait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func defaultWaitEnter(ctx context.Context) error {
	ch := make(chan error, 1)
	go func() {
		_, err := bufio.NewReader(os.Stdin).ReadString('\n')
		ch <- err
	}()
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run executes the requested stages in order. single means the user asked for
// one stage only; stage 1/2 then wait for Enter before returning.
func Run(ctx context.Context, stages []Stage, single bool, deps Deps) error {
	if deps.Out == nil {
		deps.Out = io.Discard
	}
	if deps.ErrOut == nil {
		deps.ErrOut = io.Discard
	}
	if deps.Lang == "" {
		deps.Lang = i18n.LangEn
	}
	if deps.Cut1 == 0 {
		deps.Cut1 = 12 * time.Second
	}
	if deps.Cut2 == 0 {
		deps.Cut2 = 5 * time.Second
	}
	if deps.ReadyTimeout == 0 {
		deps.ReadyTimeout = 8 * time.Minute
	}
	if deps.Tick == 0 {
		deps.Tick = time.Second
	}
	if deps.Poll == 0 {
		deps.Poll = 2 * time.Second
	}
	if deps.Wait == nil {
		deps.Wait = defaultWait
	}
	if deps.WaitEnter == nil {
		deps.WaitEnter = defaultWaitEnter
	}

	sleep := func(ctx context.Context, d time.Duration) error {
		if err := deps.Wait(ctx, d); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}

	waitDone := func(ctx context.Context, stage Stage) error {
		for {
			select {
			case ev, ok := <-deps.Events:
				if !ok {
					return errors.New("event channel closed before transfer completed")
				}
				if ev.Stage != int(stage) {
					continue
				}
				switch ev.Kind {
				case tftp.EventStarted:
					remote := "?"
					if ev.Remote != nil {
						remote = ev.Remote.String()
					}
					ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("tftp.serving", remote, ev.Filename))
				case tftp.EventProgress:
					ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("tftp.progress", ev.Sent, ev.Total, ev.Rate))
				case tftp.EventDone:
					ui.Fprintln(deps.Out, ui.StyleGreen, deps.Lang.T("tftp.transferDone", ev.Total))
					return nil
				case tftp.EventFailed:
					ui.Fprintln(deps.Out, ui.StyleRed, deps.Lang.T("stage.transferFailed", ev.Err))
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	for _, stage := range stages {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch stage {
		case Stage1, Stage2:
			cut := deps.Cut1
			banner := "stage.stage1Banner"
			if stage == Stage2 {
				cut = deps.Cut2
				banner = "stage.stage2Banner"
			}
			if deps.SetTarget != nil {
				deps.SetTarget(int(stage), deps.BreakFW)
			}
			ui.Fprintln(deps.Out, ui.StyleCyan, deps.Lang.T(banner, cut.String()))
			ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("stage.recoverEntry"))
			ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("stage.waitingRRQ", int(stage)))
			if err := waitDone(ctx, stage); err != nil {
				return err
			}
			var elapsed time.Duration
			for elapsed < cut {
				step := deps.Tick
				if step <= 0 {
					step = time.Second
				}
				if elapsed+step > cut {
					step = cut - elapsed
				}
				if err := sleep(ctx, step); err != nil {
					return err
				}
				elapsed += step
				ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("stage.countdown", int(elapsed.Seconds()), int(cut.Seconds())))
			}
			ui.Fprintln(deps.Out, ui.StyleAlert, deps.Lang.T("stage.alertUnplug"))
			if single {
				ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("stage.cutDone"))
			} else {
				ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("stage.nextStagePrompt", int(stage)))
			}
			if err := deps.WaitEnter(ctx); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
		case Stage3:
			if deps.SetTarget != nil {
				deps.SetTarget(int(Stage3), deps.TargetFW)
			}
			ui.Fprintln(deps.Out, ui.StyleCyan, deps.Lang.T("stage.stage3Banner"))
			ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("stage.waitingRRQ", int(Stage3)))
			if err := waitDone(ctx, Stage3); err != nil {
				return err
			}
			ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("stage.keepPower"))
			ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("stage.powerCyclePrompt"))
			if err := deps.WaitEnter(ctx); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
			attempts := 0
			warned := false
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				ready := false
				if deps.CheckReady != nil {
					ready = deps.CheckReady(ctx)
				}
				if ready {
					ui.Fprintln(deps.Out, ui.StyleGreen, deps.Lang.T("stage.readyOK"))
					break
				}
				if err := sleep(ctx, deps.Poll); err != nil {
					return err
				}
				attempts++
				elapsed := time.Duration(attempts) * deps.Poll
				ui.Fprintln(deps.Out, ui.StylePlain, deps.Lang.T("stage.waitingReady", elapsed.Round(time.Second).String()))
				if !warned && elapsed >= deps.ReadyTimeout {
					ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("stage.readyTimeout"))
					warned = true
				}
			}
			if deps.StopServers != nil {
				if err := deps.StopServers(); err != nil {
					return err
				}
			}
		case Stage4Xmir:
			ui.Fprintln(deps.Out, ui.StyleCyan, deps.Lang.T("stage.xmirBanner"))
			ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("xmir.webHint"))
			ui.Fprintln(deps.Out, ui.StyleYellow, deps.Lang.T("stage.xmirGatePrompt"))
			if err := deps.WaitEnter(ctx); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return err
			}
			if deps.RunXmir == nil {
				return errors.New("xmir stage selected but no xmir runner configured")
			}
			if err := deps.RunXmir(ctx); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown stage: %d", stage)
		}
	}
	return nil
}
