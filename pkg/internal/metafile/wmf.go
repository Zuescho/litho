package metafile

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"fmt"
	"image"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The WMF record functions ([MS-WMF] 2.1.1.1) the reader acts on.
const (
	metaEOF                   = 0x0000
	metaSaveDC                = 0x001E
	metaSetBkMode             = 0x0102
	metaSetMapMode            = 0x0103
	metaSetROP2               = 0x0104
	metaSetPolyFillMode       = 0x0106
	metaSetTextCharExtra      = 0x0108
	metaRestoreDC             = 0x0127
	metaSelectClipRegion      = 0x012C
	metaSelectObject          = 0x012D
	metaSetTextAlign          = 0x012E
	metaDIBCreatePatternBrush = 0x0142
	metaDeleteObject          = 0x01F0
	metaCreatePatternBrush    = 0x01F9
	metaCreatePalette         = 0x00F7
	metaSetBkColor            = 0x0201
	metaSetTextColor          = 0x0209
	metaSetWindowOrg          = 0x020B
	metaSetWindowExt          = 0x020C
	metaOffsetWindowOrg       = 0x020F
	metaLineTo                = 0x0213
	metaMoveTo                = 0x0214
	metaPolygon               = 0x0324
	metaPolyline              = 0x0325
	metaScaleWindowExt        = 0x0410
	metaExcludeClipRect       = 0x0415
	metaIntersectClipRect     = 0x0416
	metaEllipse               = 0x0418
	metaRectangle             = 0x041B
	metaSetPixel              = 0x041F
	metaTextOut               = 0x0521
	metaPolyPolygon           = 0x0538
	metaRoundRect             = 0x061C
	metaPatBlt                = 0x061D
	metaEscape                = 0x0626
	metaCreateRegion          = 0x06FF
	metaArc                   = 0x0817
	metaPie                   = 0x081A
	metaChord                 = 0x0830
	metaBitBlt                = 0x0922
	metaDIBBitBlt             = 0x0940
	metaExtTextOut            = 0x0A32
	metaStretchBlt            = 0x0B23
	metaDIBStretchBlt         = 0x0B41
	metaSetDIBToDev           = 0x0D33
	metaStretchDIB            = 0x0F43
	metaCreatePenIndirect     = 0x02FA
	metaCreateFontIndirect    = 0x02FB
	metaCreateBrushIndirect   = 0x02FC
)

// placeableKey opens a placeable WMF ([MS-WMF] 2.3.2.3, META_PLACEABLE).
const placeableKey = 0x9AC6CDD7

// placeableSize is the bytes of the placeable record before the header.
const placeableSize = 22

// wmfcComment is the comment identifier of the escape records that carry
// an EMF ([MS-WMF] 2.3.6.2 META_ESCAPE_ENHANCED_METAFILE: "WMFC").
const wmfcComment = 0x43464D57

// isWMF reports whether data opens with a WMF header, placeable or not.
func isWMF(data []byte) bool {
	return bytes.HasPrefix(data, []byte{0xD7, 0xCD, 0xC6, 0x9A}) || bytes.HasPrefix(data, []byte{1, 0, 9, 0}) || bytes.HasPrefix(data, []byte{2, 0, 9, 0})
}

// wmfFile is a WMF's header and records.
type wmfFile struct {
	// bbox is the placeable record's bounding box in logical units, inch
	// its logical units an inch; inch is 0 for a WMF without one.
	bbox    box
	inch    float64
	records []byte
}

// readWMF reads a WMF's placeable record and header ([MS-WMF] 2.3.2).
func readWMF(data []byte) (wmfFile, error) {
	var f wmfFile
	r := &rec{b: data}
	off := 0
	if r.u32(0) == placeableKey {
		f.bbox = box{float64(r.i16(6)), float64(r.i16(8)), float64(r.i16(10)), float64(r.i16(12))}
		f.inch = float64(r.u16(14))
		off = placeableSize
	}
	typ, hs := r.u16(off), r.u16(off+2)
	if r.bad || (typ != 1 && typ != 2) || hs != 9 {
		return wmfFile{}, fmt.Errorf("%w: no WMF header", ErrMalformed)
	}
	off += 18
	if off > len(data) {
		return wmfFile{}, fmt.Errorf("%w: a WMF header that does not read", ErrMalformed)
	}
	f.records = data[off:]
	return f, nil
}

// wmfRecords calls fn with each record's function and parameters (the
// record past its six-byte head), until fn returns false, the EOF record
// or a record that does not fit, which it reports as malformed.
func (p *player) wmfRecords(recs []byte, fn func(fn uint16, r *rec) bool) {
	off, n := 0, 0
	for off+6 <= len(recs) && !p.done {
		if n%100 == 0 && p.ctx.Err() != nil {
			p.done, p.fatal = true, p.ctx.Err()
			return
		}
		if n >= maxRecords {
			p.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("records past %d were left out", maxRecords))
			return
		}
		n++
		words := binary.LittleEndian.Uint32(recs[off:])
		f := binary.LittleEndian.Uint16(recs[off+4:])
		if words < 3 || uint64(words)*2 > uint64(len(recs)-off) {
			p.malformed(fmt.Sprintf("WMF record 0x%04X", f))
			return
		}
		size := int(words) * 2 // fits int: at most len(recs)-off, checked above
		if f == metaEOF {
			return
		}
		r := &rec{b: recs[off+6 : off+size]}
		off += size
		if !fn(f, r) {
			return
		}
		if r.bad && !p.done {
			p.malformed(fmt.Sprintf("WMF record 0x%04X", f))
		}
	}
}

// embeddedEMF returns the EMF a WMF's comment records carry, nil when they
// carry none or an incomplete one ([MS-WMF] 2.3.6.2).
func (p *player) embeddedEMF(recs []byte) []byte {
	var emf []byte
	var want uint32
	sub := &player{ctx: p.ctx, warned: map[string]bool{}}
	sub.wmfRecords(recs, func(fn uint16, r *rec) bool {
		if fn != metaEscape || r.u16(0) != 15 {
			return true
		}
		n := int(r.u16(2))
		b := r.bytes(4, n)
		if b == nil {
			r.bad = false
			return true
		}
		c := &rec{b: b}
		if c.u32(0) != wmfcComment || c.u32(4) != 1 {
			return true
		}
		size, total := c.u32(22), c.u32(30)
		if c.bad || len(b) < 34 || int64(size) > int64(len(b)-34) {
			return false
		}
		if want == 0 {
			want = total
			if uint64(total) > uint64(len(recs)) {
				return false
			}
		}
		emf = append(emf, b[34:34+size]...)
		return uint64(len(emf)) < uint64(want)
	})
	if want == 0 || uint64(len(emf)) != uint64(want) || !isEMF(emf) {
		return nil
	}
	return emf
}

// playWMF plays a WMF's records and returns its frame in device units and
// its natural size in points. A WMF draws in its logical units: the
// placeable record's box, else the first window the records set, is the
// frame, and a later window maps onto it ([MS-WMF] 3.1.5).
func (p *player) playWMF(data []byte) (frame box, w, h float64, err error) {
	f, err := readWMF(data)
	if err != nil {
		return box{}, 0, 0, err
	}
	if emf := p.embeddedEMF(f.records); emf != nil {
		return p.playEMF(emf)
	}
	p.wmf = true
	ref := f.bbox.norm()
	if f.inch == 0 || ref.w() == 0 || ref.h() == 0 {
		ref = p.firstWindow(f.records)
	}
	p.ref = ref
	if ref.w() != 0 && ref.h() != 0 {
		p.dc.winOrg = pt{X: ref.x0, Y: ref.y0}
		p.dc.winExt = pt{X: ref.w(), Y: ref.h()}
	}
	p.wmfRecords(f.records, func(fn uint16, r *rec) bool {
		p.wmfRecord(fn, r)
		return true
	})
	p.flushStroke()
	if p.fatal != nil {
		return box{}, 0, 0, p.fatal
	}
	frame = ref
	if frame.w() == 0 || frame.h() == 0 {
		frame = p.drawn
	}
	inch := f.inch
	if inch <= 0 {
		// A WMF without a placeable record states no size: its logical
		// units are taken as twips, the unit Office writes them in.
		inch = 1440
	}
	w, h = frame.w()/inch*72, frame.h()/inch*72
	return frame, w, h, nil
}

// firstWindow returns the window the records set before they draw, an
// empty box when they set none.
func (p *player) firstWindow(recs []byte) box {
	var org, ext pt
	var hasExt bool
	sub := &player{ctx: p.ctx, warned: map[string]bool{}}
	sub.wmfRecords(recs, func(fn uint16, r *rec) bool {
		switch fn {
		case metaSetWindowOrg:
			org = pt{X: float64(r.i16(2)), Y: float64(r.i16(0))}
		case metaSetWindowExt:
			ext = pt{X: float64(r.i16(2)), Y: float64(r.i16(0))}
			hasExt = ext.X != 0 && ext.Y != 0
			return false
		}
		return true
	})
	if !hasExt {
		return box{}
	}
	return box{org.X, org.Y, org.X + ext.X, org.Y + ext.Y}
}

// wmfRect reads a rectangle stored bottom, right, top, left from off, as
// the WMF drawing records store it ([MS-WMF] 2.3.3.17 META_RECTANGLE).
func wmfRect(r *rec, off int) box {
	return box{float64(r.i16(off + 6)), float64(r.i16(off + 4)), float64(r.i16(off + 2)), float64(r.i16(off))}
}

// wmfPoint reads a point stored y, x from off.
func wmfPoint(r *rec, off int) pt {
	return pt{X: float64(r.i16(off + 2)), Y: float64(r.i16(off))}
}

// wmfPoints reads n points stored x, y from off ([MS-WMF] 2.2.2.16 PointS).
func wmfPoints(r *rec, off, n int) []pt {
	if n < 0 || !r.has(off, 4*n) {
		return nil
	}
	out := make([]pt, n)
	for i := range out {
		out[i] = pt{X: float64(r.i16(off + 4*i)), Y: float64(r.i16(off + 4*i + 2))}
	}
	return out
}

// wmfRecord plays one WMF record, r holding its parameters.
func (p *player) wmfRecord(fn uint16, r *rec) {
	if fn != metaLineTo && fn != metaMoveTo {
		p.flushStroke()
	}
	d := p.dc
	switch fn {
	case metaSaveDC:
		p.save()
	case metaRestoreDC:
		p.restore(int(r.i16(0)))
	case metaSetBkMode:
		d.bkMode = int(r.u16(0) & 3)
	case metaSetMapMode:
		if v := int(r.u16(0)); v >= mmText && v <= mmAnisotropic {
			d.mapMode = v
		}
	case metaSetROP2:
		d.rop2 = int(r.u16(0) & 0xFF)
	case metaSetPolyFillMode:
		if r.u16(0) == 2 {
			d.fillRule = typeset.NonZero
		} else {
			d.fillRule = typeset.EvenOdd
		}
	case metaSetTextCharExtra:
		d.charExtra = float64(r.i16(0))
	case metaSetTextAlign:
		d.textAlign = uint32(r.u16(0))
	case metaSetBkColor:
		d.bkColor = colorRef(r.u32(0))
	case metaSetTextColor:
		d.textColor = colorRef(r.u32(0))
	case metaSetWindowOrg:
		d.winOrg = wmfPoint(r, 0)
	case metaSetWindowExt:
		if v := wmfPoint(r, 0); v.X != 0 && v.Y != 0 {
			d.winExt = v
		}
	case metaOffsetWindowOrg:
		o := wmfPoint(r, 0)
		d.winOrg = pt{X: d.winOrg.X + o.X, Y: d.winOrg.Y + o.Y}
	case metaScaleWindowExt:
		yd, yn, xd, xn := float64(r.i16(0)), float64(r.i16(2)), float64(r.i16(4)), float64(r.i16(6))
		if xd != 0 && yd != 0 && xn != 0 && yn != 0 {
			d.winExt = pt{X: float64(d.winExt.X*xn) / xd, Y: float64(d.winExt.Y*yn) / yd}
		}
	case metaMoveTo:
		p.moveTo(wmfPoint(r, 0))
	case metaLineTo:
		p.lineTo(wmfPoint(r, 0))
	case metaPolygon, metaPolyline:
		pts := wmfPoints(r, 2, int(r.i16(0)))
		if !r.bad {
			p.polyline(pts, fn == metaPolygon)
		}
	case metaPolyPolygon:
		n := int(r.u16(0))
		if !r.has(2, 2*n) {
			return
		}
		at := 2 + 2*n
		polys := make([][]pt, 0, n)
		for i := range n {
			c := int(r.u16(2 + 2*i))
			pts := wmfPoints(r, at, c)
			if r.bad {
				return
			}
			polys = append(polys, pts)
			at += 4 * c
		}
		p.polyPolygon(polys, true)
	case metaRectangle:
		if b := wmfRect(r, 0); !r.bad {
			p.rectangle(b)
		}
	case metaEllipse:
		if b := wmfRect(r, 0); !r.bad {
			p.ellipse(b)
		}
	case metaRoundRect:
		ch, cw := float64(r.i16(0)), float64(r.i16(2))
		if b := wmfRect(r, 4); !r.bad {
			p.roundRect(b, cw, ch)
		}
	case metaArc, metaPie, metaChord:
		e, s, b := wmfPoint(r, 0), wmfPoint(r, 4), wmfRect(r, 8)
		if r.bad {
			return
		}
		kind := map[uint16]int{metaArc: arcOpen, metaPie: arcPie, metaChord: arcChord}[fn]
		p.arc(b, s, e, kind)
	case metaSetPixel:
		c, q := r.u32(0), wmfPoint(r, 4)
		if r.bad || !p.charge(pixelPoints) {
			return
		}
		a := apply(p.matrix(), q)
		p.paint(&typeset.Path{Ops: rectOps(box{a.X, a.Y, a.X + 1, a.Y + 1}), Fill: &typeset.Fill{Color: colorRef(c)}})
	case metaIntersectClipRect, metaExcludeClipRect:
		b := wmfRect(r, 0)
		if r.bad {
			return
		}
		m := p.matrix()
		a, c := apply(m, pt{X: b.x0, Y: b.y0}), apply(m, pt{X: b.x1, Y: b.y1})
		p.intersectClip([]box{{a.X, a.Y, c.X, c.Y}}, fn == metaExcludeClipRect)
	case metaSelectClipRegion:
		o := p.object(uint32(r.u16(0)))
		if o == nil || o.region == nil {
			p.setClip(nil, 5)
			return
		}
		p.selectObject(uint32(r.u16(0)))
	case metaSelectObject:
		p.selectObject(uint32(r.u16(0)))
	case metaDeleteObject:
		p.deleteObject(uint32(r.u16(0)))
	case metaCreatePenIndirect:
		style, width, c := uint32(r.u16(0)), float64(r.i16(2)), r.u32(6)
		if !r.bad {
			p.add(object{pen: &pen{style: style, width: width, color: colorRef(c)}})
		}
	case metaCreateBrushIndirect:
		style, c, hatch := uint32(r.u16(0)), r.u32(2), uint32(r.u16(6))
		if !r.bad {
			p.add(object{brush: &brush{style: style, color: colorRef(c), hatch: hatch}})
		}
	case metaCreateFontIndirect:
		p.add(object{font: wmfFont(r)})
	case metaDIBCreatePatternBrush:
		style, usage := r.u16(0), uint32(r.u16(2))
		b := &brush{style: bsDIBPatternPT, color: d.textColor}
		if style == bsPattern {
			// A Bitmap16 pattern ([MS-WMF] 2.2.2.1) has no colour table: it
			// draws in the text colour.
			b.style = bsSolid
		} else if src, err := p.bitmap(r.b[min(4, len(r.b)):], nil, usage, nil, pixelOps{}); err == nil {
			b.pattern = src
		} else if p.stop(err) {
			return
		}
		p.add(object{brush: b})
	case metaCreatePatternBrush:
		p.add(object{brush: &brush{style: bsSolid, color: d.textColor}})
	case metaCreatePalette:
		p.add(object{})
	case metaCreateRegion:
		// The region's bounding rectangle ([MS-WMF] 2.2.1.5) stands for
		// its scans.
		b := box{float64(r.i16(14)), float64(r.i16(16)), float64(r.i16(18)), float64(r.i16(20))}
		if r.bad {
			r.bad = false
			p.add(object{region: []box{}})
			return
		}
		m := p.matrix()
		a, c := apply(m, pt{X: b.x0, Y: b.y0}), apply(m, pt{X: b.x1, Y: b.y1})
		p.add(object{region: []box{{a.X, a.Y, c.X, c.Y}}})
	case metaTextOut:
		n := int(r.i16(0))
		if n < 0 || n > maxTextChars {
			p.warn(warn.LimitReached, warn.Omitted, fmt.Sprintf("text past %d characters a record was left out", maxTextChars))
			return
		}
		s := r.bytes(2, n)
		at := 2 + n + n%2
		q := wmfPoint(r, at)
		if r.bad {
			return
		}
		p.drawText(q, byteRun(s, d.font.charset, nil), 0, nil)
	case metaExtTextOut:
		q := wmfPoint(r, 0)
		n, opts := int(r.i16(4)), uint32(r.u16(6))
		if r.bad || n < 0 {
			return
		}
		n = min(n, maxTextChars)
		at := 8
		var rect *box
		if opts&(etoOpaque|etoClipped) != 0 {
			b := box{float64(r.i16(8)), float64(r.i16(10)), float64(r.i16(12)), float64(r.i16(14))}
			rect = &b
			at = 16
		}
		s := r.bytes(at, n)
		if r.bad {
			return
		}
		var dx []float64
		if dxAt := at + n + n%2; r.has(dxAt, 2*n) {
			dx = make([]float64, n)
			for i := range dx {
				dx[i] = float64(r.i16(dxAt + 2*i))
			}
		} else {
			r.bad = false
		}
		p.drawText(q, byteRun(s, d.font.charset, dx), opts, rect)
	case metaPatBlt:
		rop := r.u32(0)
		h, w, y, x := float64(r.i16(4)), float64(r.i16(6)), float64(r.i16(8)), float64(r.i16(10))
		if !r.bad {
			p.blit(blitArgs{dst: box{x, y, x + w, y + h}, rop: rop})
		}
	case metaDIBBitBlt, metaDIBStretchBlt, metaStretchDIB, metaSetDIBToDev:
		p.wmfBitmap(fn, r)
	case metaBitBlt, metaStretchBlt:
		p.unsupported("device-dependent bitmap")
	case metaEscape:
	}
}

// add stores o in the lowest free slot of the table, as a WMF's object
// records do ([MS-WMF] 3.1.4.1). The free slots come from a heap, so that
// a full table of [maxObjects] costs no scan a record.
func (p *player) add(o object) {
	for p.free.Len() > 0 {
		i := heap.Pop(&p.free).(uint32)                 //nolint:forcetypeassert // the heap holds uint32 indexes alone
		if i < uint32(len(p.objs)) && !p.objs[i].used { //nolint:gosec // the table holds at most maxObjects entries
			o.used = true
			p.objs[i] = o
			return
		}
	}
	p.put(uint32(len(p.objs)), o) //nolint:gosec // the table holds at most maxObjects entries
}

// wmfFont reads a Font object ([MS-WMF] 2.2.1.2).
func wmfFont(r *rec) *font {
	f := &font{
		height:     float64(r.i16(0)),
		width:      float64(r.i16(2)),
		escapement: float64(r.i16(4)),
		weight:     int(r.i16(8)),
		italic:     r.u8(10) != 0,
		underline:  r.u8(11) != 0,
		strikeout:  r.u8(12) != 0,
		charset:    r.u8(13),
	}
	var name []byte
	for i := 18; i < len(r.b) && i < 18+32; i++ {
		if r.b[i] == 0 {
			break
		}
		name = append(name, r.b[i])
	}
	f.face = string(byteRun(name, 0, nil).runes)
	r.bad = false
	if f.weight < 0 || f.weight > 1000 {
		f.weight = 400
	}
	return f
}

// wmfBitmap plays a WMF bitmap record whose bitmap is device-independent
// ([MS-WMF] 2.3.1.2 DIBBITBLT, 2.3.1.3 DIBSTRETCHBLT, 2.3.1.6
// STRETCHDIB, 2.3.1.4 SETDIBTODEV). A DIBBITBLT or DIBSTRETCHBLT without
// a bitmap fills with the brush, as PATBLT does.
func (p *player) wmfBitmap(fn uint16, r *rec) {
	words := (len(r.b) + 6) / 2
	noBitmap := words == int(fn>>8)+3
	rop := r.u32(0)
	var a blitArgs
	switch fn {
	case metaDIBBitBlt:
		sy, sx := int(r.i16(4)), int(r.i16(6))
		at := 8
		if noBitmap {
			at = 10
		}
		h, w, y, x := float64(r.i16(at)), float64(r.i16(at+2)), float64(r.i16(at+4)), float64(r.i16(at+6))
		a = blitArgs{dst: box{x, y, x + w, y + h}, src: image.Rect(sx, sy, sx+int(w), sy+int(h)), rop: rop}
		if !noBitmap {
			a.bmi = r.b[min(at+8, len(r.b)):]
		}
	case metaDIBStretchBlt:
		sh, sw, sy, sx := int(r.i16(4)), int(r.i16(6)), int(r.i16(8)), int(r.i16(10))
		at := 12
		if noBitmap {
			at = 14
		}
		h, w, y, x := float64(r.i16(at)), float64(r.i16(at+2)), float64(r.i16(at+4)), float64(r.i16(at+6))
		a = blitArgs{dst: box{x, y, x + w, y + h}, src: image.Rect(sx, sy, sx+sw, sy+sh), rop: rop}
		if !noBitmap {
			a.bmi = r.b[min(at+8, len(r.b)):]
		}
	case metaStretchDIB:
		usage := uint32(r.u16(4))
		sh, sw, sy, sx := int(r.i16(6)), int(r.i16(8)), int(r.i16(10)), int(r.i16(12))
		h, w, y, x := float64(r.i16(14)), float64(r.i16(16)), float64(r.i16(18)), float64(r.i16(20))
		a = blitArgs{dst: box{x, y, x + w, y + h}, src: image.Rect(sx, sy, sx+sw, sy+sh), rop: rop, usage: usage, bottomUp: true}
		a.bmi = r.b[min(22, len(r.b)):]
	case metaSetDIBToDev:
		usage := uint32(r.u16(0))
		sy, sx := int(r.i16(6)), int(r.i16(8))
		h, w, y, x := float64(r.i16(10)), float64(r.i16(12)), float64(r.i16(14)), float64(r.i16(16))
		a = blitArgs{dst: box{x, y, x + w, y + h}, src: image.Rect(sx, sy, sx+int(w), sy+int(h)), rop: ropSrcCopy, usage: usage, bottomUp: true}
		a.bmi = r.b[min(18, len(r.b)):]
	}
	if r.bad {
		return
	}
	a.opacity = 1
	p.blit(a)
}
