//go:build !unix

package shell

import (
	"context"
	"fmt"
	"runtime"
)

func Run(context.Context, string, []string, []string) ([]byte, error) {
	return nil, fmt.Errorf("can't ask a login shell on %s", runtime.GOOS)
}
