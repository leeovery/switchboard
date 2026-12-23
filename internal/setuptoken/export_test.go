package setuptoken

import "time"

func Waiting(m Maker, grace, handOver time.Duration) Maker {
	m.waits = waits{grace: grace, handOver: handOver}
	return m
}
