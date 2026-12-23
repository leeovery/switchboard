package ledger

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/leeovery/switchboard/internal/atomicfile"
	"github.com/leeovery/switchboard/internal/dayfile"
)

const (
	// Raise it when the head or an entry is kept differently: digests of another version read as
	// outdated and are built again. The states and parts have their builder's own version.
	digestVersion              = 3
	digestPrefix, digestSuffix = "digest-", ".json.gz"
	// The most a digest or a day head inflates to, so one made by hand is never read whole into
	// memory: a busy day's runs to a few megabytes. Raising it means raising digestVersion and
	// logdayVersion too, or a day once written as too large stays so.
	storedMax = 64 << 20
)

// An oversized day's version is negated, so a release that knows nothing of them reads it as
// another version, not as a day of no sessions.
func envelopeOf(version int, oversized bool) int {
	if oversized {
		return -version
	}
	return version
}

func digestFile(dir, date string) string {
	return filepath.Join(dir, digestPrefix+date+digestSuffix)
}

// nil if there's none, or it can't be looked at.
func (d days) digestInfo(date string) fs.FileInfo {
	info, err := os.Stat(digestFile(d.files.Dir, date))
	if err != nil {
		return nil
	}
	return info
}

// A digest is derived and disposable: the day's lines are the truth. It counts only while
// digestGrounds.stands says so: a reader otherwise reads the lines, slower, for the same answer.
// Each session's state is folded onto its state on an earlier day, so entries rest on earlier days.
type Digest struct {
	Head     DigestHead
	Sessions map[string]DigestEntry
	// The day's sessions inflate past storedMax, so none are kept, nor parts. It's written so the
	// day isn't tried again at every start; RestsOn is then what they'd have rested on.
	Oversized bool
	RestsOn   map[string]int
}

// Body is the version of the states and parts, their builder's. SummaryLines is the Lines of the
// summary it was built against. Early and Late count lines that arrived before the day began or
// after it ended, as a change of time zone files them. PartsSize is 0 if the day has no parts file.
type DigestHead struct {
	Body         int
	Day          string
	Start, End   time.Time
	SummaryLines int
	Lines        int
	Early, Late  int
	PartsSize    int64
}

// RestsOn gives each day the state was folded from, this one too, with its summary's Lines then.
// Pools covers every one of those days. State is the builder's own JSON, never read here. Apart is
// set only for a session routed in more than one pool: its state in each, in pool order.
type DigestEntry struct {
	RestsOn map[string]int
	Pools   []string
	State   json.RawMessage
	Part    *PartRef
	Apart   []PoolState
}

// Folded from the session's lines in one pool alone, onto its state in that pool before them.
type PoolState struct {
	Pools []string
	State json.RawMessage
	Part  *PartRef
}

// On is the date of the state the part was folded onto, "" for none: a session's parts chain back
// through it. Times is nil if the part has none.
type PartRef struct {
	On string
	Member
	Times *Member
}

// The file's JSON. Sessions must stay the last field: digestHeadIn reads the head by stopping at
// it. From and To are nanoseconds since the Unix epoch.
type storedDigest struct {
	Version      int                    `json:"version"`
	Body         int                    `json:"body"`
	Day          string                 `json:"day"`
	From         int64                  `json:"from"`
	To           int64                  `json:"to"`
	SummaryLines int                    `json:"summary_lines,omitzero"`
	Lines        int                    `json:"lines,omitzero"`
	Early        int                    `json:"early,omitzero"`
	Late         int                    `json:"late,omitzero"`
	PartsSize    int64                  `json:"parts_size,omitzero"`
	RestsOn      map[string]int         `json:"rests_on,omitzero"`
	Sessions     map[string]storedEntry `json:"sessions,omitzero"`
}

type storedEntry struct {
	RestsOn map[string]int    `json:"rests_on,omitzero"`
	Pools   []string          `json:"pools,omitempty"`
	State   json.RawMessage   `json:"state,omitempty"`
	Part    *storedPart       `json:"part,omitzero"`
	Apart   []storedPoolState `json:"apart,omitempty"`
}

type storedPoolState struct {
	Pools []string        `json:"pools,omitempty"`
	State json.RawMessage `json:"state,omitempty"`
	Part  *storedPart     `json:"part,omitzero"`
}

type storedPart struct {
	On string `json:"on,omitzero"`
	storedMember
	Times *storedMember `json:"times,omitempty"`
}

func storedOf(digest Digest) storedDigest {
	h := digest.Head
	return storedDigest{
		Version: envelopeOf(digestVersion, digest.Oversized), Body: h.Body, Day: h.Day, From: h.Start.UnixNano(), To: h.End.UnixNano(),
		SummaryLines: h.SummaryLines, Lines: h.Lines, Early: h.Early, Late: h.Late, PartsSize: h.PartsSize, RestsOn: digest.RestsOn,
		Sessions: entriesAs(digest.Sessions, DigestEntry.stored),
	}
}

func (s storedDigest) digest() Digest {
	return Digest{
		Head: DigestHead{
			Body: s.Body, Day: s.Day, Start: time.Unix(0, s.From), End: time.Unix(0, s.To),
			SummaryLines: s.SummaryLines, Lines: s.Lines, Early: s.Early, Late: s.Late, PartsSize: s.PartsSize,
		},
		Sessions: entriesAs(s.Sessions, storedEntry.entry), Oversized: s.oversized(), RestsOn: s.RestsOn,
	}
}

func (s storedDigest) oversized() bool {
	return s.Version == envelopeOf(digestVersion, true)
}

func (e DigestEntry) stored() storedEntry {
	return storedEntry{RestsOn: e.RestsOn, Pools: StoredPools(e.Pools), State: e.State, Part: e.Part.stored(), Apart: listAs(e.Apart, PoolState.stored)}
}

func (e storedEntry) entry() DigestEntry {
	return DigestEntry{RestsOn: e.RestsOn, Pools: RecordedPools(e.Pools), State: e.State, Part: e.Part.ref(), Apart: listAs(e.Apart, storedPoolState.state)}
}

func (s PoolState) stored() storedPoolState {
	return storedPoolState{Pools: StoredPools(s.Pools), State: s.State, Part: s.Part.stored()}
}

func (s storedPoolState) state() PoolState {
	return PoolState{Pools: RecordedPools(s.Pools), State: s.State, Part: s.Part.ref()}
}

func (r *PartRef) stored() *storedPart {
	if r == nil {
		return nil
	}
	p := &storedPart{On: r.On, storedMember: r.Member.stored()}
	if r.Times != nil {
		times := r.Times.stored()
		p.Times = &times
	}
	return p
}

func (p *storedPart) ref() *PartRef {
	if p == nil {
		return nil
	}
	r := &PartRef{On: p.On, Member: p.member()}
	if p.Times != nil {
		times := p.Times.member()
		r.Times = &times
	}
	return r
}

// nil stays nil.
func entriesAs[From, To any](entries map[string]From, as func(From) To) map[string]To {
	if entries == nil {
		return nil
	}
	converted := make(map[string]To, len(entries))
	for id, e := range entries {
		converted[id] = as(e)
	}
	return converted
}

// nil stays nil.
func listAs[From, To any](list []From, as func(From) To) []To {
	if list == nil {
		return nil
	}
	converted := make([]To, len(list))
	for i, e := range list {
		converted[i] = as(e)
	}
	return converted
}

// The parts are written before the digest. If a build stops between the two, the old digest's
// PartsSize or CRCs don't match the new parts, so the day is due again. errStoredTooLarge means
// nothing was written.
func (d days) writeDigest(digest Digest, parts map[stateKey]builtPart) (Digest, error) {
	date := digest.Head.Day
	if _, _, ok := dayfile.Day(date); !ok {
		return Digest{}, fmt.Errorf("digest of %q: not a date", date)
	}
	file, refs := partsFileOf(parts)
	digest = digest.pointedAt(refs, int64(len(file)))
	data, err := gzippedJSON(storedOf(digest), d.storedMost())
	if err != nil {
		return Digest{}, fmt.Errorf("digest of %s: %w", date, err)
	}
	if err := d.writeParts(date, file); err != nil {
		return Digest{}, fmt.Errorf("parts of %s: %w", date, err)
	}
	return digest, atomicfile.Write(digestFile(d.files.Dir, date), data, 0o600)
}

// refs without a state's part leaves it pointing at none.
func (d Digest) pointedAt(refs map[stateKey]PartRef, size int64) Digest {
	d.Head.PartsSize = size
	d.Sessions = maps.Clone(d.Sessions)
	for id, e := range d.Sessions {
		e.Part = refAt(refs, stateKey{id: id})
		e.Apart = slices.Clone(e.Apart)
		for i := range e.Apart {
			e.Apart[i].Part = refAt(refs, stateKey{id: id, apart: i + 1})
		}
		d.Sessions[id] = e
	}
	return d
}

func refAt(refs map[stateKey]PartRef, key stateKey) *PartRef {
	ref, ok := refs[key]
	if !ok {
		return nil
	}
	return &ref
}

func gzippedJSON(v any, most int64) ([]byte, error) {
	var data bytes.Buffer
	w := gzip.NewWriter(&data)
	enc := json.NewEncoder(&boundedWriter{to: w, most: most})
	enc.SetEscapeHTML(false)
	if err := errors.Join(enc.Encode(v), w.Close()); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

type boundedWriter struct {
	to          io.Writer
	most, given int64
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if w.given += int64(len(p)); w.given > w.most {
		return 0, tooLargeFor(w.most)
	}
	return w.to.Write(p)
}

var errNotTheDaysDigest = errors.New("not the day's digest")

var errDigestOutdated = errors.New("a digest of another version")

// It fails with fs.ErrNotExist, errDigestOutdated or errNotTheDaysDigest. The head is judged first,
// so another version's entries are never read.
func (d days) digest(date string, body int) (Digest, error) {
	return d.digestRead(date, body, digestHeadIn, storedIn[storedDigest](d.storedMost()))
}

// A file damaged after its head still gives the head.
func (d days) digestHead(date string, body int) (DigestHead, error) {
	digest, err := d.digestRead(date, body, digestHeadIn)
	return digest.Head, err
}

func (d days) digestRead(date string, body int, reads ...func(io.Reader) (storedDigest, error)) (Digest, error) {
	stored, err := storedRead(digestFile(d.files.Dir, date), func(s storedDigest, err error) error { return s.judged(date, body, err) }, reads...)
	if err != nil {
		return Digest{}, err
	}
	return stored.digest(), nil
}

// Each read starts from the file's beginning, and is judged before the next.
func storedRead[S any](path string, judged func(S, error) error, reads ...func(io.Reader) (S, error)) (S, error) {
	var stored S
	file, err := os.Open(path)
	if err != nil {
		return stored, err
	}
	defer func() { _ = file.Close() }()
	for _, read := range reads {
		_, err := file.Seek(0, io.SeekStart)
		if err == nil {
			stored, err = read(file)
		}
		if err := judged(stored, err); err != nil {
			return stored, err
		}
	}
	return stored, nil
}

// err is the read's own failure.
func (s storedDigest) judged(date string, body int, err error) error {
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", errNotTheDaysDigest, err)
	case s.Version != digestVersion && !s.oversized(), s.Body != body:
		return fmt.Errorf("%w: version %d, its states' %d", errDigestOutdated, s.Version, s.Body)
	case s.Day != date:
		return fmt.Errorf("%w: it's of %q", errNotTheDaysDigest, s.Day)
	}
	return nil
}

var errStoredTooLarge = errors.New("inflates too large to be read")

func tooLargeFor(most int64) error {
	return fmt.Errorf("%w: past %d bytes", errStoredTooLarge, most)
}

// Read to the end, so the gzip trailer is checked and a file cut short fails.
func storedIn[S any](most int64) func(io.Reader) (S, error) {
	return func(r io.Reader) (S, error) {
		var stored S
		members, err := gzip.NewReader(r)
		if err != nil {
			return stored, err
		}
		data, err := io.ReadAll(io.LimitReader(members, most+1))
		switch {
		case err != nil:
			return stored, err
		case int64(len(data)) > most:
			return stored, tooLargeFor(most)
		}
		err = json.Unmarshal(data, &stored)
		return stored, err
	}
}

const digestSessions = "sessions"

func digestHeadIn(r io.Reader) (storedDigest, error) {
	return storedHeadIn[storedDigest](r, digestSessions)
}

// rest names the fields after the head: nothing from the first of them on is read. Up to there it
// inflates no more than storedMax.
func storedHeadIn[S any](r io.Reader, rest ...string) (S, error) {
	var stored S
	members, err := gzip.NewReader(r)
	if err != nil {
		return stored, err
	}
	var head bytes.Buffer
	if err := headCopied(jsontext.NewDecoder(io.LimitReader(members, storedMax)), jsontext.NewEncoder(&head), rest); err != nil {
		return stored, err
	}
	err = json.Unmarshal(head.Bytes(), &stored)
	return stored, err
}

func headCopied(from *jsontext.Decoder, head *jsontext.Encoder, rest []string) error {
	begin, err := from.ReadToken()
	switch {
	case err != nil:
		return err
	case begin.Kind() != jsontext.BeginObject.Kind():
		return fmt.Errorf("begins with %v, not an object", begin.Kind())
	}
	if err := head.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for {
		token, err := from.ReadToken()
		switch {
		case err != nil:
			return err
		case token.Kind() == jsontext.EndObject.Kind(), slices.Contains(rest, token.String()):
			return head.WriteToken(jsontext.EndObject)
		}
		name := jsontext.String(token.String())
		value, err := from.ReadValue()
		if err != nil {
			return err
		}
		if err := errors.Join(head.WriteToken(name), head.WriteValue(value)); err != nil {
			return err
		}
	}
}

// kept gives the lines a day keeps by its standing summary: 0 if it has none, and false if that
// can't be told. heads gives false if the day has no digest that reads.
type digestGrounds struct {
	kept  func(date string) (lines int, known bool)
	heads func(date string) (DigestHead, bool)
}

// It means resting on entry reads what the raw lines would: the day and those entry rests on keep
// the lines they did, and no line of the day or its neighbours arrived on another's. A zero entry
// judges the head alone.
func (g digestGrounds) stands(head DigestHead, entry DigestEntry) bool {
	return g.current(head.against()) && head.Early == 0 && head.Late == 0 && g.alone(head.Day) && g.restsOn(entry.RestsOn)
}

// summaryLines is the Lines of the day's summary.
type builtAgainst struct {
	day          string
	start, end   time.Time
	summaryLines int
}

func (h DigestHead) against() builtAgainst {
	return builtAgainst{day: h.Day, start: h.Start, end: h.End, summaryLines: h.SummaryLines}
}

// Bounds that differ mean another time zone, which counts lines into other days.
func (g digestGrounds) current(built builtAgainst) bool {
	start, end, ok := dayfile.Day(built.day)
	lines, known := g.kept(built.day)
	return ok && built.start.Equal(start) && built.end.Equal(end) && known && lines == built.summaryLines
}

// Without a current digest, the day after isn't checked here: sessionsLookup.asOf catches its early
// lines as it reads them raw. The store can't catch one later, as by then it goes by each day's
// count. The day before must have one, or no lines, as nobody resting on this day reads that day's
// lines.
func (g digestGrounds) alone(date string) bool {
	before, after := beside(date)
	if head, current := g.currentHead(after); current && head.Early > 0 {
		return false
	}
	if lines, known := g.kept(before); known && lines == 0 {
		return true
	}
	head, current := g.currentHead(before)
	return current && head.Late == 0
}

func beside(date string) (before, after string) {
	start, end, _ := dayfile.Day(date)
	return dayfile.DateOf(dayfile.DayStart(start, -1)), dayfile.DateOf(end)
}

func (g digestGrounds) currentHead(date string) (DigestHead, bool) {
	head, held := g.heads(date)
	return head, held && g.current(head.against())
}

func (g digestGrounds) restsOn(on map[string]int) bool {
	for date, built := range on {
		if lines, known := g.kept(date); !known || lines != built {
			return false
		}
	}
	return true
}
