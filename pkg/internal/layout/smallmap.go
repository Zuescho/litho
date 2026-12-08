package layout

// smallMapInline is how many entries a [smallMap] keeps in a slice before
// it moves them into a map. Most flex and grid containers hold a few
// items, each measured at one or two sizes: a slice that small is found
// faster than a map and costs a fraction of a map's first group.
const smallMapInline = 4

// smallMap maps keys to values as a Go map does, holding its first
// [smallMapInline] entries in a slice. Its zero value is empty and ready
// to use. Nothing reads its entries in order.
type smallMap[K comparable, V any] struct {
	keys []K
	vals []V
	m    map[K]V
}

// get returns the value of k and whether it is set.
func (s *smallMap[K, V]) get(k K) (V, bool) {
	if s.m != nil {
		v, ok := s.m[k]
		return v, ok
	}
	for i := range s.keys {
		if s.keys[i] == k {
			return s.vals[i], true
		}
	}
	var zero V
	return zero, false
}

// set sets the value of k.
func (s *smallMap[K, V]) set(k K, v V) {
	if s.m != nil {
		s.m[k] = v
		return
	}
	for i := range s.keys {
		if s.keys[i] == k {
			s.vals[i] = v
			return
		}
	}
	if len(s.keys) < smallMapInline {
		s.keys = append(s.keys, k)
		s.vals = append(s.vals, v)
		return
	}
	s.m = make(map[K]V, len(s.keys)+1)
	for i := range s.keys {
		s.m[s.keys[i]] = s.vals[i]
	}
	s.m[k] = v
	s.keys, s.vals = nil, nil
}

// remove removes the entries whose key drop reports.
func (s *smallMap[K, V]) remove(drop func(K) bool) {
	if s.m != nil {
		for k := range s.m {
			if drop(k) {
				delete(s.m, k)
			}
		}
		return
	}
	n := 0
	for i := range s.keys {
		if drop(s.keys[i]) {
			continue
		}
		s.keys[n], s.vals[n] = s.keys[i], s.vals[i]
		n++
	}
	clear(s.keys[n:])
	clear(s.vals[n:])
	s.keys, s.vals = s.keys[:n], s.vals[:n]
}

// del removes the entry of k.
func (s *smallMap[K, V]) del(k K) {
	if s.m != nil {
		delete(s.m, k)
		return
	}
	s.remove(func(x K) bool { return x == k })
}
