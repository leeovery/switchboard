package dashboard

import "time"

const spinStep = 250 * time.Millisecond

var spinAt = []int{0, 1, 2, 1}

func waiting(now time.Time, words string) line {
	at := spinAt[now.UnixMilli()/spinStep.Milliseconds()%int64(len(spinAt))]
	l := make(line, 0, 5)
	for i := range 3 {
		if i == at {
			l = append(l, span{"●", nameInk})
		} else {
			l = append(l, span{"∙", faintInk})
		}
	}
	return append(l, span{"  ", faintInk}, span{words, titleInk})
}

func spinDelay(now time.Time) time.Duration {
	step := spinStep.Milliseconds()
	next := time.UnixMilli((now.UnixMilli()/step + 1) * step)
	return next.Sub(now) + TickSlack
}
