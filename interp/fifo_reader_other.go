// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build !darwin

package interp

import (
	"context"
	"io"
	"os"
)

// fifoReader is only needed on Darwin.
func fifoReader(ctx context.Context, r io.Reader) io.Reader { return r }

func openProcSubstFIFO(path string, flags int, mode os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flags, mode)
}
