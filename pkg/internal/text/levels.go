package text

import "context"

// Levels returns the embedding level of each character of the paragraph
// text whose base direction is base (UAX #9, X1 to I2, and L1 with text
// as one line): even levels run left to right, odd ones right to left. A
// character X9 removes takes the level of the character before it. A
// text of no right-to-left character and no explicit formatting
// character in a left-to-right paragraph is all at level 0. A paragraph
// separator in text ends every embedding, override and isolate (X8); a
// long text resolved in pieces keeps them across each cut. ctx's error
// stops it between two pieces of a long text.
func Levels(ctx context.Context, text []rune, base Direction) ([]int8, error) {
	at := make([]int, len(text))
	for i := range at {
		at[i] = i
	}
	return resolveLevels(ctx, text, at, base, separatorEnds)
}
