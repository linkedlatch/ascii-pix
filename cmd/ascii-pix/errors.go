package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"

	"ascii-pix/internal/ascii"
)

type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usageErrorf(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

type signalError struct{ sig os.Signal }

func (e *signalError) Error() string { return "stopped by " + e.sig.String() }

func exitCode(err error, w io.Writer) int {
	var uerr *usageError
	var serr *signalError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, &serr):
		if s, ok := serr.sig.(syscall.Signal); ok {
			return 128 + int(s)
		}
		return 1
	case errors.As(err, &uerr):
		fmt.Fprintf(w, "ascii-pix: %v\nRun 'ascii-pix --help' for usage.\n", err)
		return 2
	default:
		fmt.Fprintf(w, "ascii-pix: %v\n", cleanPathError(err))
		return 1
	}
}

func cleanPathError(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) && err.Error() == pe.Error() {
		return fmt.Errorf("%s: %w", pe.Path, pe.Err)
	}
	return err
}

func sizeHint(err error) error {
	if errors.Is(err, ascii.ErrOutputTooLarge) {
		return fmt.Errorf("%w; use a smaller --width or --height", err)
	}
	return err
}
