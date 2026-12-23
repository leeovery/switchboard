//go:build !darwin

package launch

// Only macOS's processes are read.
func (ProcessTable) Process(int) (Process, bool) {
	return Process{}, false
}

func (ProcessTable) Environ(int) ([]string, bool) {
	return nil, false
}
