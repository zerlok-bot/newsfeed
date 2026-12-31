package domain

import (
	"strings"
	"time"
	"unicode"
)

const (
	// EventWindow is how long after its last post an event takes in articles that
	// only look alike.
	EventWindow = 72 * time.Hour

	// EventRetention is how long an event is kept after its last post.
	EventRetention = 30 * 24 * time.Hour

	minTitleRatio = 90

	// A title such as "Release notes" or "Breaking" says too little to tell
	// stories apart.
	minTitleWords = 3

	// wordsPerExtra is how many words two titles must share for each word that only
	// the longer one has. TokenSetRatio ignores such words.
	wordsPerExtra = 5
)

// EventID identifies an event: the articles about the same news.
type EventID int64

// Story is what an article is recognized by.
type Story struct {
	title string // normalized
	// words are the title's words without their grammatical endings.
	words map[string]struct{}
	cves  map[string]struct{}
}

// NewStory reads the story of an article from its title and text.
func NewStory(title, text string, site Site) Story {
	story := Story{title: NormalizeTitle(title, site), words: map[string]struct{}{}, cves: CVEIDs(title, text)}
	for word := range strings.FieldsSeq(story.title) {
		story.words[stem(word)] = struct{}{}
	}
	return story
}

// Title is the normalized title.
func (s Story) Title() string { return s.title }

// EventStory is a story already filed under an event.
type EventStory struct {
	Event EventID
	Story Story
}

// MatchEvent picks the event a new story belongs to: the one with the most similar
// title or, when no title is similar enough, one that shares a CVE id. Between
// equals the first in known wins.
func MatchEvent(story Story, known []EventStory) (EventID, bool) {
	var (
		best      EventID
		bestRatio float64
		byCVE     EventID
		sharesCVE bool
	)
	for _, other := range known {
		if !sharesCVE && overlap(story.cves, other.Story.cves) {
			byCVE, sharesCVE = other.Event, true
		}
		if !mayShareTitle(story, other.Story) {
			continue
		}
		if ratio := TokenSetRatio(story.title, other.Story.title); ratio >= minTitleRatio && ratio > bestRatio {
			best, bestRatio = other.Event, ratio
		}
	}
	if bestRatio > 0 {
		return best, true
	}
	return byCVE, sharesCVE
}

// mayShareTitle rejects the pairs that TokenSetRatio can score high although they
// are different news.
func mayShareTitle(a, b Story) bool {
	if len(a.cves) > 0 && len(b.cves) > 0 && !overlap(a.cves, b.cves) {
		return false // advisories often repeat a title for another vulnerability
	}
	short, long := a.words, b.words
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) < minTitleWords {
		return false
	}
	missing, extra := without(short, long), without(long, short)
	// One title may add words to the other. When each has its own, they differ in
	// the who or the what: "flaw in Chrome" and "flaw in Firefox".
	if len(missing) > 0 {
		return false
	}
	for _, word := range extra {
		if strings.ContainsFunc(word, unicode.IsDigit) {
			return false // another version, amount or date
		}
	}
	return len(extra)*wordsPerExtra <= len(short)
}

// without returns the words of a that b lacks.
func without(a, b map[string]struct{}) []string {
	var words []string
	for word := range a {
		if _, ok := b[word]; !ok {
			words = append(words, word)
		}
	}
	return words
}

func overlap(a, b map[string]struct{}) bool {
	for item := range a {
		if _, ok := b[item]; ok {
			return true
		}
	}
	return false
}

// stem cuts the common English endings, so that "releases" and "released" are the
// same word. Short words stay whole: "news" is not "new".
func stem(word string) string {
	const minStem = 4
	if strings.ContainsFunc(word, unicode.IsDigit) {
		return word
	}
	if base, ok := strings.CutSuffix(word, "ies"); ok && len(base) >= minStem {
		return base + "y"
	}
	for _, ending := range []string{"ing", "ed", "es", "e", "s"} {
		if base, ok := strings.CutSuffix(word, ending); ok && len(base) >= minStem {
			return base
		}
	}
	return word
}
