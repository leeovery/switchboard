package dashboard

import "github.com/leeovery/switchboard/internal/status"

func windowNamed(m status.Moment, key string) status.WindowName {
	if w, ok := m.Window(key); ok {
		return w
	}
	return status.WindowName{Key: key, Label: key, Name: m.NameOf(key)}
}

func labelsOf(m status.Moment) func(key string) string {
	return func(key string) string { return windowNamed(m, key).Label }
}
