package views

// countedOnce finds a line the ledger's files hold twice, given each line of a
// read and how many alike are already held. A line with an id counts once. One
// without counts as often as the read or the holder has it, whichever is more.
type countedOnce struct {
	size   int
	ids    map[lineKey]bool
	idless map[turnKey]int
}

func countedOnceOf(size int) *countedOnce {
	return &countedOnce{size: size}
}

func (c *countedOnce) again(k turnKey, held int) bool {
	switch {
	case idHeld(k, held):
		return true
	case k.request != "":
		return c.idGiven(k.lineKey)
	case held == 0:
		return false
	}
	if c.idless == nil {
		c.idless = make(map[turnKey]int)
	}
	given := c.idless[k]
	c.idless[k] = given + 1
	return given < held
}

func idHeld(k turnKey, held int) bool {
	return k.request != "" && held > 0
}

func (c *countedOnce) idGiven(k lineKey) bool {
	if c.ids[k] {
		return true
	}
	if c.ids == nil {
		c.ids = make(map[lineKey]bool, c.size)
	}
	c.ids[k] = true
	return false
}
