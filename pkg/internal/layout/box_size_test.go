package layout

import (
	"testing"
	"unsafe"
)

// boxClass is the size class of the Go allocator a [box] stays within, in
// bytes: the next class is 704.
const boxClass = 640

// TestBox_FitsItsSizeClass locks a box within [boxClass] bytes. The
// allocator rounds an object up to a size class: a box of 641 bytes takes
// 704, a tenth more for every box of every document. What few boxes need
// goes behind a pointer, as [boxMove] does.
func TestBox_FitsItsSizeClass(t *testing.T) {
	t.Parallel()
	if size := unsafe.Sizeof(box{}); size > boxClass {
		t.Errorf("box is %d bytes, past its size class of %d: move a field behind a pointer or shrink one", size, boxClass)
	}
}

// TestGroupFx_FitsItsCost locks a [groupFx] within [groupFxCost] bytes,
// a size class of the allocator: the next class is 128, and the budget
// charges every group with effects that much.
func TestGroupFx_FitsItsCost(t *testing.T) {
	t.Parallel()
	if size := unsafe.Sizeof(groupFx{}); size > groupFxCost {
		t.Errorf("groupFx is %d bytes, past its cost of %d", size, groupFxCost)
	}
	if size := unsafe.Sizeof(backdropFx{}); size > backdropCost {
		t.Errorf("backdropFx is %d bytes, past its cost of %d", size, backdropCost)
	}
}

// lineBoxClass is the size class of the Go allocator a [lineBox] stays
// within, in bytes: the next class is 320.
const lineBoxClass = 288

// TestLineBox_FitsItsSizeClass locks a line box within [lineBoxClass]
// bytes. Every line of every document allocates one: a line box of 289
// bytes takes 320, a tenth more for each line. What few lines need goes
// into the padding between the fields or behind a pointer.
func TestLineBox_FitsItsSizeClass(t *testing.T) {
	t.Parallel()
	if size := unsafe.Sizeof(lineBox{}); size > lineBoxClass {
		t.Errorf("lineBox is %d bytes, past its size class of %d: pack a field into the padding or move it behind a pointer", size, lineBoxClass)
	}
}
