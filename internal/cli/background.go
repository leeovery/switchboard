package cli

import (
	"image/color"
	"io"
	"regexp"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/leeovery/switchboard/internal/theme"
)

const (
	listenEvery = 5 * time.Millisecond
	// A terminal that answers late is kept raw this long, so its answer isn't
	// echoed into the shell once the terminal is put back.
	lateFor = 100 * time.Millisecond
)

// TerminalBackground asks for the background with OSC 11: nil if out has no
// terminal to ask, or it doesn't answer in time.
func TerminalBackground(out io.Writer) color.Color {
	if f, ok := out.(term.File); !ok || !term.IsTerminal(f.Fd()) {
		return nil
	}
	c, closeConsole, err := openConsole()
	if err != nil {
		logger.Debug("no terminal to ask its background", "error", err)
		return nil
	}
	defer closeConsole()
	return askBackground(c, theme.AnswerWithin)
}

type console interface {
	Foreground() bool
	Raw() (restore func(), err error)
	Write(p []byte) (int, error)
	// ReadNow returns none, and no error, if the terminal has sent nothing.
	ReadNow(p []byte) (int, error)
}

// Every terminal answers the device attributes asked after OSC 11, so one that
// doesn't answer OSC 11 is known at once.
func askBackground(c console, within time.Duration) color.Color {
	if !c.Foreground() {
		logger.Debug("in the background: the terminal isn't asked its background")
		return nil
	}
	restore, err := c.Raw()
	if err != nil {
		logger.Debug("the terminal can't be asked its background", "error", err)
		return nil
	}
	defer restore()
	if _, err := c.Write([]byte(ansi.RequestBackgroundColor + ansi.RequestPrimaryDeviceAttributes)); err != nil {
		logger.Debug("the terminal can't be asked its background", "error", err)
		return nil
	}
	heard, done, err := listen(c, nil, time.Now().Add(within))
	switch {
	case err != nil:
		logger.Debug("the terminal's answer can't be read", "error", err)
	case !done:
		logger.Debug("the terminal didn't say what its background is in time", "within", within)
		if _, _, err := listen(c, heard, time.Now().Add(lateFor)); err != nil {
			logger.Debug("the terminal's late answer can't be read", "error", err)
		}
	}
	return backgroundIn(heard)
}

func listen(c console, heard []byte, until time.Time) ([]byte, bool, error) {
	buf := make([]byte, 128)
	for {
		n, err := c.ReadNow(buf)
		heard = append(heard, buf[:n]...)
		switch {
		case err != nil:
			return heard, false, err
		case attributesAnswer.Match(heard):
			return heard, true, nil
		case !time.Now().Before(until):
			return heard, false, nil
		}
		time.Sleep(listenEvery)
	}
}

var (
	backgroundAnswer = regexp.MustCompile(`\x1b\]11;([^\x07\x1b]*)(?:\x07|\x1b\\)`)
	attributesAnswer = regexp.MustCompile(`\x1b\[\?[0-9;]*c`)
)

func backgroundIn(heard []byte) color.Color {
	m := backgroundAnswer.FindSubmatch(heard)
	if m == nil {
		return nil
	}
	return ansi.XParseColor(string(m[1]))
}
