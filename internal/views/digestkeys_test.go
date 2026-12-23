package views_test

import (
	"encoding/json"
	"fmt"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/sourcecheck"
	"github.com/leeovery/switchboard/internal/views"
)

type storedKey struct {
	of, key string
}

func (k storedKey) String() string {
	return k.of + `'s "` + k.key + `"`
}

var storedAs = map[string]string{
	"ledger.Spend":      "ledger.storedSpend",
	"ledger.Spent":      "[]ledger.storedSpentGroup",
	"ledger.Climb":      "ledger.storedClimb",
	"claude.KeptWindow": "claude.storedWindow",
}

var rawAs = map[storedKey]string{
	{of: "ledger.storedEntry", key: "state"}:     "views.storedSession",
	{of: "ledger.storedPoolState", key: "state"}: "views.storedSession",
	{of: "views.storedSession", key: "p"}:        "views.storedPage",
	{of: "ledger.storedDayHead", key: "side"}:    "[]views.storedDaySession",
	{of: "ledger.storedChunk", key: "meta"}:      "views.storedChunkMeta",
}

// unwritten are the keys the golden can't hold.
var unwritten = map[storedKey]string{
	{of: "ledger.storedSpend", key: "q"}:         "a quota check is never counted, so the store never holds one",
	{of: "views.storedPage", key: "nn"}:          unpending,
	{of: "views.storedTurn", key: "pn"}:          unpending,
	{of: "views.storedTurn", key: "mp"}:          unpending,
	{of: "views.storedTimes", key: "f"}:          "the golden's requests went upstream within the years nanoseconds since the epoch hold",
	{of: "ledger.storedDigest", key: "rests_on"}: "only an oversized day's digest holds it, as TestAnOversizedDaysDigestIsStoredAsItsHeadAndWhatItRestsOn keeps it",
	{of: "ledger.storedReading", key: "rs"}:      unsaid,
	{of: "ledger.storedReading", key: "p"}:       unsaid,
	{of: "ledger.storedReading", key: "as"}:      unsaid,
	{of: "ledger.storedReading", key: "ap"}:      unsaid,
}

const (
	unpending = "a page sealed of its lines holds no request pending, which the stream alone tells of"
	unsaid    = "a page's points read their windows from an answer's headers, which never say it"
)

// A key the golden leaves out as zero could be renamed or retyped without the
// golden failing.
func TestTheDigestsGoldenHoldsEveryKeyOfItsStoredForms(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("digest-v%d.json", views.DigestVersion)))
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Digest any `json:"digest"`
		Parts  any `json:"parts"`
		Times  any `json:"times"`
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	root := sourcecheck.ModuleRoot(t)
	k := newStoredKeys(t, root, sourcecheck.ModulePath(t, root))
	k.walk(k.named("ledger.storedDigest"), golden.Digest)
	k.each(k.named("views.storedPart"), golden.Parts)
	k.each(k.named("views.storedTimes"), golden.Times)
	k.everyHeld(unwritten)
}

func TestTheDayHeadsGoldenHoldsEveryKeyOfItsStoredForms(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("rows-v%d.json", views.RowsVersion)))
	if err != nil {
		t.Fatal(err)
	}
	var golden any
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	root := sourcecheck.ModuleRoot(t)
	k := newStoredKeys(t, root, sourcecheck.ModulePath(t, root))
	k.walk(k.named("ledger.storedDayHead"), golden)
	k.everyHeld(nil)
}

func (k *storedKeys) everyHeld(exempt map[storedKey]string) {
	k.t.Helper()
	for _, key := range slices.SortedFunc(maps.Keys(k.declared), func(a, b storedKey) int { return strings.Compare(a.String(), b.String()) }) {
		why, exempted := exempt[key]
		switch held := k.held[key]; {
		case exempted && held:
			k.t.Errorf("the golden holds %s, which is exempt as one it can't hold, as %s: remove it from the exempt keys", key, why)
		case !exempted && !held:
			k.t.Errorf("the golden holds no value of %s: give the golden's lines what stores one", key)
		}
	}
	for key := range exempt {
		if !k.declared[key] {
			k.t.Errorf("the exempt keys name %s, which no stored form declares: remove it", key)
		}
	}
}

type storedKeys struct {
	t        *testing.T
	pkgs     map[string]*types.Package
	declared map[storedKey]bool
	held     map[storedKey]bool
	walked   map[string]bool
}

func newStoredKeys(t *testing.T, root, module string) *storedKeys {
	t.Helper()
	loader := sourcecheck.NewLoader(t, root, module, nil)
	pkgs := map[string]*types.Package{}
	for _, name := range []string{"ledger", "claude", "views"} {
		pkg, err := loader.Import(module + "/internal/" + name)
		if err != nil {
			t.Fatal(err)
		}
		pkgs[name] = pkg
	}
	return &storedKeys{t: t, pkgs: pkgs, declared: map[storedKey]bool{}, held: map[storedKey]bool{}, walked: map[string]bool{}}
}

func (k *storedKeys) named(name string) types.Type {
	k.t.Helper()
	if elem, list := strings.CutPrefix(name, "[]"); list {
		return types.NewSlice(k.named(elem))
	}
	pkg, local, _ := strings.Cut(name, ".")
	obj, ok := k.pkgs[pkg].Scope().Lookup(local).(*types.TypeName)
	if !ok {
		k.t.Fatalf("no type %s is declared", name)
	}
	return obj.Type()
}

func nameOf(t types.Type) string {
	var obj *types.TypeName
	switch t := t.(type) {
	case *types.Alias:
		obj = t.Obj()
	case *types.Named:
		obj = t.Obj()
	}
	if obj == nil || obj.Pkg() == nil {
		return ""
	}
	return obj.Pkg().Name() + "." + obj.Name()
}

func (k *storedKeys) walk(t types.Type, v any) {
	if stored := storedAs[nameOf(t)]; stored != "" {
		t = k.named(stored)
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		k.walk(u.Elem(), v)
	case *types.Slice:
		k.each(u.Elem(), v)
	case *types.Map:
		k.each(u.Elem(), v)
	case *types.Struct:
		obj, _ := v.(map[string]any)
		k.fields(nameOf(t), u, obj)
	}
}

func (k *storedKeys) each(elem types.Type, v any) {
	var values []any
	switch v := v.(type) {
	case []any:
		values = v
	case map[string]any:
		values = slices.Collect(maps.Values(v))
	}
	if len(values) == 0 {
		values = []any{nil}
	}
	for _, e := range values {
		k.walk(elem, e)
	}
}

func (k *storedKeys) fields(of string, s *types.Struct, obj map[string]any) {
	if obj == nil {
		if k.walked[of] {
			return
		}
		k.walked[of] = true
	}
	for i := range s.NumFields() {
		f := s.Field(i)
		key, _, _ := strings.Cut(reflect.StructTag(s.Tag(i)).Get("json"), ",")
		if f.Embedded() && key == "" {
			named, embedded := sourcecheck.StructOf(f.Type())
			k.fields(nameOf(named), embedded, obj)
			continue
		}
		if !f.Exported() || key == "-" {
			continue
		}
		if key == "" {
			key = f.Name()
		}
		at := storedKey{of: of, key: key}
		k.declared[at] = true
		value, held := obj[key]
		k.held[at] = k.held[at] || held
		k.walk(k.rawAs(at, f.Type()), value)
	}
}

func (k *storedKeys) rawAs(at storedKey, t types.Type) types.Type {
	if nameOf(t) != "json.RawMessage" {
		return t
	}
	stored, ok := rawAs[at]
	if !ok {
		k.t.Errorf("%s is JSON of another's that rawAs names no stored form of", at)
		return t
	}
	return k.named(stored)
}
