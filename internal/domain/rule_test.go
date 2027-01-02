package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestRuleSetMatch(t *testing.T) {
	rules := []Rule{
		{ID: 1, Kind: RuleTool, Value: "ansible"},
		{ID: 2, Kind: RuleTool, Value: "C#"},
		{ID: 3, Kind: RuleTool, Value: "Node.js", AlwaysAsk: true},
		{ID: 11, Kind: RuleWord, Value: "compromise"},
		{ID: 12, Kind: RuleWord, Value: "supply chain"},
		{ID: 13, Kind: RuleWord, Value: "CVE"},
		{ID: 14, Kind: RuleWord, Value: "breach", AlwaysAsk: true},
		{ID: 21, Kind: RuleTitlePrefix, Value: "Breaking:"},
		{ID: 22, Kind: RuleTitleRegex, Value: `^go 1\.\d+ is released|urgent$`},
		{ID: 23, Kind: RuleTitlePrefix, Value: "Rumour", AlwaysAsk: true},
	}
	set, err := NewRuleSet(rules)
	if err != nil {
		t.Fatal(err)
	}
	strong := func(rule, word RuleID) RuleMatch { return RuleMatch{RuleRef{rule, word}, Strong} }
	borderline := func(rule, word RuleID) RuleMatch { return RuleMatch{RuleRef{rule, word}, Borderline} }
	tests := map[string]struct {
		title, summary string
		want           []RuleMatch
	}{
		"both in the title":             {"Ansible Galaxy compromise", "", []RuleMatch{strong(1, 11)}},
		"another case":                  {"COMPROMISE of ANSIBLE", "", []RuleMatch{strong(1, 11)}},
		"word in the summary":           {"Ansible Galaxy news", "A compromise was found", []RuleMatch{borderline(1, 11)}},
		"tool in the summary":           {"A compromise", "It is in Ansible.", []RuleMatch{borderline(1, 11)}},
		"both in the summary":           {"Weekly", "ansible compromise", []RuleMatch{borderline(1, 11)}},
		"tool alone":                    {"Ansible 12 released", "", nil},
		"word alone":                    {"A compromise in parliament", "", nil},
		"part of a word":                {"Ansibles are compromised", "", nil},
		"id of a CVE":                   {"CVE-2026-1234 in ansible-core", "", []RuleMatch{strong(1, 13)}},
		"phrase":                        {"Supply-chain attack on Ansible", "", []RuleMatch{strong(1, 12)}},
		"broken phrase":                 {"Supply of chain for Ansible", "", nil},
		"phrase across title and text":  {"Ansible supply", "chain", nil},
		"tool with a sign":              {"Compromise of C# packages", "", []RuleMatch{strong(2, 11)}},
		"tool that always asks":         {"Node.js compromise", "", []RuleMatch{borderline(3, 11)}},
		"word that always asks":         {"Ansible breach", "", []RuleMatch{borderline(1, 14)}},
		"strong matches come first":     {"Node.js and Ansible compromise", "", []RuleMatch{strong(1, 11), borderline(3, 11)}},
		"prefix":                        {" breaking: news", "", []RuleMatch{strong(21, 0)}},
		"prefix elsewhere":              {"News breaking: now", "", nil},
		"prefix in the summary":         {"News", "Breaking: now", nil},
		"prefix that always asks":       {"Rumours about Go", "", []RuleMatch{borderline(23, 0)}},
		"regex":                         {"GO 1.27 IS RELEASED", "", []RuleMatch{strong(22, 0)}},
		"second alternative of a regex": {"This is URGENT", "", []RuleMatch{strong(22, 0)}},
		"regex in the summary":          {"News", "urgent", nil},
		"nothing":                       {"", "", nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := set.Match(tt.title, tt.summary); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewRuleSetLeavesOutInvalidRules(t *testing.T) {
	set, err := NewRuleSet([]Rule{
		{ID: 1, Kind: RuleTitleRegex, Value: "a(b"},
		{ID: 2, Kind: RuleTitleRegex, Value: "a)(?:b"},
		{ID: 3, Kind: RuleTool, Value: "--"},
		{ID: 4, Kind: RuleTitlePrefix, Value: "  "},
		{ID: 5, Kind: "mood", Value: "sad"},
		{ID: 6, Kind: RuleTitlePrefix, Value: "Breaking"},
	})
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"rule 1 ", "rule 2 ", "rule 3 ", "rule 4 ", "rule 5 "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q not in %q", want, err)
		}
	}
	if got := set.Match("Breaking news", ""); len(got) != 1 || got[0].Ref.Rule != 6 {
		t.Errorf("the valid rule gave %v", got)
	}
}
