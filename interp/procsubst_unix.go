// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build unix

package interp

import (
	"fmt"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
)

type procSubstFIFO struct {
	fifoPath string
	hold     *fifoHold // nil where the kernel does not need it
}

// newProcSubstPipe creates the FIFO backing one process substitution.
//
// We can't atomically create a random unused temporary FIFO. Similar to
// [os.CreateTemp], keep trying new random paths until one does not exist.
// We use a uint64 because a uint32 easily runs into retries.
func (r *Runner) newProcSubstPipe(substWrites bool) (procSubstPipe, error) {
	var path string
	try := 0
	for {
		path = filepath.Join(r.tempDir, fifoNamePrefix+strconv.FormatUint(mathrand.Uint64(), 16))
		err := mkfifo(path, 0o666)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return nil, fmt.Errorf("cannot create fifo: %v", err)
		}
		if try++; try > 100 {
			return nil, fmt.Errorf("giving up at creating fifo: %v", err)
		}
	}
	hold, err := newFIFOHold(path, substWrites)
	if err != nil {
		os.Remove(path)
		return nil, fmt.Errorf("cannot open fifo: %v", err)
	}
	return &procSubstFIFO{fifoPath: path, hold: hold}, nil
}

func (f *procSubstFIFO) path() string { return f.fifoPath }

// The substitution's end of the FIFO is opened as Bash opens it: blocking,
// paired by the kernel with whichever peer opens the other end — an external
// command or the shell's own redirection alike.

func (f *procSubstFIFO) openWriter() (*os.File, error) {
	if f.hold != nil {
		return f.hold.open(os.O_WRONLY)
	}
	return os.OpenFile(f.fifoPath, os.O_WRONLY, 0)
}

func (f *procSubstFIFO) openReader() (*os.File, error) {
	if f.hold != nil {
		return f.hold.open(os.O_RDONLY)
	}
	return os.OpenFile(f.fifoPath, os.O_RDONLY, 0)
}

func (f *procSubstFIFO) commandEnded() {
	if f.hold != nil {
		f.hold.commandEnded()
	}
}

func (f *procSubstFIFO) cleanup() {
	if f.hold != nil {
		f.hold.cleanup()
		return
	}
	os.Remove(f.fifoPath)
}
