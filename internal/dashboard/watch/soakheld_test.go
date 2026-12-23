package watch

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unsafe"
)

// How deep heldOf breaks fields down, and how many it names.
const (
	heldDepth = 3
	heldShown = 14
)

// Bytes that several fields reach count for the first. The harness's fakes are passed
// over.
func heldOf(m Model) string {
	r := reach{seen: make(map[uintptr]int64), walked: make(map[uintptr]int), pointers: make(map[reflect.Type]bool)}
	var held []heldPath
	r.breakdown("", reflect.ValueOf(m), 0, &held)
	slices.SortFunc(held, func(a, b heldPath) int { return cmp.Compare(b.bytes, a.bytes) })
	var total int64
	for _, h := range held {
		total += h.bytes
	}
	words := []string{fmt.Sprintf("%.1f MB in all", float64(total)/(1<<20))}
	for _, h := range held[:min(heldShown, len(held))] {
		words = append(words, fmt.Sprintf("%s %.1f MB", h.path, float64(h.bytes)/(1<<20)))
	}
	return strings.Join(words, ", ")
}

type heldPath struct {
	path  string
	bytes int64
}

// seen is the most bytes counted at each address, as a pointer to a struct's first
// field leads to the struct's own address. walked is how far into each array has been
// walked. pointers is whether a type holds any, so values of one that doesn't are
// counted, not walked.
type reach struct {
	seen     map[uintptr]int64
	walked   map[uintptr]int
	pointers map[reflect.Type]bool
	bytes    int64
}

// Only what's more than was counted there before is counted.
func (r *reach) counts(p uintptr, n int64) bool {
	if r.seen[p] >= n {
		return false
	}
	r.bytes += n - r.seen[p]
	r.seen[p] = n
	return true
}

func (r *reach) breakdown(path string, v reflect.Value, depth int, held *[]heldPath) {
	if skipped(v) {
		return
	}
	s := v
	for s.Kind() == reflect.Pointer || s.Kind() == reflect.Interface {
		if s.IsNil() {
			return
		}
		if s.Kind() == reflect.Pointer && !r.counts(s.Pointer(), int64(s.Type().Elem().Size())) {
			return
		}
		s = s.Elem()
	}
	if s.Kind() != reflect.Struct || depth == heldDepth {
		before := r.bytes
		r.value(v)
		*held = append(*held, heldPath{path: path, bytes: r.bytes - before})
		return
	}
	for field, value := range s.Fields() {
		r.breakdown(strings.TrimPrefix(path+"."+field.Name, "."), value, depth+1, held)
	}
}

func skipped(v reflect.Value) bool {
	switch v.Type() {
	case reflect.TypeFor[*fakeSource](), reflect.TypeFor[*fakeNotifier]():
		return true
	}
	if v.Kind() == reflect.Interface && !v.IsNil() {
		return skipped(v.Elem())
	}
	return false
}

// Reflection can't see into funcs and channels, so they count nothing.
func (r *reach) value(v reflect.Value) {
	if skipped(v) {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || !r.counts(v.Pointer(), int64(v.Type().Elem().Size())) {
			return
		}
		r.value(v.Elem())
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		if e := v.Elem(); e.Kind() != reflect.Pointer {
			r.bytes += int64(e.Type().Size())
		}
		r.value(v.Elem())
	case reflect.Struct:
		if !r.holdsPointers(v.Type()) {
			return
		}
		for _, field := range v.Fields() {
			r.value(field)
		}
	case reflect.Array:
		if !r.holdsPointers(v.Type()) {
			return
		}
		for i := range v.Len() {
			r.value(v.Index(i))
		}
	case reflect.Slice:
		r.slice(v)
	case reflect.Map:
		r.mapped(v)
	case reflect.String:
		r.text(v.String())
	}
}

func (r *reach) slice(v reflect.Value) {
	if v.IsNil() || v.Cap() == 0 {
		return
	}
	p := v.Pointer()
	r.counts(p, int64(v.Cap())*int64(v.Type().Elem().Size()))
	if !r.holdsPointers(v.Type().Elem()) {
		return
	}
	from := r.walked[p]
	if from >= v.Len() {
		return
	}
	r.walked[p] = v.Len()
	for i := from; i < v.Len(); i++ {
		r.value(v.Index(i))
	}
}

// An estimate: a slot for each key and value, in a table seven parts in eight full.
func (r *reach) mapped(v reflect.Value) {
	t := v.Type()
	if v.IsNil() || !r.counts(v.Pointer(), int64(v.Len())*int64(t.Key().Size()+t.Elem().Size()+1)*8/7) {
		return
	}
	if !r.holdsPointers(t.Key()) && !r.holdsPointers(t.Elem()) {
		return
	}
	for it := v.MapRange(); it.Next(); {
		r.value(it.Key())
		r.value(it.Value())
	}
}

func (r *reach) text(s string) {
	if s == "" {
		return
	}
	r.counts(uintptr(unsafe.Pointer(unsafe.StringData(s))), int64(len(s)))
}

func (r *reach) holdsPointers(t reflect.Type) bool {
	if holds, ok := r.pointers[t]; ok {
		return holds
	}
	r.pointers[t] = true
	holds := true
	switch t.Kind() {
	case reflect.Array:
		holds = r.holdsPointers(t.Elem())
	case reflect.Struct:
		holds = false
		for field := range t.Fields() {
			holds = holds || r.holdsPointers(field.Type)
		}
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16,
		reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		holds = false
	}
	r.pointers[t] = holds
	return holds
}
