// Package linescan reads lines as bufio.Scanner does, but passes over and
// counts a line too long to hold, where a bufio.Scanner stops for good.
package linescan

import (
	"bufio"
	"bytes"
	"io"
)

type Scanner struct {
	lines   *bufio.Scanner
	most    int
	passing bool
	long    int
}

// New's Scanner holds lines of up to most bytes, the line ending included.
func New(r io.Reader, most int) *Scanner {
	s := &Scanner{lines: bufio.NewScanner(r), most: most}
	s.lines.Buffer(nil, most)
	s.lines.Split(s.split)
	return s
}

func (s *Scanner) Scan() bool {
	return s.lines.Scan()
}

// Bytes is the line without its ending, valid until the next Scan.
func (s *Scanner) Bytes() []byte {
	return s.lines.Bytes()
}

func (s *Scanner) Err() error {
	return s.lines.Err()
}

func (s *Scanner) Long() int {
	return s.long
}

// What follows a passed line is split in the same call: at EOF, as a
// decompressed stream's last data is, no call follows one that gives no line.
// ScanLines gives an unended last line, which can still be too long.
func (s *Scanner) split(data []byte, atEOF bool) (int, []byte, error) {
	passed := 0
	if s.passing {
		end := bytes.IndexByte(data, '\n')
		if end < 0 {
			return len(data), nil, nil
		}
		s.passing, passed = false, end+1
	}
	rest := data[passed:]
	advance, line, err := bufio.ScanLines(rest, atEOF)
	if ended := advance > 0 && rest[advance-1] == '\n'; !ended && len(rest) >= s.most {
		s.passing = true
		s.long++
		return len(data), nil, nil
	}
	return passed + advance, line, err
}
