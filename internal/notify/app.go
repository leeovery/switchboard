package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/filelock"
)

const (
	appName        = "Switchboard.app"
	executable     = "Contents/MacOS/Switchboard"
	sumName        = "." + appName + ".sum"
	stagingPattern = "." + appName + ".new-*"
	// Without registering with Launch Services, macOS refuses the app's
	// notifications without asking the user.
	lsregister      = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	registerTimeout = 10 * time.Second
	lockName        = "." + appName + ".lock"
	lockWait        = 30 * time.Second
	lockPoll        = 100 * time.Millisecond
	// A little past the 300 seconds the app gives the user to answer.
	askWait = 310 * time.Second
)

type app struct {
	zipped []byte
	ask    time.Duration
	rename func(oldpath, newpath string) error

	// exe is "" if the app couldn't be written out and registered.
	started atomic.Bool
	readied chan struct{}
	exe     string
}

func newApp(zipped []byte) *app {
	if len(zipped) == 0 {
		return nil
	}
	return &app{zipped: zipped, ask: askWait, rename: os.Rename, readied: make(chan struct{})}
}

// The app is readied once a process, under the first caller's context: cut
// short, that's never retried. "" means there's no app to post through.
func (d Desktop) ready(ctx context.Context) (string, error) {
	a := d.app
	if a == nil {
		return "", nil
	}
	if a.started.CompareAndSwap(false, true) {
		exe, err := d.readyApp(ctx, a)
		a.exe = exe
		close(a.readied)
		if err != nil {
			return "", err
		}
	}
	select {
	case <-a.readied:
		return a.exe, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// readyApp waits for the answer to macOS's question, so the first post comes
// after it.
func (d Desktop) readyApp(ctx context.Context, a *app) (string, error) {
	exe, err := d.writeOut(ctx, a)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		logger.Warn("can't write out the notifications' app, so notifications are posted through osascript", "error", err)
		return "", nil
	}
	return exe, d.authorize(ctx, exe, a.ask)
}

// writeOut registers even an app already there: Launch Services can lose one,
// as when its database is reset.
func (d Desktop) writeOut(ctx context.Context, a *app) (string, error) {
	path, err := d.appPath()
	if err != nil {
		return "", err
	}
	unlock, err := lockBeside(ctx, path, d.lockWait)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := sweep(filepath.Dir(path)); err != nil {
		return "", err
	}
	if err := writeApp(a.zipped, path, a.rename); err != nil {
		return "", err
	}
	if err := d.launchServices(ctx, "-f", path); err != nil {
		return "", fmt.Errorf("register %s with Launch Services: %w", path, err)
	}
	return filepath.Join(path, executable), nil
}

func (d Desktop) authorize(ctx context.Context, exe string, wait time.Duration) error {
	asking, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	err := d.run(asking, d.env, exe, "--authorize")
	switch {
	case err == nil || notAllowedBy(err):
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case asking.Err() != nil:
		err = fmt.Errorf("not answered within %s: %w", wait, err)
	}
	logger.Warn("can't ask macOS whether Switchboard may post notifications; posting through its app all the same", "error", err)
	return nil
}

func (d Desktop) Uninstall(ctx context.Context) error {
	if d.goos != "darwin" {
		return nil
	}
	path, err := d.appPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	unlock, err := lockBeside(ctx, path, d.lockWait)
	if err != nil {
		return fmt.Errorf("remove the notifications' app: %w", err)
	}
	errs := d.remove(ctx, path)
	unlock()
	if err := errors.Join(append(errs, removeFile(lockPath(path)))...); err != nil {
		return fmt.Errorf("remove the notifications' app: %w", err)
	}
	return nil
}

func (d Desktop) remove(ctx context.Context, path string) []error {
	errs := []error{sweep(filepath.Dir(path))}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		if err := d.launchServices(ctx, "-u", path); err != nil {
			errs = append(errs, fmt.Errorf("unregister %s from Launch Services: %w", path, err))
		}
	}
	return append(errs, os.RemoveAll(path), removeFile(sumPath(path)))
}

func removeFile(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (d Desktop) launchServices(ctx context.Context, flag, path string) error {
	ctx, cancel := context.WithTimeout(ctx, registerTimeout)
	defer cancel()
	return d.run(ctx, d.env, lsregister, flag, path)
}

func lockBeside(ctx context.Context, path string, wait time.Duration) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("make the notifications' app's directory: %w", err)
	}
	lock := lockPath(path)
	deadline := time.Now().Add(wait)
	for ctx.Err() == nil {
		unlock, taken, err := filelock.TryTake(lock)
		switch {
		case err != nil:
			return nil, fmt.Errorf("lock the notifications' app: %w", err)
		case taken:
			return unlock, nil
		case !time.Now().Before(deadline):
			return nil, fmt.Errorf("another switchboard held the notifications' app's lock, %s, past %s", lock, wait)
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(lockPoll, time.Until(deadline))):
		}
	}
	return nil, fmt.Errorf("wait for the notifications' app's lock: %w", ctx.Err())
}

// sweep needs the lock held, so that no other writer is mid-write.
func sweep(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("look for what writes of the notifications' app cut short left: %w", err)
	}
	for _, e := range entries {
		// Match fails only on a malformed pattern, which stagingPattern isn't.
		if left, _ := filepath.Match(stagingPattern, e.Name()); !left {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return fmt.Errorf("remove what a write of the notifications' app cut short left: %w", err)
		}
	}
	return nil
}

// writeApp never writes into the app there, which may be running: it renames it
// out and the new one in. path's directory must exist.
func writeApp(zipped []byte, path string, rename func(oldpath, newpath string) error) error {
	sum := sumOf(zipped)
	if current(path, sum) {
		return nil
	}
	staging, err := os.MkdirTemp(filepath.Dir(path), stagingPattern)
	if err != nil {
		return fmt.Errorf("make a folder to unzip the notifications' app in: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()
	if err := unzip(zipped, staging); err != nil {
		return err
	}
	if err := swapIn(filepath.Join(staging, appName), path, filepath.Join(staging, "old"), rename); err != nil {
		return err
	}
	if err := atomicfile.Write(sumPath(path), []byte(sum+"\n"), 0o644); err != nil {
		return fmt.Errorf("note which notifications' app is written out: %w", err)
	}
	return nil
}

func swapIn(fresh, path, aside string, rename func(oldpath, newpath string) error) error {
	err := rename(path, aside)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("move the notifications' app there out of the way: %w", err)
	}
	movedAside := err == nil
	if err := rename(fresh, path); err != nil {
		err = fmt.Errorf("put the notifications' app in place: %w", err)
		if movedAside {
			if back := rename(aside, path); back != nil {
				err = errors.Join(err, fmt.Errorf("put the one there back: %w", back))
			}
		}
		return err
	}
	return nil
}

func current(path, sum string) bool {
	held, err := os.ReadFile(sumPath(path))
	return err == nil && strings.TrimSpace(string(held)) == sum && runnable(filepath.Join(path, executable))
}

func sumPath(path string) string {
	return filepath.Join(filepath.Dir(path), sumName)
}

func lockPath(path string) string {
	return filepath.Join(filepath.Dir(path), lockName)
}

func sumOf(zipped []byte) string {
	sum := sha256.Sum256(zipped)
	return hex.EncodeToString(sum[:])
}
