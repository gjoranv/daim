package output

// style renders the text roles of the human hit list. Its zero value is the
// plain renderer, which is what a piped run, a redirected run, and a NO_COLOR
// run all use: styling is opt-in per invocation, decided by the caller that
// knows the destination, so the bytes a script or an agent reads never change.
//
// The palette is deliberately narrow: one code per thing a reader needs to tell
// apart. Emphasis separates a title from its subordinate lines, dimming pushes the
// fetch handle and the classification into the background, and the markers carry
// three distinct meanings: an entry less curated than its class implies, one more
// curated than its class implies, and a partial match, which is a caveat about the
// query rather than the content. Colors beyond those would encode nothing.
type style struct{ on bool }

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

// wrap styles text unless styling is off, in which case it returns the exact
// bytes the unstyled path would have written. Empty text is left alone so a
// reset sequence never trails nothing.
func (s style) wrap(code, text string) string {
	if !s.on || text == "" {
		return text
	}
	return code + text + ansiReset
}

// emphasis marks the line a reader scans for: the hit's title.
func (s style) emphasis(text string) string { return s.wrap(ansiBold, text) }

// subdued marks what a reader needs only after the title has interested them:
// the id and the source classification.
func (s style) subdued(text string) string { return s.wrap(ansiDim, text) }

// caution marks an entry less curated than its class of source implies.
func (s style) caution(text string) string { return s.wrap(ansiYellow, text) }

// affirm marks an entry more curated than its class of source implies.
func (s style) affirm(text string) string { return s.wrap(ansiGreen, text) }

// notice marks a hit the query matched only in part.
func (s style) notice(text string) string { return s.wrap(ansiCyan, text) }
