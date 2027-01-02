package domain

import (
	"math"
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
)

// Limits of a match by title.
const (
	minTitleRatio = 90

	// A title such as "Release notes" or "Breaking" says too little to tell
	// stories apart.
	minTitleWords = 3

	// wordsPerExtra is how many words two titles must share for each word that only
	// the longer one has. TokenSetRatio ignores such words.
	wordsPerExtra = 5
)

// Limits of a match by details, see rarity.
const (
	// minCoverage is the share of a title's weight that the other article must
	// mention.
	minCoverage = 0.9

	// minSharedWeight is the weight the titles must have in common: two words found
	// in one event of 150 each, or more words that are less rare. In a window of a
	// few events no word weighs much, so rarity can't be mistaken for a match there.
	minSharedWeight = 10
)

// functionWords carry grammar, not details, so a match by details ignores them.
// Words that can turn a story around, such as "not", "without" and "after", are
// left out on purpose.
var functionWords = wordSet(`a an and are as at be been being by can could did do does for from had has
	have he her his how i in into is it its may might must of on or our s shall she should so than that
	the their them these they this those to us was we were what when where which who whose why will
	with would you your`)

// EventID identifies an event: the articles about the same news.
type EventID int64

// Story is what an article is recognized by.
type Story struct {
	site  Site
	title string // normalized
	// titleWords and words are the words of the title and of the whole article,
	// without their grammatical endings.
	titleWords map[string]struct{}
	words      map[string]struct{}
	// details are the title's words that aren't function words.
	details map[string]struct{}
}

// NewStory reads the story of an article from its title and text.
func NewStory(title, text string, site Site) Story {
	story := Story{
		site:       site,
		title:      NormalizeTitle(title, site),
		titleWords: map[string]struct{}{},
		words:      map[string]struct{}{},
		details:    map[string]struct{}{},
	}
	for word := range strings.FieldsSeq(story.title) {
		stemmed := stem(word)
		story.titleWords[stemmed] = struct{}{}
		story.words[stemmed] = struct{}{}
		if _, ok := functionWords[word]; !ok {
			story.details[stemmed] = struct{}{}
		}
	}
	for _, word := range splitWords(text) {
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

// MatchEvent picks the event a new story belongs to among the stories of the
// recent events: the one with the most similar title or, when no title is similar
// enough, the one that shares its details best. Between equals the first in known
// wins.
func MatchEvent(story Story, known []EventStory) (EventID, bool) {
	var (
		best EventID
		top  float64
	)
	for _, other := range known {
		if !mayShareTitle(story, other.Story) {
			continue
		}
		if ratio := TokenSetRatio(story.title, other.Story.title); ratio >= minTitleRatio && ratio > top {
			best, top = other.Event, ratio
		}
	}
	if top > 0 {
		return best, true
	}
	weights := newRarity(known)
	for _, other := range known {
		if coverage := weights.coverage(story, other.Story); coverage >= minCoverage && coverage > top {
			best, top = other.Event, coverage
		}
	}
	return best, top > 0
}

// mayShareTitle rejects the pairs that TokenSetRatio can score high although they
// are different news.
func mayShareTitle(a, b Story) bool {
	short, long := a.titleWords, b.titleWords
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) < minTitleWords {
		return false
	}
	// One title may add words to the other. When each has its own, they differ in
	// the who or the what: "flaw in Chrome" and "flaw in Firefox".
	if len(without(short, long)) > 0 {
		return false
	}
	extra := without(long, short)
	return !hasNumber(extra) && len(extra)*wordsPerExtra <= len(short)
}

// rarity weighs words by how few of the recent events mention them. A version, a
// name, a city or a date matters because it is rare, whatever the news is about.
type rarity struct {
	events   int
	mentions map[string]int // the number of events with the word
}

func newRarity(known []EventStory) rarity {
	// An event counts once however many articles it has, or the words of a big
	// story would stop being rare.
	type mention struct {
		word  string
		event EventID
	}
	articles := map[EventID]int{}
	for _, story := range known {
		articles[story.Event]++
	}
	r := rarity{events: len(articles), mentions: map[string]int{}}
	counted := map[mention]struct{}{}
	for _, story := range known {
		for word := range story.Story.words {
			if articles[story.Event] > 1 {
				key := mention{word, story.Event}
				if _, ok := counted[key]; ok {
					continue
				}
				counted[key] = struct{}{}
			}
			r.mentions[word]++
		}
	}
	return r
}

func (r rarity) weigh(words []string) float64 {
	sum := 0.0
	for _, word := range words {
		sum += math.Log(float64(r.events+1) / float64(max(r.mentions[word], 1)))
	}
	return sum
}

// coverage is how much of the details in each story's title the other article
// mentions, from 0 to 1, for the title that is covered less. It is 0 for stories
// that can't be the same news. The texts may differ in everything else.
func (r rarity) coverage(a, b Story) float64 {
	// An outlet can repeat the same words under every article, so its own texts
	// don't confirm each other.
	if a.site == b.site {
		return 0
	}
	// Something is missing on both sides when one is about Chrome and the other
	// about Firefox.
	missingA, missingB := without(a.details, b.words), without(b.details, a.words)
	if len(missingA) > 0 && len(missingB) > 0 || hasNumber(missingA) || hasNumber(missingB) {
		return 0
	}
	// Texts mention other versions and dates too, so a number that replaces another
	// one in the title counts even if the text has both.
	onlyA, onlyB := without(a.details, b.details), without(b.details, a.details)
	if hasNumber(onlyA) && hasNumber(onlyB) {
		return 0
	}
	weightA, weightB := r.weigh(keys(a.details)), r.weigh(keys(b.details))
	if weightA-r.weigh(onlyA) < minSharedWeight {
		return 0
	}
	return 1 - max(r.weigh(missingA)/weightA, r.weigh(missingB)/weightB)
}

func hasNumber(words []string) bool {
	for _, word := range words {
		if strings.ContainsFunc(word, unicode.IsDigit) {
			return true
		}
	}
	return false
}

func keys(set map[string]struct{}) []string { return without(set, nil) }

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
