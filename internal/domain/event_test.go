package domain

import "testing"

func TestMatchEventPairs(t *testing.T) {
	type article struct {
		title, text string
		site        Site
	}
	tests := map[string]struct {
		a, b article
		want bool
	}{
		"outlet suffixes": {
			article{title: "Apple unveils a foldable iPhone - The Verge", site: "theverge.com"},
			article{title: "Apple Unveils a Foldable iPhone | Ars Technica", site: "arstechnica.com"}, true},
		"suffix on one side": {
			article{title: "Go 1.26 released | InfoQ", site: "infoq.com"},
			article{title: "Go 1.26 released", site: "go.dev"}, true},
		"other ending": {
			article{title: "Microsoft releases emergency patches for Exchange servers"},
			article{title: "Microsoft released emergency patch for Exchange servers"}, true},
		"a word more in a long title": {
			article{title: "Microsoft patches critical flaw in Exchange servers"},
			article{title: "Microsoft patches critical flaw in Exchange servers worldwide"}, true},
		"shared CVE": {
			article{title: "Attackers exploit Citrix bug", text: "Tracked as CVE-2026-1234."},
			article{title: "Patch your NetScaler now (cve-2026-1234)"}, true},

		"different stories": {
			article{title: "Apple unveils a foldable iPhone"},
			article{title: "EU fines Meta over ad rules"}, false},
		"different segments": {
			article{title: "Go 1.26 - release notes", site: "go.dev"},
			article{title: "Go 1.26 - security fixes", site: "go.dev"}, false},
		"different segments of a long title": {
			article{title: "Kubernetes 1.36 for cluster operators - Release Notes"},
			article{title: "Kubernetes 1.36 for cluster operators - Security Fixes"}, false},
		"version": {
			article{title: "PostgreSQL 18.1 released with many performance improvements"},
			article{title: "PostgreSQL 18.2 released with many performance improvements"}, false},
		"patch version of the same digits": {
			article{title: "Go 1.26 is released and ready to download"},
			article{title: "Go 1.26.1 is released and ready to download"}, false},
		"version on one side": {
			article{title: "Python is out with a new interpreter for everyone"},
			article{title: "Python 3.15 is out with a new interpreter for everyone"}, false},
		"short title inside a long one": {
			article{title: "Apple"},
			article{title: "Apple sues a former engineer over stolen chip designs"}, false},
		"three words inside a long title": {
			article{title: "OpenAI releases model"},
			article{title: "Senator says OpenAI releases model weights only under pressure"}, false},
		"product variant": {
			article{title: "Apple iPhone 17 Pro"},
			article{title: "Apple iPhone 17 Pro Max"}, false},
		"other product in a long title": {
			article{title: "Critical vulnerability in Cisco products allows remote code execution"},
			article{title: "Critical vulnerability in Fortinet products allows remote code execution"}, false},
		"opposite verb": {
			article{title: "EU approves Microsoft's acquisition of Activision Blizzard after a long review"},
			article{title: "EU rejects Microsoft's acquisition of Activision Blizzard after a long review"}, false},
		"language": {
			article{title: "What is new in C++ this year"},
			article{title: "What is new in C# this year"}, false},
		"same generic title": {
			article{title: "Release notes"},
			article{title: "Release notes"}, false},
		"titles without words": {
			article{title: "⚡️"},
			article{title: "🔥"}, false},
		"same title, other CVE": {
			article{title: "CISA adds one known exploited vulnerability to catalog", text: "CVE-2026-1111"},
			article{title: "CISA adds one known exploited vulnerability to catalog", text: "CVE-2026-2222"}, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			a, b := NewStory(tt.a.title, tt.a.text, tt.a.site), NewStory(tt.b.title, tt.b.text, tt.b.site)
			for _, pair := range [][2]Story{{a, b}, {b, a}} {
				if _, got := MatchEvent(pair[0], []EventStory{{Event: 1, Story: pair[1]}}); got != tt.want {
					t.Errorf("%q with %q: joined %v, want %v", pair[0].Title(), pair[1].Title(), got, tt.want)
				}
			}
		})
	}
}

func TestMatchEventChoice(t *testing.T) {
	const title = "Microsoft patches critical flaw in Exchange servers"
	story := NewStory(title, "CVE-2026-1234", "")
	byCVE := EventStory{1, NewStory("Update your mail server", "CVE-2026-1234", "")}
	similar := EventStory{2, NewStory("Microsoft patched critical flaw in Exchange servers", "", "")}
	same := EventStory{3, NewStory(title, "", "")}
	other := EventStory{4, NewStory("EU fines Meta over ad rules", "", "")}
	sameLater := EventStory{5, same.Story}

	tests := map[string]struct {
		known []EventStory
		want  EventID // 0 for none
	}{
		"nothing known":       {nil, 0},
		"nothing alike":       {[]EventStory{other}, 0},
		"best title":          {[]EventStory{byCVE, similar, same, other}, 3},
		"title before CVE":    {[]EventStory{byCVE, similar}, 2},
		"CVE without a title": {[]EventStory{other, byCVE}, 1},
		"first of equal ones": {[]EventStory{same, sameLater}, 3},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got, ok := MatchEvent(story, tt.known); got != tt.want || ok != (tt.want != 0) {
				t.Errorf("got %d, %v, want %d", got, ok, tt.want)
			}
		})
	}
}
