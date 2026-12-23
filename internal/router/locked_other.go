//go:build !darwin

package router

func locked(string) bool {
	return false
}
