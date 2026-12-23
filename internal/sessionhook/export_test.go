package sessionhook

import "testing"

func SetReadFile(t testing.TB, read func(string) ([]byte, error)) {
	t.Helper()
	was := readFile
	readFile = read
	t.Cleanup(func() { readFile = was })
}
