package prose

import (
	"cmp"
	"strings"
)

// Asker words the name an asker is stored under, as "side requests" for "side_requests".
func Asker(stored string) string {
	return strings.ReplaceAll(stored, "_", " ")
}

var worthKinds = map[string]string{
	"cache_read":  "re-reading",
	"cache_write": "cache writes",
	"output":      "output",
	"input":       "new input",
	"web_search":  "web searches",
}

// WorthKind words what a worth went on, from the name it has in history's JSON.
func WorthKind(name string) string {
	return cmp.Or(worthKinds[name], name)
}
