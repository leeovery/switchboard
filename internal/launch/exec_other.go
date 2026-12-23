//go:build !unix

package launch

import (
	"fmt"
	"runtime"
)

func Exec(string, []string, []string) error {
	return fmt.Errorf("can't hand this process over to another on %s", runtime.GOOS)
}
