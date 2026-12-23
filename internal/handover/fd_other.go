//go:build !unix

package handover

import (
	"fmt"
	"os"
	"runtime"
)

func dupForExec(*os.File) (int, error) {
	return 0, fmt.Errorf("can't hand a listener over on %s", runtime.GOOS)
}

func listening(int) error {
	return fmt.Errorf("can't take a listener up on %s", runtime.GOOS)
}

func closeFD(int) {}

func keepFromExec(int) {}
