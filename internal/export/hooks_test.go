package export

import "io"

func WithLooked(e Exporter, looked func(date string)) Exporter {
	e.looked = looked
	return e
}

func WithSnapshotsTo(e Exporter, wrap func(io.Writer) io.Writer) Exporter {
	e.wrap = wrap
	return e
}
