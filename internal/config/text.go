package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

type kind int

const (
	blank kind = iota
	comment
	accountHeader
	header
	primaryKey
	content
	// A line inside a multi-line string, whatever it looks like.
	inString
)

var (
	accountHeaderLine = regexp.MustCompile(`^\[\[\s*(?:account|"account"|'account')\s*\]\]\s*(?:#.*)?$`)
	primaryKeyLine    = regexp.MustCompile(`^(?:primary|"primary"|'primary')\s*=`)
	primeHeaderLine   = regexp.MustCompile(`^\[\s*(?:prime|"prime"|'prime')\s*\]\s*(?:#.*)?$`)
	poolHeaderLine    = regexp.MustCompile(`^\[\[\s*(?:pool|"pool"|'pool')\s*\]\]\s*(?:#.*)?$`)
	keyLead           = regexp.MustCompile(`^([A-Za-z0-9_-]+|"[^"]*"|'[^']*')(\s*)=`)
	multilineOpening  = regexp.MustCompile(`^[^=]*=\s*("""|''')(.*)$`)
)

type document struct {
	lines []string
	kinds []kind
	bom   string
	// "\r\n" only if every line ends so; else "\n", any "\r" kept in its line.
	eol string
}

const byteOrderMark = "\uFEFF"

func newDocument(text string) document {
	d := document{eol: "\n"}
	if rest, ok := strings.CutPrefix(text, byteOrderMark); ok {
		d.bom, text = byteOrderMark, rest
	}
	if crlf := strings.Count(text, "\r\n"); crlf > 0 && crlf == strings.Count(text, "\n") {
		d.eol, text = "\r\n", strings.ReplaceAll(text, "\r\n", "\n")
	}
	lines := strings.Split(text, "\n")
	last := len(lines) - 1
	switch {
	case lines[last] == "":
		lines = lines[:last]
	case last > 0 && strings.HasSuffix(lines[last-1], "\r") && !strings.HasSuffix(lines[last], "\r"):
		// text() ends every line, so a last line with no ending takes the previous
		// line's "\r".
		lines[last] += "\r"
	}
	return d.of(lines)
}

func (d document) of(lines []string) document {
	return document{lines: lines, kinds: scan(lines), bom: d.bom, eol: d.eol}
}

func (d document) text() string {
	if len(d.lines) == 0 {
		return d.bom
	}
	return d.bom + strings.Join(d.lines, d.eol) + d.eol
}

func scan(lines []string) []kind {
	kinds := make([]kind, len(lines))
	var open string
	for i, line := range lines {
		text := strings.TrimSpace(line)
		if open != "" {
			kinds[i] = inString
			if closes(open, text) {
				open = ""
			}
			continue
		}
		kinds[i] = classify(text)
		if kinds[i] == content || kinds[i] == primaryKey {
			open = opens(text)
		}
	}
	return kinds
}

func classify(text string) kind {
	switch {
	case text == "":
		return blank
	case strings.HasPrefix(text, "#"):
		return comment
	case accountHeaderLine.MatchString(text):
		return accountHeader
	case strings.HasPrefix(text, "["):
		return header
	case primaryKeyLine.MatchString(text):
		return primaryKey
	}
	return content
}

func opens(text string) string {
	m := multilineOpening.FindStringSubmatch(text)
	if m == nil || closes(m[1], m[2]) {
		return ""
	}
	return m[1]
}

func closes(quote, text string) bool {
	return closing(text, quote) >= 0
}

func closing(text, quote string) int {
	if quote[0] == '\'' {
		return strings.Index(text, quote)
	}
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\\':
			i++
		case strings.HasPrefix(text[i:], quote):
			return i
		}
	}
	return -1
}

type span struct {
	start, end int
}

// From the comments above the header to the comments below the last key, but
// not those directly above the next header: they're the next table's.
func (d document) accounts() []span {
	var tables []span
	for i, k := range d.kinds {
		if k == accountHeader {
			tables = append(tables, d.table(i))
		}
	}
	return tables
}

func (d document) pools() []span {
	var tables []span
	for i, k := range d.kinds {
		if k == header && poolHeaderLine.MatchString(strings.TrimSpace(d.lines[i])) {
			tables = append(tables, d.table(i))
		}
	}
	return tables
}

func (d document) table(h int) span {
	next := d.nextTable(h)
	end := d.keysEnd(span{start: h, end: next})
	for end < next && d.kinds[end] == comment {
		end++
	}
	return span{start: d.commentsAbove(h), end: end}
}

func (d document) keysEnd(s span) int {
	end := s.start
	for i := s.start; i < s.end; i++ {
		if d.kinds[i] != blank && d.kinds[i] != comment {
			end = i + 1
		}
	}
	return end
}

func (d document) nextTable(h int) int {
	for i := h + 1; i < len(d.kinds); i++ {
		if d.kinds[i] == header || d.kinds[i] == accountHeader {
			return d.commentsAbove(i)
		}
	}
	return len(d.kinds)
}

func (d document) commentsAbove(i int) int {
	for i > 0 && d.kinds[i-1] == comment {
		i--
	}
	return i
}

func (d document) linesOf(k kind, s span) []int {
	var found []int
	for i := s.start; i < s.end; i++ {
		if d.kinds[i] == k {
			found = append(found, i)
		}
	}
	return found
}

func (d document) newAccountAt() int {
	if tables := d.accounts(); len(tables) > 0 {
		return tables[len(tables)-1].end
	}
	if i := slices.Index(d.kinds, header); i >= 0 {
		return d.commentsAbove(i)
	}
	return len(d.kinds)
}

func (d document) newPoolAt() int {
	if tables := d.pools(); len(tables) > 0 {
		return tables[len(tables)-1].end
	}
	return d.newAccountAt()
}

func (d document) insert(at int, lines []string) document {
	var inserted []string
	if at > 0 && d.kinds[at-1] != blank {
		inserted = append(inserted, "")
	}
	inserted = append(inserted, lines...)
	if at < len(d.kinds) && d.kinds[at] != blank {
		inserted = append(inserted, "")
	}
	return d.put(at, inserted...)
}

func (d document) put(at int, lines ...string) document {
	return d.of(slices.Concat(d.lines[:at], d.endedAt(at, lines), d.lines[at:]))
}

func (d document) endedAt(at int, lines []string) []string {
	neighbour := at - 1
	if at == 0 {
		neighbour = 0
	}
	if neighbour >= len(d.lines) || !strings.HasSuffix(d.lines[neighbour], "\r") {
		return lines
	}
	ended := make([]string, len(lines))
	for i, line := range lines {
		ended[i] = line + "\r"
	}
	return ended
}

func (d document) replaced(i int, line string) document {
	lines := slices.Clone(d.lines)
	lines[i] = line
	return d.of(lines)
}

func (d document) withPrimeDay(day string) document {
	h := d.header(primeHeaderLine)
	switch {
	case h < 0 && day == "":
		return d
	case h < 0:
		return d.insert(len(d.lines), []string{"[prime]", "day = " + quote(day)})
	}
	table := span{start: h + 1, end: d.nextTable(h)}
	i := d.keyAt(table, "day")
	switch {
	case day == "":
		return d.withKey(table, "day", "")
	case i >= 0:
		return d.replaced(i, withValue(d.lines[i], quote(day)))
	}
	return d.put(h+1, "day = "+quote(day))
}

func (d document) withKey(s span, key, value string) document {
	i := d.keyAt(s, key)
	switch {
	case i >= 0 && value == "":
		return d.without([]int{i})
	case i >= 0:
		return d.replaced(i, withValue(d.lines[i], value))
	case value == "":
		return d
	}
	return d.putKey(s, key, value)
}

func (d document) putKey(s span, key, value string) document {
	return d.put(d.keysEnd(s), d.keyIndent(s)+fmt.Sprintf("%-*s = %s", d.keyWidth(s), key, value))
}

func (d document) keyWidth(s span) int {
	width := -1
	for i := s.start; i < s.end; i++ {
		lead := keyLead.FindStringSubmatch(strings.TrimSpace(d.lines[i]))
		if d.kinds[i] != content && d.kinds[i] != primaryKey || lead == nil {
			continue
		}
		switch padded := len(lead[1]) + len(lead[2]) - 1; {
		case width < 0:
			width = padded
		case padded != width:
			return 0
		}
	}
	return max(width, 0)
}

func (d document) keyIndent(s span) string {
	for i := s.start; i < s.end; i++ {
		if d.kinds[i] == content || d.kinds[i] == primaryKey {
			return d.lines[i][:len(d.lines[i])-len(strings.TrimLeft(d.lines[i], " \t"))]
		}
	}
	return ""
}

func (d document) keyAt(s span, key string) int {
	quoted := regexp.QuoteMeta(key)
	line := regexp.MustCompile(`^(?:` + quoted + `|"` + quoted + `"|'` + quoted + `')\s*=`)
	for i := s.start; i < s.end; i++ {
		if d.kinds[i] == content && line.MatchString(strings.TrimSpace(d.lines[i])) {
			return i
		}
	}
	return -1
}

func withValue(line, value string) string {
	key, given, _ := strings.Cut(line, "=")
	start := len(given) - len(strings.TrimLeft(given, " \t"))
	end := valueEnd(given[start:])
	if end < 0 {
		set := strings.TrimRight(key, " \t") + " = " + value
		if strings.HasSuffix(line, "\r") {
			set += "\r"
		}
		return set
	}
	return key + "=" + given[:start] + value + given[start+end:]
}

const (
	accountIDMark = "# do not edit: links the account to its history"
	poolIDMark    = "# do not edit: links the pool to its history"
)

func (d document) withIDsMarked() document {
	for _, tables := range []struct {
		spans []span
		mark  string
	}{{d.accounts(), accountIDMark}, {d.pools(), poolIDMark}} {
		for _, s := range tables.spans {
			if i := d.keyAt(s, "id"); i >= 0 {
				d = d.replaced(i, markedLine(d.lines[i], tables.mark))
			}
		}
	}
	return d
}

// A line with anything after its value is left, so a user's comment stays.
func markedLine(line, mark string) string {
	body, cr := strings.CutSuffix(line, "\r")
	_, given, _ := strings.Cut(body, "=")
	value := strings.TrimLeft(given, " \t")
	end := valueEnd(value)
	if end <= 0 || strings.TrimSpace(value[end:]) != "" {
		return line
	}
	body = strings.TrimRight(body, " \t") + "  " + mark
	if cr {
		body += "\r"
	}
	return body
}

// -1 for an inline table.
func valueEnd(text string) int {
	switch {
	case strings.HasPrefix(text, `"`), strings.HasPrefix(text, `'`):
		return stringEnd(text)
	case strings.HasPrefix(text, "["):
		return arrayEnd(text)
	case strings.HasPrefix(text, "{"):
		return -1
	}
	if end := strings.IndexAny(text, " \t\r#"); end >= 0 {
		return end
	}
	return len(text)
}

// -1 for an array that doesn't end on the line, or has a comment in it.
func arrayEnd(text string) int {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '"', '\'':
			end := stringEnd(text[i:])
			if end < 0 {
				return -1
			}
			i += end - 1
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return i + 1
			}
		case '#':
			return -1
		}
	}
	return -1
}

// -1 if it doesn't end on the line. TOML reads one or two quotes just before a
// closing triple as part of the string.
func stringEnd(text string) int {
	quote := text[:1]
	if triple := strings.Repeat(quote, 3); strings.HasPrefix(text, triple) {
		quote = triple
	}
	at := closing(text[len(quote):], quote)
	if at < 0 {
		return -1
	}
	end := 2*len(quote) + at
	for own := 0; len(quote) == 3 && own < 2 && end < len(text) && text[end] == quote[0]; own++ {
		end++
	}
	return end
}

func (d document) header(pattern *regexp.Regexp) int {
	for i, k := range d.kinds {
		if k == header && pattern.MatchString(strings.TrimSpace(d.lines[i])) {
			return i
		}
	}
	return -1
}

func (d document) without(drop []int) document {
	var kept []string
	for i, line := range d.lines {
		if !slices.Contains(drop, i) {
			kept = append(kept, line)
		}
	}
	return d.of(kept)
}

func (d document) cut(s span) document {
	left := d.of(slices.Concat(d.lines[:s.start], d.lines[s.end:]))
	before, after := s.start, s.start
	for before > 0 && left.kinds[before-1] == blank {
		before--
	}
	for after < len(left.kinds) && left.kinds[after] == blank {
		after++
	}
	switch {
	case after == len(left.lines):
		return d.of(left.lines[:before])
	case before == 0:
		return d.of(left.lines[after:])
	case before < s.start:
		return d.of(slices.Delete(left.lines, s.start, after))
	}
	return left
}

func (a NewAccount) lines() []string {
	return tableLines("[[account]]", [][2]string{
		{"id", quote(a.ID)},
		{"label", written(a.Label)},
		{"pool", written(a.Pool)},
		{"plan", written(a.Plan)},
		{"primary", writtenTrue(a.Primary)},
	})
}

func (p NewPool) lines() []string {
	return tableLines("[[pool]]", [][2]string{
		{"id", quote(p.ID)},
		{"label", written(p.Label)},
		{"dirs", writtenDirs(p.Dirs)},
	})
}

func tableLines(header string, keys [][2]string) []string {
	keys = slices.DeleteFunc(slices.Clone(keys), func(kv [2]string) bool { return kv[1] == "" })
	width := 0
	for _, kv := range keys {
		width = max(width, len(kv[0]))
	}
	lines := []string{header}
	for _, kv := range keys {
		lines = append(lines, fmt.Sprintf("%-*s = %s", width, kv[0], kv[1]))
	}
	return lines
}

func writtenTrue(b bool) string {
	if !b {
		return ""
	}
	return "true"
}

// "" for none, which withKey takes to mean the key goes.
func writtenDirs(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	quoted := make([]string, len(dirs))
	for i, dir := range dirs {
		quoted[i] = quote(dir)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// "" for "", which withKey takes to mean the key goes.
func written(s string) string {
	if s == "" {
		return ""
	}
	return quote(s)
}

// "" for 0, which withKey takes to mean the key goes. It's the file's form,
// not words, so it isn't prose's to write.
func writtenFloat(x float64) string {
	var b strings.Builder
	if x == 0 || toml.NewEncoder(&b).Encode(struct {
		X float64 `toml:"x"`
	}{x}) != nil {
		return ""
	}
	_, value, _ := strings.Cut(strings.TrimSpace(b.String()), " = ")
	return value
}

func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
