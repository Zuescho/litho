package csv

import "strings"

// The bounds of the part of a file its separator is read from. Anti-DoS
// guards, not spec-mandated: the first records tell a file's separator, and
// the detection goes over them once a file.
const (
	maxSampleBytes   = 64 << 10
	maxSampleRecords = 1000
)

// commonSeparators are the separators [detectSeparator] tells apart, the
// default first.
var commonSeparators = [...]byte{',', ';', '\t', '|'}

// sampled is one record of a sample: how many times each of
// [commonSeparators] stands outside quotes in it, and how many commas are no
// decimal comma for each of the others: a comma between two digits, alone
// in the field the other separator ends.
type sampled struct {
	count, plain [len(commonSeparators)]int
}

// detectSeparator returns the separator of the fields of text, one of
// [commonSeparators], read from its first records.
//
// The separator of a file stands as many times in every record. The comma
// keeps every file it fits, even one another separator fits as well. Another
// separator replaces it where more records agree on it, at least four in
// five, and where every comma of the sample is a decimal comma once that
// separator splits the records, or there is none, when at least two records in
// three hold it and no fewer agree on it. Anything less clear leaves the comma
// (RFC 4180, 2).
func detectSeparator(text string) rune {
	recs := sample(text)
	comma, _, _ := agreement(recs, 0)
	best, bestAgree, bestMode := 0, 0, 0
	for k := 1; k < len(commonSeparators); k++ {
		agree, held, mode := agreement(recs, k)
		plain := 0
		for _, r := range recs {
			plain += r.plain[k]
		}
		if (agree <= comma || agree*5 < len(recs)*4) && (plain > 0 || agree < comma || held*3 < len(recs)*2) {
			continue
		}
		if held > 0 && (agree > bestAgree || agree == bestAgree && mode > bestMode) {
			best, bestAgree, bestMode = k, agree, mode
		}
	}
	return rune(commonSeparators[best])
}

// agreement returns how many of recs hold the k-th separator the most common
// number of times, that number, and how many hold it at all.
func agreement(recs []sampled, k int) (agree, held, mode int) {
	counts := map[int]int{}
	for _, r := range recs {
		if n := r.count[k]; n > 0 {
			held++
			counts[n]++
			if c := counts[n]; c > agree || c == agree && n > mode {
				agree, mode = c, n
			}
		}
	}
	return agree, held, mode
}

// sample reads the first records of text that are not blank: whole ones,
// unless the first is longer than the sample. A quote that opens a field
// hides the separators up to the quote that closes it; when none closes the
// first record's, quotes are characters.
func sample(text string) []sampled {
	cut := len(text) > maxSampleBytes
	text = text[:min(len(text), maxSampleBytes)]
	recs, open := sampleRecords(text, cut, true)
	if len(recs) == 0 && open {
		recs, _ = sampleRecords(text, cut, false)
	}
	return recs
}

// sampleRecords reads the records of text, whose end cuts a record when cut
// is set, and reports whether the text ends inside quotes; quoted reads
// quotes at all.
func sampleRecords(text string, cut, quoted bool) (recs []sampled, open bool) {
	var (
		r     sampled
		blank = true
		// fieldStart is set where a quote opens a field.
		fieldStart = true
		// commas counts, for each other separator, the commas of the field
		// it is about to end, and decimal tells whether the last is one
		// between two digits.
		commas  [len(commonSeparators)]int
		decimal [len(commonSeparators)]bool
	)
	endField := func(k int) {
		if commas[k] > 1 || commas[k] == 1 && !decimal[k] {
			r.plain[k] += commas[k]
		}
		commas[k], decimal[k] = 0, false
	}
	endRecord := func() {
		for k := range commonSeparators {
			endField(k)
		}
		if !blank {
			recs = append(recs, r)
		}
		r, blank, fieldStart = sampled{}, true, true
	}
	digit := func(i int) bool { return i >= 0 && i < len(text) && text[i] >= '0' && text[i] <= '9' }
	for i := 0; i < len(text) && len(recs) < maxSampleRecords; i++ {
		c := text[i]
		if c == quote && fieldStart && quoted {
			end := closingQuote(text, i)
			if end < 0 {
				return recs, true
			}
			i, blank, fieldStart = end, false, false
			continue
		}
		if c == '\n' || c == '\r' {
			endRecord()
			continue
		}
		if c != ' ' {
			blank, fieldStart = false, false
		}
		k := strings.IndexByte(string(commonSeparators[:]), c)
		if k < 0 {
			continue
		}
		r.count[k]++
		fieldStart = true
		if k == 0 {
			for o := range commas {
				commas[o]++
				decimal[o] = digit(i-1) && digit(i+1)
			}
			continue
		}
		endField(k)
	}
	if !cut || len(recs) == 0 {
		endRecord()
	}
	return recs, false
}

// closingQuote returns the index of the quote that closes the field text[at]
// opens, a doubled quote being a character of it, -1 for none.
func closingQuote(text string, at int) int {
	for i := at + 1; i < len(text); i++ {
		if text[i] != quote {
			continue
		}
		if i+1 < len(text) && text[i+1] == quote {
			i++
			continue
		}
		return i
	}
	return -1
}
