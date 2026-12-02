//go:build unix

package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

func shutdownSignals() []os.Signal {
	signal.Ignore(syscall.SIGPIPE)
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

func isBrokenPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}

type termSignals struct {
	winch chan os.Signal
	tstp  chan os.Signal
	cont  chan os.Signal
}

func watchTerminalSignals() *termSignals {
	ts := &termSignals{
		winch: make(chan os.Signal, 1),
		tstp:  make(chan os.Signal, 1),
		cont:  make(chan os.Signal, 1),
	}
	signal.Notify(ts.winch, syscall.SIGWINCH)
	signal.Notify(ts.tstp, syscall.SIGTSTP)
	signal.Notify(ts.cont, syscall.SIGCONT)
	return ts
}

func (ts *termSignals) stop() {
	signal.Stop(ts.winch)
	signal.Stop(ts.tstp)
	signal.Stop(ts.cont)
}

func (ts *termSignals) suspendAndResume(ctx context.Context) bool {
	for len(ts.cont) > 0 {
		<-ts.cont
	}
	_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
	select {
	case <-ts.cont:
		ts.requeueWinch()
		return true
	case <-ctx.Done():
		return false
	}
}

func (ts *termSignals) requeueWinch() {
	select {
	case ts.winch <- syscall.SIGWINCH:
	default:
	}
}
