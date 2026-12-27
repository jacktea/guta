package vault

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// mixedTokenizerName is the FTS5 tokenizer registered on every local SQLite
// connection opened by Guta.
const mixedTokenizerName = "guta_mixed"

// mixedTokenizer implements a deterministic Chinese/English mixed tokenizer:
//   - contiguous Han runs emit per-character tokens and overlapping bigrams
//     (bigram shares the character's token position so phrase queries and
//     single-character queries both match);
//   - other letters/digits emit lower-cased word tokens, which FTS5 can query
//     with prefix syntax (word*).
type mixedTokenizer struct{}

func newMixedTokenizer(_ []string) (fts5.Tokenizer, error) {
	return mixedTokenizer{}, nil
}

func isWordRune(r rune) bool {
	if unicode.Is(unicode.Han, r) {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || unicode.Is(unicode.Mn, r)
}

func (mixedTokenizer) Tokenize(_ fts5.TokenizeFlag, text, _ string, token fts5.TokenCallback) error {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		switch {
		case unicode.Is(unicode.Han, r):
			type hanRune struct {
				r          rune
				start, end int
			}
			var run []hanRune
			j := i
			for j < len(text) {
				r2, sz2 := utf8.DecodeRuneInString(text[j:])
				if !unicode.Is(unicode.Han, r2) {
					break
				}
				run = append(run, hanRune{r: r2, start: j, end: j + sz2})
				j += sz2
			}
			for k, hr := range run {
				if err := token(0, string(hr.r), hr.start, hr.end); err != nil {
					return err
				}
				if k+1 < len(run) {
					next := run[k+1]
					bigram := string(hr.r) + string(next.r)
					if err := token(fts5.TOKEN_COLOCATED, bigram, hr.start, next.end); err != nil {
						return err
					}
				}
			}
			i = j
		case isWordRune(r):
			var b strings.Builder
			j := i
			for j < len(text) {
				r2, sz2 := utf8.DecodeRuneInString(text[j:])
				if !isWordRune(r2) {
					break
				}
				b.WriteRune(unicode.ToLower(r2))
				j += sz2
			}
			if err := token(0, b.String(), i, j); err != nil {
				return err
			}
			i = j
		default:
			i += size
		}
	}
	return nil
}
