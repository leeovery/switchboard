package views

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/ledger"
)

var update = flag.Bool("update", false, "write the goldens of a day's digest, its head and a chunk of its rows, where none is kept of the versions written")

const goldenDay = "2026-10-08"

// goldenWorld is written out in full so no change to a generator moves it, and
// holds a value of every key of a digest and its parts. zoned are lines a
// change of time zone filed under another day. Times are in the zone the test
// sets.
func goldenWorld() (lines, zoned []ledger.Line) {
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 10, day, hour, minute, 0, 0, time.Local).UTC()
	}
	usage := func(write, read int) json.RawMessage {
		return fmt.Appendf(nil, `{"input_tokens":10,"cache_creation_input_tokens":%d,"cache_read_input_tokens":%d,`+
			`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":%[1]d},"output_tokens":300}`, write, read)
	}
	line := func(request, session string, at time.Time, model, account, reason string) ledger.Line {
		return ledger.Line{At: at, Request: request, Kind: ledger.KindMessage, Session: session, Model: model, Account: account, Reason: reason,
			Status: 200, Attempts: 1, TotalMS: 4000, Usage: usage(0, 90000)}
	}
	s0 := line("r0", "s", at(5, 10, 0), foldOpus, "work", "new")
	s0.Class, s0.Prompt = ledger.ClassMain, "p0"
	s1 := line("r1", "s", at(7, 10, 0), foldOpus, "work", "sticky")
	s1.Dir, s1.Project, s1.Name, s1.Class, s1.Prompt, s1.Usage = "/code/app", "/code/app", "deploy", ledger.ClassMain, "p1", usage(3000, 0)
	s1.Answer.Stop, s1.Answer.Tools = "tool_use", []string{"Read", "Edit"}
	s2 := line("r2", "s", at(7, 10, 5), foldHaiku, "work", "new")
	s2.Class, s2.AgentID, s2.Prompt = "subagent", "a1", "p1"
	o1 := line("o1", "o", at(7, 11, 0), foldSonnet, "side", "new")
	o1.Class, o1.Shape.InferenceGeo = ledger.ClassMain, "us"
	o3 := line("o3", "o", at(7, 11, 30), foldSonnet, "work", "moved: side hit its limit")
	o3.From, o3.Tried, o3.Class, o3.Usage = "side", []ledger.Tried{{Account: "side", Why: "hit its limit"}}, ledger.ClassMain, nil
	s3 := line("r3", "s", at(8, 9, 0), foldHaiku, "work", "sticky")
	s3.Class, s3.AgentID, s3.Prompt = "subagent", "a1", "p2"
	warm := line("r3w", "s", at(8, 9, 10), foldOpus, "work", "sticky")
	warm.Class, warm.Prompt = ledger.ClassMain, "p2"
	s4 := line("r4", "s", at(8, 9, 30), foldOpus, "side", "moved: work hit its limit")
	s4.From, s4.Tried, s4.Class, s4.Prompt, s4.Usage = "work", []ledger.Tried{{Account: "work", Why: "hit its limit"}}, ledger.ClassMain, "p2", usage(95000, 0)
	s5 := line("r5", "s", at(8, 9, 31), foldOpus, "side", "sticky")
	s5.Class, s5.Prompt = ledger.ClassMain, "p2"
	s6 := line("r6", "s", at(8, 23, 50), foldOpus, "side", "sticky")
	s6.Class, s6.Prompt, s6.TotalMS = ledger.ClassMain, "p3", (20 * time.Minute).Milliseconds()
	o2 := line("", "o", at(8, 12, 0), foldSonnet, "side", "sticky")
	o4 := line("o4", "o", at(8, 13, 0).Add(250*time.Millisecond), foldHaiku, "work", "sticky")
	first := int64(500)
	o4.Class, o4.AgentID, o4.Dir, o4.Project, o4.Name, o4.TotalMS, o4.FirstMS = "subagent", "a2", "/code/site/web", "/code/site", "review", 1500, &first
	o4.Answer.Stop, o4.Answer.Tools = "tool_use", []string{"Bash"}
	o4.Usage = json.RawMessage(`{"Input_Tokens":7,"cache_creation_input_tokens":1200,"cache_read_input_tokens":500,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":1000},"output_tokens":120,"server_tool_use":{"web_search_requests":2}}`)
	early := line("z1", "z", at(7, 23, 40), foldSonnet, "side", "new")
	late := line("z2", "z", at(9, 0, 20), foldSonnet, "side", "sticky")
	lines, zoned = []ledger.Line{s0, s1, s2, o1, o3, s3, warm, s4, s5, o2, o4, s6}, []ledger.Line{early, late}
	for _, ls := range [][]ledger.Line{lines, zoned} {
		for i := range ls {
			limited(&ls[i])
		}
	}
	return lines, zoned
}

func limited(l *ledger.Line) {
	read := l.At.Add(time.Duration(l.TotalMS) * time.Millisecond)
	if l.FirstMS != nil {
		read = l.At.Add(time.Duration(*l.FirstMS) * time.Millisecond)
	}
	through := func(from time.Time, length time.Duration) string {
		return strconv.FormatFloat(float64(read.Sub(from))/float64(length), 'f', 4, 64)
	}
	five, week := read.Truncate(5*time.Hour), time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	weekEnds := strconv.FormatInt(week.AddDate(0, 0, 7).Unix(), 10)
	l.Limits = map[string]string{
		"5h-utilization": through(five, 5*time.Hour), "5h-reset": strconv.FormatInt(five.Add(5*time.Hour).Unix(), 10), "5h-status": "allowed",
		"7d-utilization": through(week, 7*24*time.Hour), "7d-reset": weekEnds,
	}
	if l.Model == foldSonnet {
		l.Limits["7d_sonnet-utilization"], l.Limits["7d_sonnet-reset"] = through(week, 14*24*time.Hour), weekEnds
	}
}

// A change to how a state or part is stored needs a new DigestVersion, or
// digests already written are read wrongly. Remove the old golden by hand.
func TestADigestIsEncodedAsTheGoldenOfItsVersionsHoldsIt(t *testing.T) {
	zone := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = zone })
	keptGolden{
		file: "digest", what: "a digest", version: DigestVersion, test: "TestADigestIsEncodedAsTheGoldenOfItsVersionsHoldsIt", envelope: envelopeOf,
		bump: "DigestVersion where how a session's state is stored, or the working behind it, changed, or the ledger's digestVersion where its envelope did",
	}.check(t, goldenDigest(t))
}

type keptGolden struct {
	file, what, test, bump string
	version                int
	envelope               func(t *testing.T, kept []byte) int
}

func (g keptGolden) check(t *testing.T, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", fmt.Sprintf("%s-v%d.json", g.file, g.version))
	kept, err := os.ReadFile(path)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		t.Fatal(err)
	}
	write := "go test ./internal/views -run " + g.test + " -update"
	switch {
	case bytes.Equal(got, kept):
	case *update && (missing || g.envelope(t, kept) != g.envelope(t, got)):
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	case *update:
		t.Fatalf("%s holds %s of version %d of the envelope written: bump %s, rather than write it again", path, g.what, g.version, g.bump)
	case missing:
		t.Fatalf("no golden of %s of version %d is kept at %s: write it with %s", g.what, g.version, path, write)
	default:
		t.Errorf("%s of %s is written\n%s\nwant, as %s holds it\n%s\nbump %s, then write the new version's golden with %s",
			g.what, goldenDay, got, path, kept, g.bump, write)
	}
}

type golden struct {
	Digest json.RawMessage            `json:"digest"`
	Parts  map[string]json.RawMessage `json:"parts"`
	Times  map[string]json.RawMessage `json:"times"`
}

// Only o's last request names a pool, so o's entry holds its states apart and
// s's keeps the form from before pools.
func goldenDigest(t *testing.T) []byte {
	t.Helper()
	lines, zoned := goldenWorld()
	lines[slices.IndexFunc(lines, func(l ledger.Line) bool { return l.Request == "o4" })].Pool = "q7mt"
	c := goldenChain(t, lines, map[string][]ledger.Line{goldenDay: zoned})
	data, err := os.ReadFile(c.digestPath(goldenDay))
	if err != nil {
		t.Fatal(err)
	}
	g := golden{Digest: gunzipped(t, data)}
	g.Parts, g.Times = c.partsOf(goldenDay, g.Digest)
	plain, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return indented(t, plain)
}

func goldenChain(t *testing.T, lines []ledger.Line, zoned map[string][]ledger.Line) *digestChain {
	t.Helper()
	c := newDigestChain(t, "the golden world", 0, lines)
	for date, filed := range zoned {
		c.file(date, filed...)
	}
	c.digestDayByDay(func(LedgerDay) {})
	return c
}

func indented(t *testing.T, plain []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := json.Indent(&b, plain, "", "  "); err != nil {
		t.Fatal(err)
	}
	return append(b.Bytes(), '\n')
}

func (c *digestChain) partsOf(date string, digest json.RawMessage) (parts, times map[string]json.RawMessage) {
	c.t.Helper()
	type member struct {
		Offset int64 `json:"offset"`
		Length int64 `json:"length"`
	}
	type pointing struct {
		Part *struct {
			member
			Times *member `json:"times"`
		} `json:"part"`
	}
	var entries struct {
		Sessions map[string]struct {
			pointing
			Apart []pointing `json:"apart"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(digest, &entries); err != nil {
		c.t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(ledger.Dir(c.state), "parts-"+date+".gz"))
	if err != nil {
		c.t.Fatal(err)
	}
	inflated := func(m member) json.RawMessage { return gunzipped(c.t, file[m.Offset:m.Offset+m.Length]) }
	parts, times = make(map[string]json.RawMessage), make(map[string]json.RawMessage)
	read := func(key string, p pointing) {
		if p.Part == nil {
			return
		}
		parts[key] = inflated(p.Part.member)
		if p.Part.Times != nil {
			times[key] = inflated(*p.Part.Times)
		}
	}
	for id, e := range entries.Sessions {
		read(id, e.pointing)
		for i, p := range e.Apart {
			read(partKeyOf(id, i), p)
		}
	}
	return parts, times
}

func partKeyOf(id string, i int) string {
	return fmt.Sprintf("%s apart %d", id, i+1)
}

func envelopeOf(t *testing.T, kept []byte) int {
	t.Helper()
	var g struct {
		Digest struct {
			Version int `json:"version"`
		} `json:"digest"`
	}
	if err := json.Unmarshal(kept, &g); err != nil {
		t.Fatal(err)
	}
	return g.Digest.Version
}
