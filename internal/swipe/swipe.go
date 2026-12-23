// Package swipe reads which way the Mac scrolls.
package swipe

import (
	"bytes"
	"context"
	"time"
)

// The zero Direction is Natural, macOS's default.
type Direction int

const (
	// Natural: fingers down on the trackpad reach a terminal as the wheel turned up.
	Natural Direction = iota
	// Traditional: fingers down reach a terminal as the wheel turned down.
	Traditional
)

const (
	readTimeout = 2 * time.Second
	// A program defaults leaves running can hold its output open.
	waitDelay = 500 * time.Millisecond
)

type Runner func(ctx context.Context) ([]byte, error)

// Read is Natural if run is nil. run gets readTimeout less waitDelay, so the
// read and the wait for its output end within readTimeout.
func Read(ctx context.Context, run Runner) Direction {
	if run == nil {
		return Natural
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout-waitDelay)
	defer cancel()
	return Parse(run(ctx))
}

// defaults exits non-zero if the setting is missing, which means natural.
func Parse(out []byte, err error) Direction {
	if err == nil && string(bytes.TrimSpace(out)) == "0" {
		return Traditional
	}
	return Natural
}

func (d Direction) String() string {
	if d == Traditional {
		return "traditional"
	}
	return "natural"
}

// way and the result are -1 for up and 1 for down, way as the terminal reports
// the wheel.
func (d Direction) Fingers(way int) int {
	if d == Natural {
		return -way
	}
	return way
}
