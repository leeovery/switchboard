package capture

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/switchboard/internal/config"
)

// BY MONTH's worth in dollars, October 2025 to September 2026.
var monthWorths = []float64{1180, 1340, 1210, 1560, 1720, 1980, 2150, 2330, 2470, 2690, 2860, 3120}

const (
	requestsADollar = 8.6
	dollarsALimit   = 52
)

// weekUse is an account's use from Monday to now, its worth in dollars. today
// is what today's lines hold of it.
type weekUse struct {
	requests int
	worth    float64
	today    weekToday
}

type weekToday struct {
	requests int
	worths   map[string]float64
}

func (t weekToday) worth() float64 {
	sum := 0.0
	for _, v := range versionOrder {
		sum += t.worths[v]
	}
	return sum
}

func (u weekUse) beforeToday() (int, float64) {
	return u.requests - u.today.requests, worthLeft(u.worth, u.today.worth())
}

// Today's are what the sessions' world's lines make them, a request short of
// the Log's count, as c61b's fifth is still answering at 14:42:07.
var weekUses = map[string]weekUse{
	"work":     {requests: 1204, worth: 184, today: weekToday{592, map[string]float64{opus55: 57.036, haiku45: 0.040}}},
	"personal": {requests: 2330, worth: 212, today: weekToday{463, map[string]float64{opus55: 48.097, haiku45: 0.030}}},
	"side":     {requests: 1876, worth: 239, today: weekToday{184, map[string]float64{opus55: 20.717, haiku45: 0.025}}},
	"client":   {requests: 1410, worth: 151},
	"spare":    {requests: 96, worth: 9},
	"lab":      {requests: 1102, worth: 133},
	"team":     {requests: 1980, worth: 201},
	"extra":    {requests: 310, worth: 31},
	"ops":      {requests: 520, worth: 52},
	"studio":   {requests: 870, worth: 98},
}

var yesterday = struct {
	requests int
	worth    float64
	sessions int
}{1912, 212, 17}

const (
	id4B0E = "4b0e91c7-2f58-4d36-a0e4-6c1b8d3f7a92"
	id5E7D = "5e7d2a06-b9c4-4f17-8d53-e2a7c0f9b148"
	id8A2C = "8a2c4f19-d06e-4b7a-93c5-1e8f6b2d0a57"
)

var weekSessions = map[string]int{"client": 5, "spare": 1, "lab": 4, "team": 7, "extra": 2, "ops": 3, "studio": 4}

const requestsASession = 126

// Today's 14 sessions, less db8a, 4b0e, 5e7d and 8a2c, which ran on from
// yesterday, leave 10.
const (
	yearSessions      = 1688
	todaysNewSessions = 10
)

// Thursday 2 October 2025.
const lastTwelveMonths = 3

// Only these have use through the year. The rest have it for the eight weeks
// and the week before them.
var three = []string{"work", "personal", "side"}

type accountDay struct {
	rise     float64
	requests int
	worth    float64
	versions map[string]float64
	sessions []string
	movedOn  int
	movedOff int
	windows  []session
}

type year struct {
	now  time.Time
	days map[string][]accountDay
}

func newYear(now time.Time) year {
	y := year{now: now, days: make(map[string][]accountDay)}
	for _, a := range tenAccounts {
		y.days[a.ID] = make([]accountDay, today)
	}
	y.rise()
	y.spend()
	y.limit()
	y.session()
	y.version()
	return y
}

func firstDay(id string) int {
	if slices.Contains(three, id) {
		return 0
	}
	return eightWeeks - 7
}

// An ownWeek runs from one reset to the next. Its column of the eight weeks is
// -1 before them, and days are those whose middle it holds.
type ownWeek struct {
	start, end time.Time
	peak       float64
	open       bool
	column     int
	days       []int
}

// Weeks under the eight take the frames' peaks, and each earlier one a share of
// their mean, as busy as its days were.
func (y year) weeksOf(id string) []ownWeek {
	var weeks []ownWeek
	for back := 0; ; back-- {
		end := weekReset(id, y.now, back)
		w := ownWeek{start: weekReset(id, y.now, back-1), end: end, open: end.After(y.now)}
		w.column = columnOf(w)
		for d := firstDay(id); d <= today; d++ {
			if noon := dayAt(y.now, d, 12, 0, 0); !noon.Before(w.start) && noon.Before(w.end) {
				w.days = append(w.days, d)
			}
		}
		weeks = append(weeks, w)
		if len(w.days) == 0 || w.days[0] <= firstDay(id) {
			break
		}
	}
	slices.Reverse(weeks)
	placed := peaks[id]
	var eight []ownWeek
	for i, w := range weeks {
		if w.column >= 0 {
			weeks[i].peak = placed[w.column] / 100
			eight = append(eight, w)
		}
	}
	for i, w := range weeks {
		if w.column < 0 {
			weeks[i].peak = min(meanPeak(id)*busyOver(w.days)/meanBusy(eight), 0.97)
		}
	}
	return weeks
}

// columnOf places a week under the calendar week it began in, or the next where
// it began over half a week in.
func columnOf(w ownWeek) int {
	if w.open {
		return 7
	}
	began := dayOf(w.start)
	week := began - (began%7+7)%7
	if began-week > 3 {
		week += 7
	}
	column := (week - eightWeeks) / 7
	if week < eightWeeks || column > 6 {
		return -1
	}
	return column
}

func meanPeak(id string) float64 {
	placed, sum := peaks[id], 0.0
	for _, p := range placed[:7] {
		sum += p
	}
	return sum / 700
}

func busyOver(days []int) float64 {
	sum := 0.0
	for _, d := range days {
		sum += busy(d)
	}
	return sum
}

func meanBusy(weeks []ownWeek) float64 {
	sum, n := 0.0, 0
	for _, w := range weeks {
		if !w.open {
			sum, n = sum+busyOver(w.days), n+1
		}
	}
	return sum / float64(n)
}

// rise spreads each week's peak over its days by how busy they were. A week
// that reached its limit does so on its Friday.
func (y year) rise() {
	for _, a := range tenAccounts {
		days := y.days[a.ID]
		for _, w := range y.weeksOf(a.ID) {
			weights := make(map[int]float64)
			spent := false
			for _, d := range w.days {
				if spent || d >= today && !w.open {
					break
				}
				weights[d] = accountBusy(a.ID, d)
				if d == today {
					weights[d] *= partGone
				}
				spent = w.peak >= 1 && d%7 == 4
			}
			sum := 0.0
			for _, v := range weights {
				sum += v
			}
			for d, v := range weights {
				if d >= firstDay(a.ID) && d < today {
					days[d].rise = w.peak * v / sum
				}
			}
		}
	}
}

const partGone = 0.6

// spend gives the three each month's worth and requests by how busy each day
// was, shared as their weeks rose. The rest spend for each point of a week as
// they did this week.
func (y year) spend() {
	worths, requests := y.monthsSpent()
	for d := range thisWeek {
		y.share(three, d, worths[d], requests[d])
	}
	y.spendThisWeek()
	for _, id := range slices.DeleteFunc(slices.Clone(tenAccounts.IDs()), func(id string) bool { return slices.Contains(three, id) }) {
		y.spendAsThisWeek(id, weekUses[id])
	}
}

// September's days before the last 12 months are spent as October was.
func (y year) monthsSpent() ([]float64, []int) {
	worths, requests := make([]float64, thisWeek), make([]int, thisWeek)
	thisWeeks, thisWeeksRequests := 0.0, 0
	for _, id := range three {
		requests, worth := weekUses[id].beforeToday()
		thisWeeks += worth
		thisWeeksRequests += requests
	}
	for i, worth := range monthWorths {
		first, last := monthDays(i)
		var months []int
		for d := first; d < min(last, thisWeek); d++ {
			months = append(months, d)
		}
		if i == len(monthWorths)-1 {
			worth = worthLeft(worth, thisWeeks)
		}
		want := int(math.Round(monthWorths[i] * requestsADollar))
		if i == len(monthWorths)-1 {
			want -= thisWeeksRequests
		}
		scale := worth / busyOver(months)
		counts := apportion(want, weightsOf(months, busy))
		for j, d := range months {
			worths[d], requests[d] = busy(d)*scale, counts[j]
		}
		if i == 0 {
			for d := range first {
				worths[d] = busy(d) * scale
				requests[d] = int(math.Round(worths[d] * float64(want) / worth))
			}
		}
	}
	return worths, requests
}

// October 2025 starts on the 2nd, as the last 12 months do.
func monthDays(i int) (int, int) {
	first := dayOf(time.Date(2025, time.October+time.Month(i), 1, 0, 0, 0, 0, time.UTC))
	if i == 0 {
		first++
	}
	return first, dayOf(time.Date(2025, time.October+time.Month(i)+1, 1, 0, 0, 0, 0, time.UTC))
}

func (y year) share(ids []string, d int, worth float64, requests int) {
	rises := make([]float64, len(ids))
	for i, id := range ids {
		rises[i] = y.days[id][d].rise
	}
	worths, counts := spent(worth, requests, rises, fmt.Sprintf("%s on %s", strings.Join(ids, ", "), dateOf(d)))
	for i, id := range ids {
		y.days[id][d].worth, y.days[id][d].requests = worths[i], counts[i]
	}
}

func (y year) spendThisWeek() {
	wednesday := today - 1
	y.share(three, wednesday, yesterday.worth, yesterday.requests)
	for _, id := range three {
		days := y.days[id]
		requests, worth := weekUses[id].beforeToday()
		worths, counts := spent(worthLeft(worth, days[wednesday].worth), requests-days[wednesday].requests,
			[]float64{days[thisWeek].rise, days[thisWeek+1].rise},
			fmt.Sprintf("%s's Monday and Tuesday, %s and %s", id, dateOf(thisWeek), dateOf(thisWeek+1)))
		for i := range worths {
			days[thisWeek+i].worth, days[thisWeek+i].requests = worths[i], counts[i]
		}
	}
}

func (y year) spendAsThisWeek(id string, u weekUse) {
	days := y.days[id]
	requests, worth := u.beforeToday()
	rises := make([]float64, 0, today-thisWeek)
	risen := 0.0
	for _, day := range days[thisWeek:today] {
		rises, risen = append(rises, day.rise), risen+day.rise
	}
	worths, counts := spent(worth, requests, rises, fmt.Sprintf("%s's days from %s to %s", id, dateOf(thisWeek), dateOf(today-1)))
	for i := range worths {
		days[thisWeek+i].worth, days[thisWeek+i].requests = worths[i], counts[i]
	}
	var worthAPoint, requestsAPoint float64
	if risen > 0 {
		worthAPoint, requestsAPoint = worth/risen, float64(requests)/risen
	}
	for d := firstDay(id); d < thisWeek; d++ {
		days[d].requests = int(math.Round(days[d].rise * requestsAPoint))
		days[d].worth = days[d].rise * worthAPoint * float64(min(days[d].requests, 1))
	}
}

// spent puts no worth on a part too little used for a request.
func spent(worth float64, requests int, weights []float64, parts string) ([]float64, []int) {
	if worth < 0 || requests < 0 {
		panic(fmt.Sprintf("capture: %d requests and $%.2f to spend over %s, less than none", requests, worth, parts))
	}
	counts := apportion(requests, weights)
	had := 0.0
	for i, w := range weights {
		if counts[i] > 0 {
			had += w
		}
	}
	if had == 0 && requests > 0 {
		panic(fmt.Sprintf("capture: %d requests and $%.2f to spend over %s, none of which rose its week to put a request on", requests, worth, parts))
	}
	if had == 0 && worth > 0 {
		panic(fmt.Sprintf("capture: $%.2f to spend over %s, with no request to put it on", worth, parts))
	}
	worths := make([]float64, len(weights))
	for i, w := range weights {
		if counts[i] > 0 {
			worths[i] = worth * w / had
		}
	}
	return worths, counts
}

// worthLeft treats a float residue as none, as $0.30 less $0.10 and $0.20
// leaves.
func worthLeft(worth, less float64) float64 {
	if left := worth - less; math.Abs(left) >= aHundredthOfACent {
		return left
	}
	return 0
}

const aHundredthOfACent = 1e-4

func weightsOf(days []int, weigh func(int) float64) []float64 {
	weights := make([]float64, len(days))
	for i, d := range days {
		weights[i] = weigh(d)
	}
	return weights
}

// apportion is largest-remainder rounding.
func apportion(n int, weights []float64) []int {
	sum := 0.0
	for _, w := range weights {
		sum += w
	}
	counts := make([]int, len(weights))
	if sum == 0 {
		return counts
	}
	type part struct {
		i    int
		lost float64
	}
	parts := make([]part, len(weights))
	given := 0
	for i, w := range weights {
		exact := float64(n) * w / sum
		counts[i] = int(math.Floor(exact))
		given += counts[i]
		parts[i] = part{i, exact - float64(counts[i])}
	}
	slices.SortStableFunc(parts, func(a, b part) int { return cmp.Compare(b.lost, a.lost) })
	for _, p := range parts[:n-given] {
		counts[p.i]++
	}
	return counts
}

// The three's limits this week are limitThisWeek's. In the eight weeks and the
// week before they're limitDay's, and earlier each month has as many as BY
// MONTH draws.
func (y year) limit() {
	limited := make(map[string]map[int]bool)
	for _, a := range tenAccounts {
		limited[a.ID] = make(map[int]bool)
		for d := max(firstDay(a.ID), eightWeeks-7); d < lastLimited(a.ID); d++ {
			limited[a.ID][d] = limitDay(a.ID, d)
		}
	}
	for i, worth := range monthWorths {
		first, last := monthDays(i)
		var weekdays []int
		for d := first; d < min(last, eightWeeks-7); d++ {
			if d%7 < 5 {
				weekdays = append(weekdays, d)
			}
		}
		n := min(int(math.Round(worth/dollarsALimit)), 3*len(weekdays))
		for j := range n {
			limited[three[j/len(weekdays)]][weekdays[j%len(weekdays)]] = true
		}
	}
	for _, a := range tenAccounts {
		for d := firstDay(a.ID); d < lastLimited(a.ID); d++ {
			y.days[a.ID][d].windows = y.sessionsOf(a.ID, d, limited[a.ID][d])
		}
	}
	y.limitThisWeek()
}

func lastLimited(id string) int {
	if slices.Contains(three, id) {
		return thisWeek
	}
	return today
}

// When each afternoon window starts, as today's do. A window starts at the
// first request after the last ended.
var fiveHourStarts = map[string]weekClock{
	"work": {hour: 12, minute: 10}, "personal": {hour: 11, minute: 30}, "side": {hour: 13, minute: 50},
	"client": {hour: 12, minute: 40}, "spare": {hour: 14, minute: 35}, "lab": {hour: 11, minute: 55},
	"team": {hour: 10, minute: 30}, "extra": {hour: 12, minute: 55}, "ops": {hour: 14, minute: 10},
	"studio": {hour: 11, minute: 20},
}

// sessionsOf's windows rise five times as far as the day's share of the week.
func (y year) sessionsOf(id string, d int, limited bool) []session {
	day := y.days[id][d]
	if day.rise == 0 {
		return nil
	}
	c := fiveHourStarts[id]
	afternoon := session{start: dayAt(y.now, d, c.hour, c.minute, 0), use: hundredths(min(day.rise*5*0.6, 0.9)), ran: 4 * time.Hour, step: 0.05}
	if limited {
		afternoon.limited = afternoon.start.Add(3 * time.Hour)
		if capped(id) {
			afternoon.capped = afternoon.limited.Add(-4 * time.Minute)
		}
	}
	if d%7 >= 5 {
		return []session{afternoon}
	}
	morning := session{start: afternoon.start.Add(-sessionLength - 5*time.Minute), use: hundredths(min(day.rise*5*0.4, 0.9)), ran: 4 * time.Hour, step: 0.05}
	return []session{morning, afternoon}
}

func capped(id string) bool {
	i := slices.IndexFunc(tenAccounts, func(a config.Account) bool { return a.ID == id })
	return i >= 0 && tenAccounts[i].Reserve > 0
}

// limitThisWeek gives the three Monday to Wednesday as the frames tell of them.
func (y year) limitThisWeek() {
	at := func(d, hour, minute, second int) time.Time { return dayAt(y.now, d, hour, minute, second) }
	tuesday, wednesday := thisWeek+1, thisWeek+2
	for _, id := range three {
		for _, d := range []int{thisWeek, tuesday} {
			windows := y.sessionsOf(id, d, false)
			for i := range windows {
				windows[i].step = 0.01
			}
			y.days[id][d].windows = windows
		}
	}
	work, side := y.afternoon("work", tuesday), y.afternoon("side", tuesday)
	work.capped, work.limited = at(tuesday, 16, 23, 0), at(tuesday, 16, 27, 0)
	side.limited = at(tuesday, 17, 58, 0)
	y.days["work"][wednesday].windows = []session{{start: at(wednesday, 12, 10, 0), capped: at(wednesday, 14, 58, 0), limited: at(wednesday, 15, 2, 0)}}
	y.days["personal"][wednesday].windows = []session{{start: at(wednesday, 18, 58, 0), limited: at(wednesday, 19, 12, 40)}}
	y.days["side"][wednesday].windows = []session{{start: at(wednesday, 19, 30, 0), use: 0.62, ran: 4*time.Hour + 25*time.Minute}}
}

func (y year) afternoon(id string, d int) *session {
	windows := y.days[id][d].windows
	if len(windows) == 0 {
		panic(fmt.Sprintf("capture: %s's week rose none on %s, so it had no 5-hour window then to reach its limit in", id, dateOf(d)))
	}
	return &windows[len(windows)-1]
}

// session counts Year's 1,688 sessions into the three's last 12 months. At each
// limit before this week a session moves to side, or from side to personal.
func (y year) session() {
	type accountDate struct {
		id string
		d  int
	}
	var year []accountDate
	for _, a := range tenAccounts {
		for d := firstDay(a.ID); d < thisWeek; d++ {
			switch {
			case y.days[a.ID][d].requests == 0:
			case slices.Contains(three, a.ID) && d >= lastTwelveMonths:
				year = append(year, accountDate{a.ID, d})
			default:
				n := max(1, int(math.Round(float64(y.days[a.ID][d].requests)/requestsASession)))
				y.days[a.ID][d].sessions = sessionIDs(dateOf(d), a.ID, n)
			}
		}
	}
	rest := apportion(yearSessions-todaysNewSessions-yesterday.sessions-len(year), weightsOf(indexes(len(year)), func(i int) float64 {
		return float64(y.days[year[i].id][year[i].d].requests)
	}))
	for i, at := range year {
		y.days[at.id][at.d].sessions = sessionIDs(dateOf(at.d), at.id, 1+rest[i])
	}
	for d := range thisWeek {
		for _, id := range three {
			if !y.limited(id, d) || len(y.days[id][d].sessions) == 0 {
				continue
			}
			to := "side"
			if id == "side" {
				to = "personal"
			}
			y.move(id, to, d, y.days[id][d].sessions[0])
		}
	}
	y.sessionThisWeek()
}

func (y year) limited(id string, d int) bool {
	return slices.ContainsFunc(y.days[id][d].windows, func(s session) bool { return !s.limited.IsZero() })
}

func (y year) move(from, to string, d int, id string) {
	y.days[from][d].movedOff++
	y.days[to][d].movedOn++
	y.ranOn(to, d, id)
}

func (y year) ranOn(account string, d int, id string) {
	on := &y.days[account][d]
	if !slices.Contains(on.sessions, id) {
		on.sessions = append(on.sessions, id)
		slices.Sort(on.sessions)
	}
}

// sessionThisWeek leaves b9c4's move at work's cap uncounted, as Accounts'
// moves this week leave it out.
func (y year) sessionThisWeek() {
	wednesday := today - 1
	given := map[string][]string{"work": {id4B0E, idB9C4}, "personal": {idDB8A, id8A2C}, "side": {id5E7D}}
	named := 0
	for _, ids := range given {
		named += len(ids)
	}
	rest := apportion(yesterday.sessions-named, weightsOf(indexes(len(three)), func(i int) float64 { return float64(y.days[three[i]][wednesday].requests) }))
	for i, id := range three {
		running := sessionIDs(dateOf(wednesday), id, rest[i])
		for d := thisWeek; d < wednesday; d++ {
			y.days[id][d].sessions = slices.Clone(running)
		}
		day := &y.days[id][wednesday]
		day.sessions = append(running, given[id]...)
		slices.Sort(day.sessions)
	}
	y.move("personal", "side", wednesday, id8A2C)
	y.ranOn("side", wednesday, idB9C4)
	for id, n := range weekSessions {
		running := sessionIDs(dateOf(thisWeek), id, n)
		for d := thisWeek; d < today; d++ {
			y.days[id][d].sessions = slices.Clone(running)
		}
	}
}

func sessionIDs(date, account string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		sum := drawn(fmt.Appendf(nil, "%s/%s/%d", date, account, i))
		ids[i] = fmt.Sprintf("%08x-%04x-4%03x-a%03x-%012x", uint32(sum>>32), uint16(sum>>16), uint16(sum)&0xfff, uint16(sum>>4)&0xfff, sum&0xffffffffffff)
	}
	slices.Sort(ids)
	return ids
}

// The same every run.
func drawn(key []byte) uint64 {
	hash := sha256.Sum256(key)
	return binary.BigEndian.Uint64(hash[:])
}

func dateOf(d int) string {
	return civil(d).Format(time.DateOnly)
}

const (
	opus55   = "claude-opus-5-5"
	opus5    = "claude-opus-5"
	sonnet55 = "claude-sonnet-5-5"
	sonnet5  = "claude-sonnet-5"
	fable51  = "claude-fable-5-1"
	haiku45  = "claude-haiku-4-5"
)

// The columns of the shares below.
var versionOrder = []string{opus55, opus5, sonnet55, sonnet5, fable51, haiku45}

// Percent of each account's worth this week, and of the three's over 30 days.
var (
	weekVersions = map[string][]float64{
		"work": {55, 7, 28, 3, 5, 2}, "personal": {29, 0, 60, 7, 0, 4}, "side": {82, 0, 16, 0, 1, 1},
		"client": {44, 4, 43, 4, 0, 5}, "spare": {12, 0, 74, 6, 0, 8}, "lab": {64, 6, 25, 0, 3, 2},
		"team": {70, 4, 22, 0, 2, 2}, "extra": {35, 0, 55, 5, 0, 5}, "ops": {20, 0, 70, 6, 0, 4},
		"studio": {50, 5, 41, 0, 1, 3},
	}
	monthVersions = map[string][]float64{"work": {52, 8, 30, 3, 5, 2}, "personal": {31, 0, 57, 7, 1, 4}, "side": {79, 0, 19, 0, 1, 1}}
)

// Monday 22 June 2026.
const opus55From = 266

const thirtyDays = today - 29

// version splits each day's worth by model so that this week and the last 30
// days come out as Accounts draws them. Earlier days drift from Sonnet to Opus.
func (y year) version() {
	for _, a := range tenAccounts {
		if !slices.Contains(three, a.ID) {
			y.spread(a.ID, firstDay(a.ID), today, weekVersions[a.ID])
		}
	}
	for _, id := range three {
		for d := range thirtyDays {
			y.days[id][d].versions = drifted(d)
		}
		y.spread(id, thirtyDays, thisWeek, y.leaving(id))
		y.spread(id, thisWeek, today, weekLeaving(id))
	}
}

// weekLeaving is in dollars: this week's worth by version less today's lines',
// none below zero.
func weekLeaving(id string) []float64 {
	u := weekUses[id]
	shares := make([]float64, len(versionOrder))
	for i, v := range versionOrder {
		shares[i] = max(weekVersions[id][i]/100*u.worth-u.today.worths[v], 0)
	}
	return shares
}

func (y year) spread(id string, from, to int, shares []float64) {
	for d := from; d < to; d++ {
		y.days[id][d].versions = versionsOf(shares)
	}
}

func (y year) leaving(id string) []float64 {
	todays := weekUses[id].today.worth()
	month, week := todays, todays
	for d := thirtyDays; d < today; d++ {
		month += y.days[id][d].worth
		if d >= thisWeek {
			week += y.days[id][d].worth
		}
	}
	shares := make([]float64, len(versionOrder))
	for i := range shares {
		shares[i] = max(monthVersions[id][i]*month-weekVersions[id][i]*week, 0)
	}
	return shares
}

func versionsOf(shares []float64) map[string]float64 {
	sum := 0.0
	for _, s := range shares {
		sum += s
	}
	held := make(map[string]float64)
	for i, s := range shares {
		if s > 0 {
			held[versionOrder[i]] = s / sum
		}
	}
	return held
}

func drifted(d int) map[string]float64 {
	day := civil(d)
	f := float64(max((day.Year()-2025)*12+int(day.Month()-time.October), 0)) / 11
	opus, sonnet, fable, haiku := math.Round(28+30*f), math.Round(66-28*f), 0.0, 5-math.Round(3*f)
	if f > .4 {
		fable = 1
	}
	sum := opus + sonnet + fable + haiku
	shares := []float64{0, opus / sum, 0, sonnet / sum, fable / sum, haiku / sum}
	if d >= opus55From {
		latest := min(.45+.13*float64(d-opus55From)/float64(today-opus55From), shares[1])
		shares[0], shares[1] = latest, shares[1]-latest
		shares[2], shares[3] = shares[3]*0.9, shares[3]*0.1
	}
	return versionsOf(shares)
}

func ids(versions map[string]float64) []string {
	return slices.SortedFunc(maps.Keys(versions), func(a, b string) int {
		return cmp.Compare(slices.Index(versionOrder, a), slices.Index(versionOrder, b))
	})
}
