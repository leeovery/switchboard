// Command capturetool draws a fixture of switchboard's dashboard with every
// seam faked: it never dials the router, probes, runs a process, or reads or
// writes the real config, state or tokens.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"

	"github.com/leeovery/switchboard/internal/capture"
	"github.com/leeovery/switchboard/internal/dashboard/watch"
	"github.com/leeovery/switchboard/internal/theme"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "capturetool:", err)
		os.Exit(1)
	}
}

type options struct {
	fixture, scenario string
	print, ansi       bool
	size              string
	theme             string
	// named are the frames to write: none is every one the directory keeps.
	frames string
	named  []string
}

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	o, err := parse(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case o.frames != "":
		return writeFrames(o, stdout)
	case o.scenario != "":
		return play(o, stdout, getenv)
	}
	f, err := capture.ByName(o.fixture)
	if err != nil {
		return fmt.Errorf("--fixture: %w", err)
	}
	t, err := themeOf(o.theme)
	if err != nil {
		return err
	}
	f = f.InTheme(t)
	if getenv("NO_COLOR") != "" {
		f = f.WithoutColour()
	}
	return draw(f, o, stdout)
}

func draw(f capture.Fixture, o options, out io.Writer) error {
	switch {
	case o.print:
		return printFrame(f, o, out)
	case f.Printout:
		return errors.New("a printout of usage prints once: --print draws it")
	default:
		return fullScreen(f.Model(), out, "full screen, it needs a terminal: --print draws without one")
	}
}

func play(o options, out io.Writer, getenv func(string) string) error {
	s, err := capture.ScenarioNamed(o.scenario)
	if err != nil {
		return fmt.Errorf("--scenario: %w", err)
	}
	t, err := themeOf(o.theme)
	if err != nil {
		return err
	}
	s = s.InTheme(t)
	if getenv("NO_COLOR") != "" {
		s = s.WithoutColour()
	}
	return fullScreen(s.Model(), out, "a scenario plays full screen: it needs a terminal")
}

// themeOf never looks in the themes directory, which is the user's: a theme is a
// built-in's slug or a file's path.
func themeOf(arg string) (theme.Theme, error) {
	if strings.ContainsRune(arg, filepath.Separator) || strings.HasSuffix(arg, ".theme") {
		t, err := theme.ReadFile(arg)
		if err != nil {
			return theme.Theme{}, fmt.Errorf("--theme %q doesn't load: %w", arg, err)
		}
		return t, nil
	}
	t, ok := theme.Builtin(arg)
	if !ok {
		var slugs []string
		for _, b := range theme.Builtins() {
			slugs = append(slugs, b.Slug)
		}
		return theme.Theme{}, fmt.Errorf("--theme %q names no built-in theme (built in: %s), nor a .theme file", arg, strings.Join(slugs, ", "))
	}
	return t, nil
}

// writeFrames ignores NO_COLOR, on purpose: frames are always in colour. A name
// with no fixture fails before any is written.
func writeFrames(o options, out io.Writer) error {
	names := o.named
	if len(names) == 0 {
		var err error
		if names, err = capture.FramesIn(o.frames); err != nil {
			return err
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("--frames: %s keeps no frames: name those to write after it", o.frames)
	}
	fixtures := make([]capture.Fixture, len(names))
	for i, name := range names {
		f, err := capture.ByName(name)
		if err != nil {
			return fmt.Errorf("--frames: %w", err)
		}
		fixtures[i] = f
	}
	for _, f := range fixtures {
		if err := f.WriteFrame(o.frames); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, "wrote", f.Name); err != nil {
			return fmt.Errorf("say what's written: %w", err)
		}
	}
	return nil
}

func parse(args []string, stderr io.Writer) (options, error) {
	var o options
	flags := flag.NewFlagSet("capturetool", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&o.fixture, "fixture", "", "the fixture to draw: "+strings.Join(capture.Names(), ", "))
	flags.StringVar(&o.scenario, "scenario", "", "the scenario to play, full screen, in real time: "+strings.Join(capture.ScenarioNames(), ", "))
	flags.StringVar(&o.theme, "theme", capture.FramesTheme, "the theme to draw it in: a built-in's slug, or the path of a .theme file")
	flags.BoolVar(&o.print, "print", false, "print its frame once, as text, rather than run it full screen")
	flags.StringVar(&o.size, "size", "", "with --print, the terminal's size as WxH, such as 160x34: the fixture's own unless given")
	flags.BoolVar(&o.ansi, "ansi", false, "with --print, print its colours too")
	flags.StringVar(&o.frames, "frames", "", "write into the directory given the frames named after it, or every frame it keeps, from their fixtures")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if o.frames != "" {
		return framesOnly(o, flags)
	}
	switch {
	case flags.NArg() > 0:
		return options{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case o.scenario != "" && o.fixture != "":
		return options{}, errors.New("--scenario and --fixture: name one")
	case o.scenario != "" && o.print:
		return options{}, errors.New("--print takes a fixture: a scenario plays in time, full screen")
	case !o.print && o.size != "":
		return options{}, errors.New("--size takes --print: full screen, the terminal gives the size")
	case !o.print && o.ansi:
		return options{}, errors.New("--ansi takes --print: full screen, the frame is drawn in colour")
	}
	return o, nil
}

func framesOnly(o options, flags *flag.FlagSet) (options, error) {
	var others []string
	flags.Visit(func(f *flag.Flag) {
		if f.Name != "frames" {
			others = append(others, "--"+f.Name)
		}
	})
	if len(others) > 0 {
		return options{}, fmt.Errorf("--frames takes the frames' names alone, not %s", strings.Join(others, ", "))
	}
	o.named = flags.Args()
	return o, nil
}

func printFrame(f capture.Fixture, o options, out io.Writer) error {
	size := f.Size
	if o.size != "" {
		var err error
		if size, err = parseSize(o.size); err != nil {
			return err
		}
	}
	frame := f.Frame(size)
	if !o.ansi {
		frame = capture.Plain(frame)
	}
	_, err := io.WriteString(out, frame)
	return err
}

func fullScreen(m tea.Model, out io.Writer, refusal string) error {
	if file, ok := out.(term.File); !ok || !term.IsTerminal(file.Fd()) {
		return errors.New(refusal)
	}
	_, err := tea.NewProgram(m, tea.WithOutput(out)).Run()
	// A scenario's dashboard has the terminal report its turns between light and dark, and
	// the next would be typed at the shell.
	_, _ = io.WriteString(out, ansi.ResetModeLightDark)
	if err != nil && !errors.Is(err, tea.ErrInterrupted) {
		return fmt.Errorf("run it full screen: %w", err)
	}
	return nil
}

func parseSize(s string) (watch.Size, error) {
	w, h, cut := strings.Cut(s, "x")
	width, wErr := strconv.Atoi(w)
	height, hErr := strconv.Atoi(h)
	if !cut || wErr != nil || hErr != nil || width < 1 || height < 1 {
		return watch.Size{}, fmt.Errorf("--size %q: give it as WxH, such as 160x34", s)
	}
	return watch.Size{Width: width, Height: height}, nil
}
