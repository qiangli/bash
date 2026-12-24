// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build unix && !darwin

package interp

import "os"

// fifoHold is only needed on Darwin; elsewhere an interrupted open of a FIFO
// does not lose a peer that has already arrived.
type fifoHold struct{}

func newFIFOHold(path string, write bool) (*fifoHold, error) { return nil, nil }

func (h *fifoHold) open(mode int) (*os.File, error) { return nil, os.ErrInvalid }
func (h *fifoHold) commandEnded()                   {}
func (h *fifoHold) cleanup()                        {}
