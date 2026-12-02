//go:build !unix

package main

import (
	"context"
	"os"
	"syscall"
)

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

func isBrokenPipe(err error) bool {
	return false
}

type termSignals struct {
	winch chan os.Signal
	tstp  chan os.Signal
	cont  chan os.Signal
}

func watchTerminalSignals() *termSignals {
	return &termSignals{}
}

func (ts *termSignals) stop()                                     {}
func (ts *termSignals) suspendAndResume(ctx context.Context) bool { return true }
func (ts *termSignals) requeueWinch()                             {}
