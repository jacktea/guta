package vault

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// mixedTokenizerName is the stable name of the FTS5 tokenizer registered on
// every local SQLite connection opened by Guta.
//
// It is deliberately independent of the product name: FTS5 stores the tokenizer
// name inside the table schema, so renaming the application must never rename
// this tokenizer or existing index databases stop opening.
const mixedTokenizerName = "mixed_cjk"

// legacyMixedTokenizerNames lists tokenizer names that earlier releases
// registered under the old product name (the project was renamed from gota to
// guta). They stay registered on every connection so index databases created by
// those releases keep working without a manual rebuild.
var legacyMixedTokenizerNames = []string{"gota_mixed", "guta_mixed"}

// mixedTokenizerNames returns every tokenizer name that must be registered on a
// local SQLite connection, current name first.
func mixedTokenizerNames() []string {
	names := make([]string, 0, len(legacyMixedTokenizerNames)+1)
	names = append(names, mixedTokenizerName)
	return append(names, legacyMixedTokenizerNames...)
}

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
