package text

// cache puts img at the front of the images f keeps loaded between
// conversions, or moves it there, counts what it weighs now, and drops the
// least recently used ones past f's bounds. An image that left stays out as
// long as a conversion holds it, so that the images of a conversion that
// draws with more than the cache holds do not chase each other through it.
func (f *Fonts) cache(img *fontImage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if img.evicted {
		return
	}
	weight := img.weight.Load()
	if f.lruHead == img && img.charged == weight {
		return
	}
	if img.cached.Load() {
		f.unlinkLocked(img)
	} else {
		img.cached.Store(true)
		f.loaded++
	}
	f.pushFrontLocked(img)
	f.loadedBytes += weight - img.charged
	img.charged = weight
	for f.lruTail != img && (f.loaded > f.maxLoaded || f.loadedBytes > f.maxLoadedBytes) {
		f.evictLocked(f.lruTail)
	}
}

// Trim drops the least recently used images until what the cache alone keeps
// weighs at most room bytes, and returns the most it may weigh then. used
// reports whether a conversion that a [limits.Pool] counts holds the memory
// charged under key ([limits.Budget.ChargeOnce]): dropping that frees
// nothing. A dropped image is read again on its next use.
func (f *Fonts) Trim(room int64, used func(key any) bool) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadedBytes <= room {
		return f.loadedBytes
	}
	var idle int64
	for img := f.lruHead; img != nil; img = img.next {
		idle += img.idle(used)
	}
	for img := f.lruTail; img != nil && idle > room; {
		next := img.prev
		if n := img.idle(used); n > 0 {
			f.evictLocked(img)
			idle -= n
		}
		img = next
	}
	return idle
}

// pushFrontLocked links img at the front of the cache. f.mu is held.
func (f *Fonts) pushFrontLocked(img *fontImage) {
	img.prev, img.next = nil, f.lruHead
	if f.lruHead != nil {
		f.lruHead.prev = img
	}
	f.lruHead = img
	if f.lruTail == nil {
		f.lruTail = img
	}
}

// unlinkLocked removes img from the cache list. f.mu is held.
func (f *Fonts) unlinkLocked(img *fontImage) {
	if img.prev != nil {
		img.prev.next = img.next
	} else {
		f.lruHead = img.next
	}
	if img.next != nil {
		img.next.prev = img.prev
	} else {
		f.lruTail = img.prev
	}
	img.prev, img.next = nil, nil
}

// evictLocked drops img from the cache. What still holds it keeps using
// it. f.mu is held.
func (f *Fonts) evictLocked(img *fontImage) {
	f.unlinkLocked(img)
	img.evicted = true
	img.drop()
	img.cached.Store(false)
	f.loaded--
	f.loadedBytes -= img.charged
	img.charged = 0
}
