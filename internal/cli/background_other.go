//go:build !unix

package cli

import (
	"fmt"
	"runtime"
)

func openConsole() (console, func(), error) {
	return nil, nil, fmt.Errorf("no terminal to ask on %s", runtime.GOOS)
}
