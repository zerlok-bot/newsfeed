package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// RuleID identifies a stored rule.
type RuleID int64

// RuleKind says what the value of a rule is compared with.
type RuleKind string

const (
	// RuleTitlePrefix and RuleTitleRegex are enough by themselves.
	RuleTitlePrefix RuleKind = "title_prefix"
	RuleTitleRegex  RuleKind = "title_regex"
	// RuleTool is a technology or topic the owner follows, and RuleWord a word that
	// makes news about it critical. Only the two together match.
	RuleTool RuleKind = "tool"
	RuleWord RuleKind = "word"
)

// Rule is one piece of what makes news critical.
type Rule struct {
	ID    RuleID
	Kind  RuleKind
	Value string
	// AlwaysAsk makes every match borderline, so that it is left to Claude.
	AlwaysAsk bool
}

// RuleRef names what matched: a title pattern, or a tool together with a word.
type RuleRef struct {
	Rule RuleID
	Word RuleID // zero for a title pattern
}

// Grade is how sure a match is.
type Grade int

const (
	// Borderline is a match that needs a closer look before it may alert.
	Borderline Grade = iota
	// Strong is a match in the title, which alerts at once.
	Strong
)

// RuleMatch is a rule that applies to a post.
type RuleMatch struct {
	Ref   RuleRef
	Grade Grade
}

// RuleSet holds rules ready to be matched.
type RuleSet struct {
	patterns     []titlePattern
	tools, words []term
}

type titlePattern struct {
	rule    Rule
	matches func(title string) bool
}

// term is a tool or a word as the words it consists of.
type term struct {
	rule  Rule
	words []string
}

// NewRuleSet prepares the rules. It leaves out the invalid ones and reports them in
// the error, so the set is usable in any case.
func NewRuleSet(rules []Rule) (RuleSet, error) {
	var (
		set  RuleSet
		errs []error
	)
	for _, rule := range rules {
		if err := set.add(rule); err != nil {
			errs = append(errs, fmt.Errorf("rule %d (%s %q): %w", rule.ID, rule.Kind, rule.Value, err))
		}
	}
	return set, errors.Join(errs...)
}

func (s *RuleSet) add(rule Rule) error {
	switch rule.Kind {
	case RuleTitlePrefix:
		prefix := strings.ToLower(strings.TrimSpace(rule.Value))
		if prefix == "" {
			return errors.New("empty prefix")
		}
		s.patterns = append(s.patterns, titlePattern{rule, func(title string) bool {
			return strings.HasPrefix(strings.ToLower(title), prefix)
		}})
	case RuleTitleRegex:
		// Compiled alone first: an unmatched ")" would otherwise close the group.
		if _, err := regexp.Compile(rule.Value); err != nil {
			return err
		}
		pattern, err := regexp.Compile("(?i:" + rule.Value + ")")
		if err != nil {
			return err
		}
		s.patterns = append(s.patterns, titlePattern{rule, pattern.MatchString})
	case RuleTool, RuleWord:
		words := splitWords(rule.Value)
		if len(words) == 0 {
			return errors.New("no letter or digit to look for")
		}
		if rule.Kind == RuleTool {
			s.tools = append(s.tools, term{rule, words})
		} else {
			s.words = append(s.words, term{rule, words})
		}
	default:
		return errors.New("unknown kind")
	}
	return nil
}

// Match returns every rule that applies to a post, the strong matches first.
func (s RuleSet) Match(title, summary string) []RuleMatch {
	title = strings.TrimSpace(title)
	var matches []RuleMatch
	add := func(ref RuleRef, inTitle, alwaysAsk bool) {
		grade := Borderline
		if inTitle && !alwaysAsk {
			grade = Strong
		}
		matches = append(matches, RuleMatch{Ref: ref, Grade: grade})
	}
	for _, pattern := range s.patterns {
		if pattern.matches(title) {
			add(RuleRef{Rule: pattern.rule.ID}, true, pattern.rule.AlwaysAsk)
		}
	}

	titleWords, summaryWords := splitWords(title), splitWords(summary)
	words := findTerms(s.words, titleWords, summaryWords)
	for _, tool := range findTerms(s.tools, titleWords, summaryWords) {
		for _, word := range words {
			add(RuleRef{Rule: tool.rule.ID, Word: word.rule.ID},
				tool.inTitle && word.inTitle, tool.rule.AlwaysAsk || word.rule.AlwaysAsk)
		}
	}
	slices.SortStableFunc(matches, func(a, b RuleMatch) int { return int(b.Grade) - int(a.Grade) })
	return matches
}

type foundTerm struct {
	rule    Rule
	inTitle bool
}

func findTerms(terms []term, title, summary []string) []foundTerm {
	var found []foundTerm
	for _, t := range terms {
		if inTitle := containsPhrase(title, t.words); inTitle || containsPhrase(summary, t.words) {
			found = append(found, foundTerm{t.rule, inTitle})
		}
	}
	return found
}

// containsPhrase reports whether the phrase's words follow each other in the text.
func containsPhrase(text, phrase []string) bool {
	for i := 0; i+len(phrase) <= len(text); i++ {
		if slices.Equal(text[i:i+len(phrase)], phrase) {
			return true
		}
	}
	return false
}
