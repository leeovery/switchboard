package config

type Pace struct {
	// Whether the long-running sessions of a pool that ByPool lacks are told of its pace.
	Tell bool
	// By the id its table gives, nil if no pool's says.
	ByPool map[string]bool
}

func (p Pace) Tells(pool string) bool {
	if tell, ok := p.ByPool[pool]; ok {
		return tell
	}
	return p.Tell
}

func readPace(all filePace, pools []filePool) Pace {
	p := Pace{Tell: all.Tell}
	for _, pool := range pools {
		if pool.TellPace == nil {
			continue
		}
		if p.ByPool == nil {
			p.ByPool = make(map[string]bool)
		}
		p.ByPool[pool.ID] = *pool.TellPace
	}
	return p
}
