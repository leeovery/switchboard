package logs

import (
	"context"
	"encoding"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/leeovery/switchboard/internal/redact"
)

// -07:00 rather than Z07:00, so UTC reads +00:00 and every line is alike.
const timeLayout = "2006-01-02T15:04:05.000-07:00"

func newHandler(w io.Writer, level slog.Leveler) slog.Handler {
	if w == nil {
		return slog.DiscardHandler
	}
	return redactor{next: slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: localTime})}
}

func localTime(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindTime {
		return slog.String(a.Key, a.Value.Time().Local().Format(timeLayout))
	}
	return a
}

// redactor catches a token that slips through: the rest of the code never logs one.
type redactor struct {
	next slog.Handler
}

func (r redactor) Enabled(ctx context.Context, level slog.Level) bool {
	return r.next.Enabled(ctx, level)
}

func (r redactor) Handle(ctx context.Context, rec slog.Record) error {
	clean := slog.NewRecord(rec.Time, rec.Level, redact.Text(rec.Message), rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactAttr(a))
		return true
	})
	return r.next.Handle(ctx, clean)
}

func (r redactor) WithAttrs(attrs []slog.Attr) slog.Handler {
	return redactor{next: r.next.WithAttrs(redactAttrs(attrs))}
}

func (r redactor) WithGroup(name string) slog.Handler {
	return redactor{next: r.next.WithGroup(name)}
}

func redactAttrs(attrs []slog.Attr) []slog.Attr {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = redactAttr(a)
	}
	return clean
}

func redactAttr(a slog.Attr) slog.Attr {
	if strings.EqualFold(a.Key, "authorization") {
		return slog.String(a.Key, redact.Placeholder)
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		v = slog.StringValue(redact.Text(v.String()))
	case slog.KindGroup:
		v = slog.GroupValue(redactAttrs(v.Group())...)
	case slog.KindAny:
		if v.Any() != nil {
			v = slog.StringValue(redact.Text(text(v.Any())))
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}

// text shows a value as slog's text handler would.
func text(v any) string {
	switch v := v.(type) {
	case []byte:
		return string(v)
	case encoding.TextMarshaler:
		if data, err := marshalText(v); err == nil {
			return string(data)
		}
	}
	return fmt.Sprintf("%+v", v)
}

// A MarshalText can panic, as on a nil pointer, and a record must never take the process down.
func marshalText(m encoding.TextMarshaler) (data []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("MarshalText panicked: %v", r)
		}
	}()
	return m.MarshalText()
}
