package setup

import "time"

func (s *Setup) WaitForRouter(wait time.Duration) {
	s.routerWait = wait
}
