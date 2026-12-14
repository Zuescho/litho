// Package officeface holds what Microsoft Office reads from the faces it
// prints a family with, where the faces litho draws the family in record
// otherwise or not at all: the share of a line above the baseline and the
// ascent PowerPoint sets a line by ([LineShares], [Ascent]), and the
// single underline Word, PowerPoint and Excel draw ([Underline]). The
// families are matched without regard to case. A family without an entry
// keeps its face's own metrics. The package has no state and is safe for
// concurrent use.
package officeface
