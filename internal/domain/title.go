package domain

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// maxOutletWords is the length of the longest outlet name to look for.
const maxOutletWords = 4

var outletSeparators = []string{" - ", " | ", " — ", " – "}

// outletFillers are words of an outlet's name that its host may leave out.
var outletFillers = map[string]struct{}{"the": {}, "news": {}, "blog": {}, "com": {}}

var cveID = regexp.MustCompile(`(?i)CVE-\d{4}-\d{4,}`)

// NormalizeTitle reduces a title to lowercase words separated by single spaces,
// without the name of the outlet at its end.
//
// Only a name that belongs to site is cut: "- The Verge" on theverge.com, but not
// the "- release notes" that tells an article from "- security fixes".
func NormalizeTitle(title string, site Site) string {
	cut, sepLen := -1, 0
	for _, sep := range outletSeparators {
		if i := strings.LastIndex(title, sep); i > cut {
			cut, sepLen = i, len(sep)
		}
	}
	if cut >= 0 && namesSite(titleWords(title[cut+sepLen:]), site) {
		title = title[:cut]
	}
	return strings.Join(titleWords(title), " ")
}

// titleWords splits a title at everything but letters and digits. Two kinds of
// marks stay, because without them different things look the same: one between
// digits, as in "1.26" and "2-1", and the end of "C++" and "C#".
func titleWords(title string) []string {
	runes := []rune(strings.ToLower(title))
	at := func(i int) rune {
		if i < 0 || i >= len(runes) {
			return ' '
		}
		return runes[i]
	}
	var text strings.Builder
	last := ' '
	for i, r := range runes {
		keep := unicode.IsLetter(r) || unicode.IsDigit(r) ||
			(unicode.IsMark(r) && last != ' ') || // an accent, not a part of an emoji
			(unicode.IsDigit(at(i-1)) && unicode.IsDigit(at(i+1))) ||
			((r == '+' || r == '#') && (unicode.IsLetter(last) || last == '+'))
		if !keep {
			r = ' '
		}
		text.WriteRune(r)
		last = r
	}
	return strings.Fields(text.String())
}

// namesSite reports whether the words are the name of the outlet at site.
func namesSite(words []string, site Site) bool {
	if len(words) == 0 || len(words) > maxOutletWords {
		return false
	}
	core := slices.DeleteFunc(slices.Clone(words), func(word string) bool {
		_, isFiller := outletFillers[word]
		return isFiller
	})
	labels := strings.Split(string(site), ".")
	for _, label := range labels[:len(labels)-1] {
		label = strings.ReplaceAll(label, "-", "")
		if spells(label, words) || spells(label, core) {
			return true
		}
	}
	return false
}

// spells reports whether a host label is made of the words, either whole, as in
// arstechnica, or with several words shortened, as in nytimes and ft. A single
// word must be whole: "- tests" doesn't name t.me.
func spells(label string, words []string) bool {
	return label != "" &&
		(label == strings.Join(words, "") || len(words) > 1 && abbreviates(label, words))
}

func abbreviates(label string, words []string) bool {
	if len(words) == 0 {
		return label == ""
	}
	for n := 1; n <= len(words[0]) && strings.HasPrefix(label, words[0][:n]); n++ {
		if abbreviates(label[n:], words[1:]) {
			return true
		}
	}
	return false
}

// TokenSetRatio compares the sets of words of two normalized titles, from 0 for
// nothing in common to 100. It is the token_set_ratio of the RapidFuzz library, so
// a title whose words are all in the other one scores 100 too.
func TokenSetRatio(a, b string) float64 {
	wordsA, wordsB := wordSet(a), wordSet(b)
	var shared, onlyA, onlyB []string
	for _, word := range slices.Sorted(maps.Keys(wordsA)) {
		if _, ok := wordsB[word]; ok {
			shared = append(shared, word)
		} else {
			onlyA = append(onlyA, word)
		}
	}
	for _, word := range slices.Sorted(maps.Keys(wordsB)) {
		if _, ok := wordsA[word]; !ok {
			onlyB = append(onlyB, word)
		}
	}
	if len(shared) > 0 && (len(onlyA) == 0 || len(onlyB) == 0) {
		return 100
	}
	common := strings.Join(shared, " ")
	fullA := strings.Join(slices.Concat(shared, onlyA), " ")
	fullB := strings.Join(slices.Concat(shared, onlyB), " ")
	best := ratio(fullA, fullB)
	if common != "" {
		best = max(best, ratio(common, fullA), ratio(common, fullB))
	}
	return best
}

func wordSet(title string) map[string]struct{} {
	set := map[string]struct{}{}
	for word := range strings.FieldsSeq(title) {
		set[word] = struct{}{}
	}
	return set
}

// ratio is the similarity of two strings, from 0 to 100, by the Levenshtein
// distance in which a replaced character counts as one deleted and one inserted.
func ratio(a, b string) float64 {
	runesA, runesB := []rune(a), []rune(b)
	total := len(runesA) + len(runesB)
	if total == 0 {
		return 0
	}
	row := make([]int, len(runesB)+1)
	for j := range row {
		row[j] = j
	}
	for i, ra := range runesA {
		diagonal := row[0]
		row[0] = i + 1
		for j, rb := range runesB {
			distance := min(row[j], row[j+1]) + 1
			if ra == rb {
				distance = diagonal
			}
			diagonal, row[j+1] = row[j+1], distance
		}
	}
	return 100 * (1 - float64(row[len(runesB)])/float64(total))
}

// CVEIDs returns the distinct CVE ids in the texts, in upper case.
func CVEIDs(texts ...string) map[string]struct{} {
	ids := map[string]struct{}{}
	for _, text := range texts {
		for _, id := range cveID.FindAllString(text, -1) {
			ids[strings.ToUpper(id)] = struct{}{}
		}
	}
	return ids
}
