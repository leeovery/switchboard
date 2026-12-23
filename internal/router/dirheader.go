package router

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/leeovery/switchboard/internal/ledger"
)

// EncodeDir percent-encodes only what a header can't carry: control characters,
// as a newline would end the header's line in ANTHROPIC_CUSTOM_HEADERS; bytes
// past ASCII; spaces at either end, which would be trimmed; and the percent
// sign.
func EncodeDir(dir string) string {
	var b strings.Builder
	for i := range len(dir) {
		c := dir[i]
		edge := i == 0 || i == len(dir)-1
		if c < ' ' || c > '~' || c == '%' || (c == ' ' && edge) {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func dirOf(h http.Header) string {
	return ledger.LineDir(DecodeDir(h.Get(DirHeader)))
}

func projectOf(h http.Header) string {
	return ledger.LineProject(DecodeDir(h.Get(ProjectHeader)))
}

func nameOf(h http.Header) string {
	return ledger.LineName(DecodeDir(h.Get(NameHeader)))
}

// DecodeDir also decodes ProjectHeader and NameHeader values. It returns "" for
// one that doesn't decode, which run never sends.
func DecodeDir(value string) string {
	dir, err := url.PathUnescape(value)
	if err != nil {
		return ""
	}
	return dir
}
