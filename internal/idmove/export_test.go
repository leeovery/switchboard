package idmove

import "time"

func (m *Mover) StopAfter(stop func(step string) error) {
	m.stop = stop
}

func (m *PoolMover) StopAfter(stop func(step string) error) {
	m.stop = stop
}

func (m *PoolMover) OnEditing(editing func()) {
	m.editing = editing
}

func (m *Mover) OnLookingAgain(looking func(id string)) {
	m.lookingAgain = looking
}

func (m *Mover) ClockedBy(clock func() time.Time) {
	m.clock = clock
}
