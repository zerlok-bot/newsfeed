package domain

import (
	"fmt"
	"slices"
	"testing"
)

func TestMatchByTitle(t *testing.T) {
	type article struct {
		title string
		site  Site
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
		"mark that ends a name": {
			article{title: "What is new in C++ this year"},
			article{title: "What is new in C# this year"}, false},
		"same generic title": {
			article{title: "Release notes"},
			article{title: "Release notes"}, false},
		"titles without words": {
			article{title: "⚡️"},
			article{title: "🔥"}, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			a, b := NewStory(tt.a.title, "", tt.a.site), NewStory(tt.b.title, "", tt.b.site)
			for _, pair := range [][2]Story{{a, b}, {b, a}} {
				if _, got := MatchEvent(pair[0], []EventStory{{Event: 1, Story: pair[1]}}); got != tt.want {
					t.Errorf("%q with %q: joined %v, want %v", pair[0].Title(), pair[1].Title(), got, tt.want)
				}
			}
		})
	}
}

// window is a mix of other news, with several stories of each kind the tests
// compare, so that words such as "concert" and "released" are not rare in it.
var window = []EventStory{
	recent(1, "Iron Maiden announce Madrid concert", "The band will play the Metropolitano stadium in July. Tickets go on sale on Friday."),
	recent(2, "Dua Lipa adds a second London date", "The concert at Wembley takes place on 21 June. Tickets are on sale now."),
	recent(3, "Rammstein to play Budapest in August", "The stadium concert is part of the band's European tour."),
	recent(4, "Pianist cancels Vienna concert", "The evening at the Konzerthaus will not be moved to another date."),
	recent(5, "Mozilla releases Firefox 160", "The new version of the browser is available for download and blocks more trackers."),
	recent(6, "Rust 1.99 released", "The new version of the language stabilizes async closures."),
	recent(7, "Google launches a cheaper Gemini model", "The new model is available to developers through the API from today."),
	recent(8, "Mistral releases an open model for code", "The French company says the model beats larger ones at coding."),
	recent(9, "Meta delays its next AI model", "The company needs more time to test the model, people familiar with the matter say."),
	recent(10, "Blender 6.0 is out", "The release brings a new render engine and is available for Windows, macOS and Linux."),
	recent(11, "Croatia raises minimum wage from January", "The government adopted the decision on Thursday. The rule applies to all employers."),
	recent(12, "EU countries must recycle more plastic from 2028", "The new rules require shops to take bottles back."),
	recent(13, "Germany tightens rules for short-term rentals", "Landlords must register flats with the city, the government said."),
	recent(14, "Hungary caps food prices again", "The government says the measure takes effect next month."),
	recent(15, "Fortinet patches critical flaw in FortiWeb", "The vulnerability lets attackers run code. Customers should update now."),
	recent(16, "Ivanti warns of exploited zero-day", "Attackers use the vulnerability to get into networks. A patch is available."),
	recent(17, "Hackers steal data of a million patients", "The attackers got in through an unpatched server."),
	recent(18, "WordPress plugin flaw exposes shops", "The vulnerability affects all versions before the update released this week."),
	recent(19, "Storm closes airports in Scotland", "Hundreds of flights are cancelled and thousands of homes have no power."),
	recent(20, "Central bank keeps interest rates unchanged", "Inflation is still above the target, the bank said on Wednesday."),
	recent(21, "Tesla recalls trucks over wipers", "The company will replace the part for free."),
	recent(22, "Archaeologists find Roman villa in Kent", "The mosaic floors are among the best preserved in Britain."),
	recent(23, "Nvidia shares fall after earnings", "Investors expected a stronger forecast from the company."),
	recent(24, "Museum returns statues to Nigeria", "The bronzes were taken by British troops."),
	recent(25, "Novak Djokovic withdraws from Melbourne", "The Serbian player has a knee injury."),
	recent(26, "Scientists map the brain of a mouse", "The data set is available to researchers for free."),
	recent(27, "Spotify raises prices in Europe", "The new prices apply from the next bill."),
	recent(28, "Belgrade opens its first metro line", "The mayor said the city will build two more lines."),
	recent(29, "Train drivers in Italy go on strike", "The strike lasts for a day and affects regional lines."),
	recent(30, "NASA moves Moon landing to 2029", "The agency needs more time to test the lander."),
}

func recent(event EventID, title, text string) EventStory {
	return EventStory{event, NewStory(title, text, "news.example")}
}

type article struct{ title, text string }

func (a article) story() Story { return a.on("a.example") }

func (a article) on(site Site) Story { return NewStory(a.title, a.text, site) }

// joins reports whether the articles become one event in the window, whichever
// comes first.
func joins(t *testing.T, a, b article, window []EventStory) bool {
	t.Helper()
	const event = 100
	match := func(first, second Story) bool {
		got, ok := MatchEvent(second, append([]EventStory{{event, first}}, window...))
		if ok && got != event {
			t.Errorf("%q joined event %d of the window", second.Title(), got)
		}
		return ok
	}
	storyA, storyB := a.on("a.example"), b.on("b.example")
	forward, backward := match(storyA, storyB), match(storyB, storyA)
	if forward != backward {
		t.Errorf("%q and %q: joined %v in this order, %v in the other", a.title, b.title, forward, backward)
	}
	return forward
}

var (
	gpt6 = article{"OpenAI launches GPT-6 with a million-token context window",
		"OpenAI released GPT-6 on Tuesday. The new flagship model replaces GPT-5.5 and reads up to a million tokens at once."}
	gpt6Other = article{"OpenAI releases GPT-6, its new flagship model",
		"The company launched the model today with a context window of one million tokens. It is available to developers through the API."}

	belgrade = article{"Coldplay to play Belgrade's Ušće Park on 5 June",
		"The band announced the concert on Monday. Tickets for the Belgrade show go on sale on Friday."}
	belgradeOther = article{"Coldplay announce Belgrade concert for June 5",
		"The British band will play at Ušće Park, the promoter said. It is their first show in Serbia."}

	invoices = article{"Serbia to require e-invoices from sole traders from 1 March",
		"The government adopted the rule on Thursday. Sole traders who bill companies must issue every invoice through the state system."}
	invoicesOther = article{"Sole traders in Serbia must issue e-invoices from March 1",
		"A new government rule will require every sole trader to send invoices through the state system."}

	citrix = article{"Citrix patches critical NetScaler flaw CVE-2026-1234",
		"The vulnerability is already under attack. It lets hackers read memory without a password, so Citrix urges customers to update."}
	citrixOther = article{"Critical Citrix NetScaler vulnerability CVE-2026-1234 is under attack",
		"Hackers exploit the flaw to steal sessions. Citrix released patches last week."}
)

func TestMatchByDetails(t *testing.T) {
	tests := map[string]struct {
		a, b article
		want bool
	}{
		"release":       {gpt6, gpt6Other, true},
		"concert":       {belgrade, belgradeOther, true},
		"rule":          {invoices, invoicesOther, true},
		"vulnerability": {citrix, citrixOther, true},

		"release, other version": {gpt6, article{"OpenAI releases GPT-5.5, its new flagship model",
			"The company launched the model with a context window of a million tokens. GPT-6 will follow next year."}, false},
		"release, other company": {gpt6Other, article{"Anthropic releases Claude 6, its new flagship model",
			"The company launched the model today, a week after OpenAI released GPT-6. It is available to developers through the API."}, false},
		"concert, other city": {belgradeOther, article{"Coldplay announce Zagreb concert for June 5",
			"The British band will play at Maksimir, the promoter said. It is their first show in Croatia."}, false},
		"concert, other city of the tour": {
			article{"Coldplay announce Belgrade concert", "The British band will play at Ušće Park in June, the promoter said."},
			article{"Coldplay announce another stadium concert in Zagreb this summer", "The British band will come to Maksimir after the Belgrade concert at Ušće Park."}, false},
		"concert, other date": {belgradeOther, article{"Coldplay announce Belgrade concert for June 6",
			"The British band will play at Ušće Park again after the concert on June 5, the promoter said."}, false},
		"concert, other band": {belgradeOther, article{"Rammstein announce Belgrade concert for June 5",
			"The German band will play at Ušće Park, the promoter said."}, false},
		"rule, same date": {invoicesOther, article{"Sole traders in Serbia must pay higher health contributions from March 1",
			"A new government rule will raise the contributions of every sole trader."}, false},
		"rule, other date": {invoicesOther, article{"Large companies in Serbia must issue e-invoices from May 1",
			"A new government rule extends the state system. Sole traders follow on March 1."}, false},
		"vulnerability, other id": {citrixOther, article{"Critical Citrix NetScaler vulnerability CVE-2026-5678 is under attack",
			"Hackers exploit the flaw to steal sessions. Citrix released patches last week."}, false},
		"vulnerability, other product": {
			article{"Critical vulnerability in Cisco routers allows remote code execution", "Attackers exploit the flaw. A patch is available."},
			article{"Critical vulnerability in Juniper routers allows remote code execution", "Attackers exploit the flaw. A patch is available."}, false},

		"roundup": {gpt6, article{"The week in tech: GPT-6, a Citrix hole and Coldplay",
			gpt6Other.text + " " + citrixOther.text + " " + belgradeOther.text}, false},
		"roundup with a plain title": {gpt6, article{"The week in review",
			gpt6.title + ". " + gpt6.text + " " + citrix.title + ". " + belgrade.title}, false},
		// The same news, but only a reader who understands the text can tell.
		"reworded release": {gpt6, article{"Sam Altman's lab unveils its most capable system yet",
			"The successor to GPT-5.5 remembers whole books, the ChatGPT maker says."}, false},
		"reworded concert": {belgrade, article{"Chris Martin and his band are coming to Serbia",
			"The Yellow singers will fill the park by the Sava next summer."}, false},
		"reworded rule": {invoices, article{"Freelancers face new paperwork next spring",
			"Entrepreneurs will have to send their bills electronically, the finance ministry in Belgrade says."}, false},
		"one detail left out": {invoices, article{invoicesOther.title + " or be fined", invoicesOther.text}, false},
		"date in another form": {belgrade, article{"Coldplay to play Belgrade's Ušće Park on June 5th",
			"The band announced the concert on Monday."}, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := joins(t, tt.a, tt.b, window); got != tt.want {
				t.Errorf("%q with %q: joined %v, want %v", tt.a.title, tt.b.title, got, tt.want)
			}
		})
	}
}

func TestRepeatedTextOfOneOutlet(t *testing.T) {
	const footer = "Subscribe to the Morning Drive newsletter by Jane Roe for car news from Mexico and Turkey."
	mexico, turkey := article{"Tesla opens a factory in Mexico", footer}, article{"Tesla opens a factory in Turkey", footer}
	if _, ok := MatchEvent(turkey.story(), append([]EventStory{{100, mexico.story()}}, window...)); ok {
		t.Error("joined by the footer")
	}
}

// A few stories don't show which words are rare.
func TestDetailsNeedAWindow(t *testing.T) {
	for _, size := range []int{0, 1, 3} {
		if joins(t, belgrade, belgradeOther, window[:size]) {
			t.Errorf("joined with %d other events", size)
		}
	}
}

// In a full window the shared words of these titles are rare enough, so only
// minCoverage keeps the articles apart.
func TestOneMissingDetailInAFullWindow(t *testing.T) {
	full := slices.Clone(window)
	for i := range 1000 {
		full = append(full, recent(EventID(1000+i), fmt.Sprintf("Report %d", i), ""))
	}
	first := article{"Coldplay announce Belgrade concert", "The British band will play at Ušće Park in June, the promoter said."}
	const text = "The band will come to the stadium after the show in Belgrade."
	if joins(t, first, article{"British band Coldplay announce Zagreb concert", text}, full) {
		t.Error("joined a concert in another city")
	}
	if !joins(t, first, article{"British band Coldplay announce concert", text}, full) {
		t.Error("the control pair is apart too, so the city wasn't the reason")
	}
}

func TestRoundupKeepsStoriesApart(t *testing.T) {
	roundup := article{"The week in tech: GPT-6, a Citrix hole and Coldplay",
		gpt6.text + " " + citrix.text + " " + belgrade.text}
	known := append([]EventStory{{100, roundup.story()}}, window...)
	for _, single := range []article{gpt6, citrix, belgrade} {
		if event, ok := MatchEvent(single.story(), known); ok {
			t.Errorf("%q joined event %d", single.title, event)
		}
	}
}

func TestRarityCountsAnEventOnce(t *testing.T) {
	story := article{"Coldplay announce Belgrade concert", ""}.story()
	known := []EventStory{{1, story}, {1, story}, {2, article{"Museum returns statues", ""}.story()}}
	if r := newRarity(known); r.events != 2 || r.mentions["coldplay"] != 1 {
		t.Errorf("%d events, %d with the word", r.events, r.mentions["coldplay"])
	}
}

func TestMatchEventChoice(t *testing.T) {
	story := gpt6Other.on("b.example")
	details := EventStory{101, gpt6.story()}
	similar := EventStory{102, NewStory("OpenAI released GPT-6, its new flagship model", "", "")}
	same := EventStory{103, NewStory(gpt6Other.title, "", "")}
	sameLater := EventStory{104, same.Story}

	tests := map[string]struct {
		known []EventStory
		want  EventID // 0 for none
	}{
		"nothing known":         {nil, 0},
		"nothing alike":         {window, 0},
		"best title":            {append([]EventStory{details, similar, same}, window...), 103},
		"title before details":  {append([]EventStory{details, similar}, window...), 102},
		"details without title": {append([]EventStory{details}, window...), 101},
		"first of equal ones":   {append([]EventStory{same, sameLater}, window...), 103},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got, ok := MatchEvent(story, tt.known); got != tt.want || ok != (tt.want != 0) {
				t.Errorf("got %d, %v, want %d", got, ok, tt.want)
			}
		})
	}
}
