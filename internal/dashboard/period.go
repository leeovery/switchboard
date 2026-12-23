package dashboard

import (
	"cmp"

	"github.com/leeovery/switchboard/internal/theme"
	"github.com/leeovery/switchboard/internal/views"
)

// LengthKept falls back to Accounts' own kept period, which builds from before the dial was shared
// wrote. A length it doesn't know, as a later build's, reads as this week.
func LengthKept(kept theme.Prefs) views.Length {
	if length := views.Length(cmp.Or(kept.Period, kept.Accounts.Period)); length.Known() {
		return length
	}
	return views.LengthThisWeek
}

func KeepLength(prefs *theme.Prefs, length views.Length) {
	prefs.Period, prefs.Accounts.Period = string(length), ""
}

// widestRanged and widestWhen are what the heading keeps room for, so no step moves it.
type dialed struct {
	ranged, when             string
	widestRanged, widestWhen string
	gone                     bool
	shorterOff, longerOff    bool
	backOff, onOff           bool
}

func periodDial(d views.Dial) dialed {
	widestRanged, widestWhen := d.Widest()
	return dialed{
		ranged: d.Range(), when: d.When(), widestRanged: widestRanged, widestWhen: widestWhen, gone: d.Gone(),
		shorterOff: d.Shortest(), longerOff: d.Longest(), backOff: d.Earliest(), onOff: d.AtNow(),
	}
}

func (d dialed) shown() bool {
	return d.when != ""
}

func (d dialed) atWidest() dialed {
	d.ranged, d.when = d.widestRanged, d.widestWhen
	return d
}
