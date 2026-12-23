//go:build !darwin

package backdrop

func dropTyped(uintptr) error {
	return nil
}
