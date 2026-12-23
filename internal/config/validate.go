package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/leeovery/switchboard/internal/dayfile"
	"github.com/leeovery/switchboard/internal/prose"
	"github.com/leeovery/switchboard/internal/redact"
)

// In any case: switchboard pin takes it to mean routing.
const ReservedID = "auto"

// The id names the account's token file, so it must be a plain file name.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

var retired = map[string]string{
	"account.token_env": "tokens now live in files, at <state dir>/tokens/<id>, " +
		"the state dir being $XDG_STATE_HOME/switchboard, else ~/.local/state/switchboard",
}

// The decoder lists a repeated key again for every table, and every key inside
// an unknown table as well as the table.
func checkKeys(undecoded []toml.Key) error {
	var errs []error
	reported := make(map[string]bool)
	for _, key := range undecoded {
		if alreadyReported(reported, key) {
			continue
		}
		reported[key.String()] = true
		errs = append(errs, unknownKey(key.String()))
	}
	return errors.Join(errs...)
}

func alreadyReported(reported map[string]bool, key toml.Key) bool {
	for i := range key {
		if reported[key[:i+1].String()] {
			return true
		}
	}
	return false
}

// Never quotes the key's value, which can be a token pasted by mistake.
func unknownKey(key string) error {
	if fate, ok := retired[key]; ok {
		return fmt.Errorf("unknown key %q: %s", key, fate)
	}
	return fmt.Errorf("unknown key %q", redact.Text(key))
}

type WrongValue struct {
	key, value string
	Why        string
}

func (e *WrongValue) Error() string {
	return fmt.Sprintf("%s %q: %s", e.key, e.value, e.Why)
}

func wrongValue(key, value, why string) *WrongValue {
	return &WrongValue{key: redact.Text(key), value: redact.Text(value), Why: why}
}

// The proxy adds account tokens to what it forwards, so no other machine may
// reach it.
func checkListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	switch {
	case err != nil:
		return wrongValue("listen", addr, "must be host:port, such as 127.0.0.1:4747 or [::1]:4747")
	case !isLoopbackIP(host):
		return wrongValue("listen", addr, "host must be a loopback IP address, 127.0.0.1 or ::1, so no other machine can use the proxy's tokens; a name, even localhost, can lead a client to another address")
	case !isPort(port):
		return wrongValue("listen", addr, "port must be a number from 1 to 65535")
	}
	return nil
}

// Without a zone, which a URL would need escaped. Not a name, even localhost: a
// client may try ::1 first and send its token to whatever listens there.
func isLoopbackIP(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback() && ip.Zone() == ""
}

func isPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

// Plain http only to loopback: tokens travel in the forwarded requests.
func checkUpstream(upstream string) error {
	u, err := url.Parse(upstream)
	switch {
	case err != nil || !isAbsoluteHTTP(u):
		return wrongValue("upstream", redact.URL(upstream), "must be an absolute http or https URL, such as "+defaultUpstream)
	case u.Scheme == "http" && !isLoopbackIP(u.Hostname()):
		return wrongValue("upstream", redact.URL(upstream), "must use https unless its host is a loopback IP address, such as 127.0.0.1, so account tokens never cross a network in plaintext")
	}
	return nil
}

func isAbsoluteHTTP(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func checkAccounts(accounts []fileAccount) error {
	if len(accounts) == 0 {
		return errors.New("no accounts: add an [[account]] table for each Claude subscription")
	}
	var errs []error
	uses := make(map[string]int, len(accounts))
	firsts := make(map[string]string, len(accounts))
	for i, a := range accounts {
		errs = append(errs, a.check(i))
		uses[a.ID]++
		if !a.named() || uses[a.ID] > 2 {
			continue
		}
		folded := strings.ToLower(a.ID)
		first, seen := firsts[folded]
		switch {
		case uses[a.ID] == 2:
			errs = append(errs, fmt.Errorf("duplicate account id %q", a.ID))
		case seen:
			errs = append(errs, caseClash(first, a.ID))
		default:
			firsts[folded] = a.ID
		}
	}
	return errors.Join(errs...)
}

func caseClash(first, id string) error {
	const shared = "so they'd share a token file, as macOS ignores case in file names"
	return &WrongID{
		said: fmt.Sprintf("account ids %q and %q differ only in case, %s", first, id, shared),
		Why:  fmt.Sprintf("differs from %q only in case, %s", first, shared),
	}
}

func (a fileAccount) check(i int) error {
	name := a.name(i)
	return errors.Join(checkID(accountKind, name, a.ID), checkLabel(accountKind, name, a.Label), checkReserve(name, a.Reserve), checkPlan(name, a.Plan))
}

func (a fileAccount) name(i int) string {
	if !a.named() {
		return fmt.Sprintf("account #%d", i+1)
	}
	return accountNamed(a.ID)
}

func (a fileAccount) named() bool {
	return a.ID != "" && !redact.HoldsToken(a.ID)
}

func accountNamed(id string) string {
	return fmt.Sprintf("account %q", redact.Text(id))
}

func CheckID(id string) error {
	return checkID(accountKind, accountNamed(id), id)
}

const (
	accountKind = "account"
	poolKind    = "pool"
)

func checkID(kind, name, id string) error {
	switch {
	case id == "":
		return wrongID(name, "is required")
	case redact.HoldsToken(id):
		return wrongID(name, "looks like a token, which an id mustn't, as it shows wherever the "+kind+" does")
	case !idPattern.MatchString(id):
		return wrongID(name, "must start with a letter or digit and contain only letters, digits, '-' and '_'")
	case strings.EqualFold(id, ReservedID):
		return wrongID(name, "is reserved for switchboard pin "+ReservedID)
	}
	return nil
}

type WrongID struct {
	said string
	Why  string
	is   error
}

func (e *WrongID) Error() string {
	return e.said
}

func (e *WrongID) Unwrap() error {
	return e.is
}

func wrongID(account, why string) error {
	return &WrongID{said: account + ": id " + why, Why: why}
}

func configured(id string) error {
	why := "is " + ErrConfigured.Error()
	return &WrongID{said: accountNamed(id) + " " + why, Why: why, is: ErrConfigured}
}

// In runes.
const mostLabelCharacters = 100

const blankWhy = "is blank, showing nothing"

// Each command says how to give a label, as it asks for it.
var ErrBlankLabel = errors.New("label " + blankWhy)

// Never quotes the label, which could be anything.
type WrongLabel struct {
	account string
	Why     string
	is      error
}

func (e *WrongLabel) Error() string {
	if e.account == "" {
		return "label " + e.Why
	}
	return e.account + ": label " + e.Why
}

func (e *WrongLabel) Unwrap() error {
	return e.is
}

func wrongLabel(account, why string) error {
	return &WrongLabel{account: account, Why: why}
}

// The label is cleaned as prose.Clean cleans all that's shown, so what's saved
// is what's shown. Stricter than what's accepted from a file. "" means shown by
// its id.
func takeLabel(kind, account, given string) (string, error) {
	switch {
	case !utf8.ValidString(given):
		return "", wrongLabel(account, "isn't UTF-8 text, as a config's text must be")
	case strings.ContainsFunc(given, unicode.IsControl):
		return "", wrongLabel(account, "holds a control character, such as a newline or a tab, which can't show")
	case strings.ContainsFunc(given, prose.Reorders):
		return "", wrongLabel(account, "holds a bidirectional embedding, override or isolate, which could reorder the rest of what it's shown in")
	case strings.ContainsFunc(given, prose.Prepends):
		return "", wrongLabel(account, "holds a sign that joins the character after it, such as an Arabic number sign, which can hide that character")
	}
	label := prose.Clean(given)
	if given != "" && !strings.ContainsFunc(label, shows) {
		return "", &WrongLabel{account: account, Why: blankWhy, is: ErrBlankLabel}
	}
	if err := checkLabel(kind, account, label); err != nil {
		return "", err
	}
	return label, nil
}

// An account not yet added has no id, so a WrongLabel names none.
func TakeLabel(given string) (string, error) {
	return takeLabel(accountKind, "", given)
}

// id is "" for a pool not yet added.
func TakePoolLabel(id, given string) (string, error) {
	name := ""
	if id != "" {
		name = poolNamed(id)
	}
	return takeLabel(poolKind, name, given)
}

// Braille with no dots: a symbol drawn as nothing.
const blankBraille = '\u2800'

func shows(r rune) bool {
	return (unicode.IsGraphic(r) || unicode.Is(unicode.Co, r)) &&
		!unicode.IsSpace(r) && !unicode.IsMark(r) && r != blankBraille
}

// Checked cleaned too: dropping a character drawn as nothing can rejoin a split
// token.
func checkLabel(kind, name, label string) error {
	switch length := utf8.RuneCountInString(label); {
	case redact.HoldsToken(label) || redact.HoldsToken(prose.Clean(label)):
		return wrongLabel(name, "looks like a token, which a label mustn't, as it shows wherever the "+kind+" does")
	case length > mostLabelCharacters:
		return wrongLabel(name, fmt.Sprintf("is %d characters: must be at most %d", length, mostLabelCharacters))
	}
	return nil
}

func checkReserve(account string, reserve float64) error {
	if reserveFits(reserve) {
		return nil
	}
	return fmt.Errorf("%s: reserve %v: must be at least 0 and less than 1, the share of every window the router leaves unused, such as 0.1", account, reserve)
}

func reserveFits(reserve float64) bool {
	return reserve >= 0 && reserve < 1
}

// Two decimal places at most, so what's shown is what's saved.
var percentage = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,2})?$`)

func ParseReserve(given string) (float64, error) {
	number, percent := strings.CutSuffix(strings.TrimSpace(given), "%")
	number = strings.TrimSpace(number)
	// Moving the point in the text reads 2.3% as 0.023 reads, where dividing 2.3 by
	// 100 needn't.
	share, err := strconv.ParseFloat(number+"e-2", 64)
	switch {
	case err != nil || !percentage.MatchString(number):
		return 0, wrongValue("reserve", given, "must be a percentage, to two decimal places at most, such as 5% or 2.5%, or 0 for none")
	case !percent && share != 0:
		return 0, wrongValue("reserve", given, "must be written as a percentage, such as 5%, as a number alone could be a share or a percentage")
	case !reserveFits(share):
		return 0, wrongValue("reserve", given, "must be at least 0% and less than 100%, the share of every window the router leaves unused")
	}
	return share, nil
}

const PlanNone = "none"

func PlanChoices() []string {
	return slices.Concat(Plans, []string{PlanNone})
}

func ParsePlan(given string) (string, error) {
	switch {
	case given == PlanNone:
		return "", nil
	case isPlan(given):
		return planNamed(given), nil
	}
	return "", wrongValue("plan", given, "must be "+prose.ListOr(PlanChoices()))
}

func checkPlan(account, plan string) error {
	if plan == "" || isPlan(plan) {
		return nil
	}
	return fmt.Errorf("%s: %w", account, wrongValue("plan", plan, "must be "+planNames()+", the plan the account's subscription is on"))
}

func checkPrimaries(accounts []fileAccount) error {
	var errs []error
	for _, in := range byPool(accounts, func(a fileAccount) string { return a.Pool }) {
		var marked []string
		for _, i := range in {
			if accounts[i].Primary {
				marked = append(marked, accounts[i].name(i))
			}
		}
		switch pool := accounts[in[0]].Pool; {
		case len(marked) < 2:
		case pool != "":
			errs = append(errs, fmt.Errorf("primary is set on %s in %s: only one account in a pool can be its primary, the one the browser and the Claude apps use for it", prose.List(marked), poolNamed(pool)))
		default:
			errs = append(errs, fmt.Errorf("primary is set on %s: only one account can be the primary, the one the browser and the Claude apps use", prose.List(marked)))
		}
	}
	return errors.Join(errs...)
}

func ParseDay(text string) (Day, error) {
	if text == "" {
		return Day{}, nil
	}
	first, last, _ := strings.Cut(text, "-")
	start, startOK := parseTimeOfDay(first)
	end, endOK := parseTimeOfDay(last)
	switch {
	case !startOK || !endOK:
		return Day{}, wrongValue("prime.day", text, "must be two times of day, HH:MM, joined by -, such as 08:00-23:00")
	case start == end:
		return Day{}, wrongValue("prime.day", text, "must end at another time than it starts; an end before the start is past midnight")
	}
	return Day{Start: start, End: end}, nil
}

func parseTimeOfDay(text string) (time.Duration, bool) {
	const layout = "15:04"
	t, err := time.Parse(layout, text)
	if err != nil || len(text) != len(layout) {
		return 0, false
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, true
}

func checkWarning(warning float64) error {
	if warning == 0 || (warning > 0 && warning < 1) {
		return nil
	}
	return fmt.Errorf("notifications.warning %v: must be more than 0 and less than 1, the share of a window's limit to warn at, such as 0.9, or 0 to warn of none", warning)
}

func parseWeekStart(given string) (time.Weekday, error) {
	if given == "" {
		return time.Monday, nil
	}
	for day := time.Sunday; day <= time.Saturday; day++ {
		if strings.EqualFold(given, day.String()) {
			return day, nil
		}
	}
	return time.Monday, wrongValue("week_starts", given, "must be a day of the week, by its name in English, such as monday")
}

func parseUsageBy(given *string) (Layout, error) {
	if given == nil {
		return ByWindow, nil
	}
	if layout, ok := ParseLayout(*given); ok {
		return layout, nil
	}
	return ByWindow, wrongValue("usage.by", *given, "must be window, the accounts compared a window at a time, or account, each account's windows together")
}

func parseExport(given *string) (Export, error) {
	switch {
	case given == nil, *given == "":
		return Export{}, nil
	case redact.HoldsToken(*given):
		return Export{}, wrongValue("export.dir", *given, "holds something shaped like a token, which switchboard never writes: give another folder")
	case !filepath.IsAbs(*given) && !strings.HasPrefix(*given, homePrefix):
		return Export{}, wrongValue("export.dir", *given, "must be an absolute path, or one starting ~/, the home directory's, such as ~/Dropbox/Switchboard")
	}
	return Export{Dir: *given}, nil
}

func parseRouterDown(given *string) (RouterDown, error) {
	if given == nil {
		return Stop, nil
	}
	if down, ok := ParseRouterDown(*given); ok {
		return down, nil
	}
	return Stop, wrongValue("when_router_down", *given, "must be stop, claude starting nothing while the router is down, or direct, claude connecting directly on an account's token")
}

// Some 292 years.
const MostDays = uint64(math.MaxInt64 / (24 * time.Hour))

var daysPattern = regexp.MustCompile(`^([0-9]+)d$`)

// A count past MostDays doesn't fit a time.Duration: the caller must allow for
// it. One past uint64 reads as the maximum.
func ParseDays(given string) (uint64, bool) {
	count := daysPattern.FindStringSubmatch(given)
	if count == nil {
		return 0, false
	}
	// Digits alone fail only past uint64, where ParseUint returns its maximum.
	days, _ := strconv.ParseUint(count[1], 10, 64)
	return days, true
}

// At least 8d, as the dashboard's week chart and a day's summary need a week and
// a day.
func parseKeep(key string, given *string, byDefault time.Duration) (time.Duration, error) {
	const day = 24 * time.Hour
	if given == nil {
		return byDefault, nil
	}
	days, ok := ParseDays(*given)
	switch {
	case *given == "forever" || ok && days > MostDays:
		return dayfile.Forever, nil
	case !ok || days < 8:
		return 0, wrongValue(key, *given, fmt.Sprintf("must be a whole number of days from 8d, a week and a day, or forever, such as %dd", byDefault/day))
	}
	return time.Duration(days) * day, nil
}
