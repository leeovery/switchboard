// Package config locates, parses and validates switchboard's config file.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
)

const (
	defaultListen   = "127.0.0.1:4747"
	defaultUpstream = "https://api.anthropic.com"
)

const (
	DefaultHistoryKeep = 400 * 24 * time.Hour
	DefaultLedgerKeep  = 400 * 24 * time.Hour
)

type Config struct {
	Listen   string
	Upstream string
	// A router that answers unhealthy is routed through all the same.
	WhenRouterDown RouterDown
	WeekStarts     time.Weekday
	Accounts       Accounts
	// None in a config from before pools.
	Pools         Pools
	Prime         Prime
	Notifications Notifications
	History       History
	Ledger        Ledger
	Export        Export
	Usage         Usage
	Dashboard     Dashboard
	Pace          Pace
	// In place of the prices switchboard carries.
	Prices Prices
}

type Account struct {
	// Also names the account's token file.
	ID    string
	Label string
	// The account the browser and the Claude apps are signed into, one a pool.
	Primary bool
	// Share of every window the router leaves unused.
	Reserve float64
	// "" if the config doesn't say: switchboard can't read the plan.
	Plan string
	// "" in a config from before pools.
	Pool string
}

// In the config file's order, which is the display order everywhere.
type Accounts []Account

func (as Accounts) IDs() []string {
	ids := make([]string, len(as))
	for i, a := range as {
		ids[i] = a.ID
	}
	return ids
}

// Ids ignore case because macOS does in the token files' names.
func (as Accounts) Index(id string) int {
	return slices.IndexFunc(as, func(a Account) bool { return strings.EqualFold(a.ID, id) })
}

func (as Accounts) ByID(id string) (Account, bool) {
	i := as.Index(id)
	if i < 0 {
		return Account{}, false
	}
	return as[i], true
}

func (as Accounts) InAnotherCase(id string) (Account, bool) {
	i := slices.IndexFunc(as, func(a Account) bool { return a.ID != id && strings.EqualFold(a.ID, id) })
	if i < 0 {
		return Account{}, false
	}
	return as[i], true
}

func (as Accounts) LabelTaken(id, label string) bool {
	shown := prose.Clean(label)
	return slices.ContainsFunc(as, func(a Account) bool { return a.ID != id && strings.EqualFold(prose.Clean(a.Label), shown) })
}

// Takes one pool's accounts, at least one. Across pools use PrimaryOf or
// Config's SignedIn.
func (as Accounts) Primary() Account {
	return as[as.primary()]
}

func (as Accounts) primary() int {
	return PrimaryIndex(as, func(a Account) bool { return a.Primary })
}

// 0 of none.
func PrimaryIndex[A any](accounts []A, marked func(A) bool) int {
	if i := slices.IndexFunc(accounts, marked); i >= 0 {
		return i
	}
	return 0
}

type Prime struct {
	// Zero if the config gives none.
	Day Day
}

func (p Prime) On() bool {
	return p.Day != Day{}
}

// Day is in local time, and passes midnight if End is before Start. The zero
// Day is none: End never equals Start.
type Day struct {
	Start, End time.Duration
}

func (d Day) String() string {
	return prose.ClockOf(d.Start) + "-" + prose.ClockOf(d.End)
}

type Notifications struct {
	Limits bool `toml:"limits"`
	Room   bool `toml:"room"`
	// A share of the window's limit; 0 posts none.
	Warning float64 `toml:"warning"`
	Moves   bool    `toml:"moves"`
}

var defaultNotifications = Notifications{Limits: true, Room: true, Warning: 0.9}

type History struct {
	// Whole days after a day ends, or dayfile.Forever.
	Keep time.Duration
}

type Ledger struct {
	// Whole days after a day ends, or dayfile.Forever.
	Keep time.Duration
}

type Export struct {
	// Absolute or starting ~/; "" exports nothing.
	Dir string
}

const homePrefix = "~/"

func (e Export) On() bool {
	return e.Dir != ""
}

func (e Export) Folder(homeDir func() (string, error)) (string, error) {
	if e.Dir == "" {
		return "", nil
	}
	var home string
	if strings.HasPrefix(e.Dir, homePrefix) {
		var err error
		if home, err = findHome(homeDir); err != nil {
			return "", fmt.Errorf("find the home directory export.dir is in: %w", err)
		}
	}
	return expandIn(home, e.Dir), nil
}

func findHome(homeDir func() (string, error)) (string, error) {
	if homeDir == nil {
		return "", errors.New("none was given")
	}
	home, err := homeDir()
	if err == nil && !filepath.IsAbs(home) {
		err = fmt.Errorf("%q isn't an absolute path", home)
	}
	return home, err
}

func expandIn(home, path string) string {
	if rest, inHome := strings.CutPrefix(path, homePrefix); inHome {
		return filepath.Join(home, rest)
	}
	return filepath.Clean(path)
}

// A root or empty home leaves path as it is: everything is inside root, and
// would be written for another Mac's home. expandIn reverses this.
func writtenFrom(home, path string) string {
	clean, at := filepath.Clean(path), folders(home)
	if len(at) == 0 || !filepath.IsAbs(clean) || !within(clean, home) {
		return path
	}
	rest := folders(clean)[len(at):]
	if len(rest) == 0 {
		return path
	}
	return homePrefix + filepath.Join(rest...)
}

type Usage struct {
	By Layout
}

type Dashboard struct {
	// Off by default, as a font without the glyphs draws boxes.
	NerdFont bool `toml:"nerd_font"`
}

type Layout string

const (
	ByWindow  Layout = "window"
	ByAccount Layout = "account"
)

func ParseLayout(given string) (Layout, bool) {
	for _, layout := range []Layout{ByWindow, ByAccount} {
		if strings.EqualFold(given, string(layout)) {
			return layout, true
		}
	}
	return "", false
}

type RouterDown string

const (
	Stop   RouterDown = "stop"
	Direct RouterDown = "direct"
)

func ParseRouterDown(given string) (RouterDown, bool) {
	for _, down := range []RouterDown{Stop, Direct} {
		if strings.EqualFold(given, string(down)) {
			return down, true
		}
	}
	return "", false
}

type file struct {
	Listen         string        `toml:"listen"`
	Upstream       string        `toml:"upstream"`
	WhenRouterDown *string       `toml:"when_router_down"`
	WeekStarts     string        `toml:"week_starts"`
	Accounts       []fileAccount `toml:"account"`
	Pools          []filePool    `toml:"pool"`
	Prime          filePrime     `toml:"prime"`
	Notifications  Notifications `toml:"notifications"`
	History        fileKeep      `toml:"history"`
	Ledger         fileKeep      `toml:"ledger"`
	Export         fileExport    `toml:"export"`
	Usage          fileUsage     `toml:"usage"`
	Dashboard      Dashboard     `toml:"dashboard"`
	Pace           filePace      `toml:"pace"`
	Prices         Prices        `toml:"prices"`
}

type fileAccount struct {
	ID      string  `toml:"id"`
	Label   string  `toml:"label"`
	Primary bool    `toml:"primary"`
	Reserve float64 `toml:"reserve"`
	Plan    string  `toml:"plan"`
	Pool    string  `toml:"pool"`
}

func (a fileAccount) shownAs() string {
	return cmp.Or(a.Label, a.ID)
}

type filePrime struct {
	Day string `toml:"day"`
}

type filePace struct {
	Tell bool `toml:"tell"`
}

type fileKeep struct {
	Keep *string `toml:"keep"`
}

type fileExport struct {
	Dir *string `toml:"dir"`
}

type fileUsage struct {
	By *string `toml:"by"`
}

func Load(path string, homeDir func() (string, error)) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(path, data, homeDir)
}

func Parse(path string, data []byte, homeDir func() (string, error)) (*Config, error) {
	f, meta, err := decodeFile(path, data)
	if err != nil {
		return nil, err
	}
	return f.check(path, meta, homeDir)
}

func decodeFile(path string, data []byte) (file, toml.MetaData, error) {
	f, meta, err := decode(string(data))
	if err != nil {
		return file{}, toml.MetaData{}, unparsed(path, err)
	}
	return f, meta, nil
}

func decodeOnly(path string, only any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	if _, err := toml.Decode(string(data), only); err != nil {
		return unparsed(path, err)
	}
	return nil
}

// The error isn't wrapped: the decoder's text quotes the key it stopped at,
// which can be a token pasted by mistake.
func unparsed(path string, err error) error {
	return fmt.Errorf("parse config %s: %s", path, redact.Text(err.Error()))
}

func decode(text string) (file, toml.MetaData, error) {
	f := file{Listen: defaultListen, Upstream: defaultUpstream, Notifications: defaultNotifications, Pace: filePace{Tell: true}}
	meta, err := toml.Decode(text, &f)
	return f, meta, err
}

func (f file) check(path string, meta toml.MetaData, homeDir func() (string, error)) (*Config, error) {
	cfg, err := f.config(meta.Undecoded(), homeDir)
	if err != nil {
		return nil, invalid(path, err)
	}
	return cfg, nil
}

func invalid(path string, err error) error {
	return fmt.Errorf("invalid config %s:\n%w", path, err)
}

func (f file) config(undecoded []toml.Key, homeDir func() (string, error)) (*Config, error) {
	weekStarts, weekErr := parseWeekStart(f.WeekStarts)
	day, dayErr := ParseDay(f.Prime.Day)
	historyKeep, historyErr := parseKeep("history.keep", f.History.Keep, DefaultHistoryKeep)
	ledgerKeep, ledgerErr := parseKeep("ledger.keep", f.Ledger.Keep, DefaultLedgerKeep)
	export, exportErr := parseExport(f.Export.Dir)
	by, byErr := parseUsageBy(f.Usage.By)
	down, downErr := parseRouterDown(f.WhenRouterDown)
	pools, poolsErr := readPools(f.Pools, homeDir)
	err := errors.Join(
		checkKeys(undecoded),
		checkListen(f.Listen),
		checkUpstream(f.Upstream),
		downErr,
		weekErr,
		checkAccounts(f.Accounts),
		poolsErr,
		idsApart(f.Accounts, f.Pools),
		checkMembership(f.Accounts, f.Pools),
		checkPrimaries(f.Accounts),
		dayErr,
		checkWarning(f.Notifications.Warning),
		historyErr,
		ledgerErr,
		exportErr,
		byErr,
		checkPrices(f.Prices),
	)
	if err != nil {
		return nil, err
	}
	return &Config{
		Listen:         f.Listen,
		Upstream:       f.Upstream,
		WhenRouterDown: down,
		WeekStarts:     weekStarts,
		Accounts:       resolve(f.Accounts, pools),
		Pools:          pools,
		Prime:          Prime{Day: day},
		Notifications:  f.Notifications,
		History:        History{Keep: historyKeep},
		Ledger:         Ledger{Keep: ledgerKeep},
		Export:         export,
		Usage:          Usage{By: by},
		Dashboard:      f.Dashboard,
		Pace:           readPace(f.Pace, f.Pools),
		Prices:         f.Prices.renamed(),
	}, nil
}

func resolve(written []fileAccount, pools Pools) Accounts {
	accounts := make(Accounts, len(written))
	for i, w := range written {
		accounts[i] = Account{ID: w.ID, Label: w.shownAs(), Primary: w.Primary, Reserve: w.Reserve, Plan: planNamed(w.Plan), Pool: w.Pool}
		if p, ok := pools.ByID(w.Pool); ok {
			accounts[i].Pool = p.ID
		}
	}
	for _, in := range byPool(accounts, func(a Account) string { return a.Pool }) {
		accounts[in[PrimaryIndex(in, func(i int) bool { return accounts[i].Primary })]].Primary = true
	}
	return accounts
}

func byPool[A any](accounts []A, poolOf func(A) string) [][]int {
	var groups [][]int
	at := make(map[string]int)
	for i, a := range accounts {
		pool := strings.ToLower(poolOf(a))
		g, ok := at[pool]
		if !ok {
			g = len(groups)
			at[pool] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	return groups
}
