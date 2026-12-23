package views

import (
	"iter"
	"slices"
	"sort"
)

const chunkRows = 256

// chunked is a list whose chunks are never changed once made. A change copies
// only the chunk it touches, so holders of the older list never see it.
type chunked[T any] struct {
	chunks [][]T
	starts []int
	n      int
	copied int
}

func chunkedOf[T any](items []T) chunked[T] {
	var c chunked[T]
	for from := 0; from < len(items); from += chunkRows {
		c.chunks = append(c.chunks, slices.Clone(items[from:min(from+chunkRows, len(items))]))
	}
	c.restart(0)
	return c
}

func (c chunked[T]) len() int {
	return c.n
}

func (c chunked[T]) at(i int) T {
	k, j := c.place(i)
	return c.chunks[k][j]
}

func (c chunked[T]) place(i int) (chunk, at int) {
	k := sort.Search(len(c.starts), func(k int) bool { return c.starts[k] > i }) - 1
	if k < 0 {
		return 0, 0
	}
	return k, i - c.starts[k]
}

func (c chunked[T]) search(from func(T) bool) int {
	k := sort.Search(len(c.chunks), func(k int) bool { return from(c.chunks[k][len(c.chunks[k])-1]) })
	if k == len(c.chunks) {
		return c.n
	}
	return c.starts[k] + sort.Search(len(c.chunks[k]), func(j int) bool { return from(c.chunks[k][j]) })
}

func (c chunked[T]) all() iter.Seq2[int, T] {
	return func(yield func(int, T) bool) {
		for k, chunk := range c.chunks {
			for j, item := range chunk {
				if !yield(c.starts[k]+j, item) {
					return
				}
			}
		}
	}
}

func (c chunked[T]) from(i int) iter.Seq2[int, T] {
	return func(yield func(int, T) bool) {
		if i >= c.n {
			return
		}
		k, j := c.place(i)
		for ; k < len(c.chunks); k, j = k+1, 0 {
			for ; j < len(c.chunks[k]); j++ {
				if !yield(c.starts[k]+j, c.chunks[k][j]) {
					return
				}
			}
		}
	}
}

func (c chunked[T]) inserted(i int, item T) chunked[T] {
	if c.n == 0 {
		c.chunks, c.starts, c.n = [][]T{{item}}, []int{0}, 1
		c.copied++
		return c
	}
	k, j := c.place(min(i, c.n-1))
	if i == c.n {
		k, j = len(c.chunks)-1, len(c.chunks[len(c.chunks)-1])
	}
	grown := slices.Insert(slices.Clone(c.chunks[k]), j, item)
	c.chunks = slices.Clone(c.chunks)
	c.copied++
	if len(grown) <= 2*chunkRows {
		c.chunks[k] = grown
	} else {
		half := len(grown) / 2
		c.chunks = slices.Insert(c.chunks, k+1, grown[half:])
		c.chunks[k] = grown[:half:half]
	}
	c.n++
	c.restart(k)
	return c
}

// appended copies a chunk for each chunkRows items, never one for each item,
// which matters when a day is built whole.
func (c chunked[T]) appended(items []T) chunked[T] {
	if len(items) == 0 {
		return c
	}
	c.chunks = slices.Clone(c.chunks)
	from := len(c.chunks)
	if last := from - 1; last >= 0 && len(c.chunks[last]) < chunkRows {
		filled := min(chunkRows-len(c.chunks[last]), len(items))
		c.chunks[last] = slices.Concat(c.chunks[last], items[:filled])
		items, from = items[filled:], last
		c.copied++
	}
	rest := chunkedOf(items)
	c.chunks = append(c.chunks, rest.chunks...)
	c.copied += len(rest.chunks)
	c.restart(from)
	return c
}

func (c chunked[T]) set(i int, item T) chunked[T] {
	k, j := c.place(i)
	c.chunks = slices.Clone(c.chunks)
	c.chunks[k] = slices.Clone(c.chunks[k])
	c.chunks[k][j] = item
	c.copied++
	return c
}

func (c *chunked[T]) restart(from int) {
	starts := slices.Clone(c.starts[:min(from, len(c.starts))])
	n := 0
	if from > 0 {
		n = starts[from-1] + len(c.chunks[from-1])
	}
	for _, chunk := range c.chunks[from:] {
		starts = append(starts, n)
		n += len(chunk)
	}
	c.starts, c.n = starts, n
}
