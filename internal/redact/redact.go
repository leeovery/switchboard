// Package redact hides secrets in what switchboard shows and logs: tokens it
// holds, anything shaped like a Claude token, and the parts of an address
// that can carry a key.
package redact

import (
	"net/url"
	"regexp"
	"strings"
)

const Placeholder = "[redacted]"

// Every Claude API key and OAuth token begins with it.
const TokenPrefix = "sk-ant-"

var tokenShaped = regexp.MustCompile(TokenPrefix + `[A-Za-z0-9_-]+`)

func HoldsToken(text string) bool {
	return tokenShaped.MatchString(text)
}

// HoldsSecret also takes any @ or ?, as a URL's credentials or query need one.
// It parses no URL, as the reader may parse otherwise: Node takes
// https:user:pass@host as userinfo, Go as opaque.
func HoldsSecret(value string) bool {
	return HoldsToken(value) || strings.ContainsAny(value, "@?")
}

func Text(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, Placeholder)
		}
	}
	// The pattern search allocates however long the text, and almost none holds a
	// token.
	if !strings.Contains(text, TokenPrefix) {
		return text
	}
	return tokenShaped.ReplaceAllString(text, Placeholder)
}

// URL hides an address's credentials, query and fragment, going by the text, as
// it may not parse. It looks for the last @ anywhere, as a password can hold a
// ? or a #.
func URL(address string) string {
	from := 0
	if i := strings.Index(address, "://"); i >= 0 {
		from = i + len("://")
	}
	shown, rest := address[:from], address[from:]
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		shown, rest = shown+Placeholder, rest[at:]
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i+1] + Placeholder
	}
	return shown + rest
}

// URLError hides the URL in a *url.Error, which quotes it whole, changing it in
// place. Call it before wrapping err: a wrap writes its text as it's made.
func URLError(err error) error {
	if failed, ok := err.(*url.Error); ok {
		failed.URL = URL(failed.URL)
	}
	return err
}
