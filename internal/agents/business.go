package agents

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"veritas/internal/llm"
	"veritas/internal/profile"
	"veritas/internal/store"
)

// BusinessFacts merges profile facts with portfolio asset facts.
func BusinessFacts(p profile.Profile, assets []store.Asset) map[string]string {
	m := p.FactIndex()
	for _, a := range assets {
		for _, f := range a.Facts {
			m[f.ID] = f.Text + " [" + a.Name + "]"
		}
		if strings.TrimSpace(a.Outcomes) != "" {
			m["A-"+a.ID+".OUT"] = "Outcomes stated by the owner for " + a.Name + ": " + a.Outcomes
		}
		if a.Confidential && strings.TrimSpace(a.UserSummary) != "" {
			m["A-"+a.ID+".SUM"] = "Confidential client project (no client name): " + a.UserSummary
		}
	}
	return m
}

// FactsText renders a fact map as lines.
func FactsText(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\n", k, m[k])
	}
	return b.String()
}

const assetSystem = `You are a technical portfolio analyst. From the material (a website's text or a code base digest), extract VERIFIABLE facts about what was built: features, architecture, integrations, technologies, deployment, notable engineering choices. Only what the material shows. No business results (users, revenue, savings) unless the material states them explicitly.
` + UntrustedNote + `
Return JSON: {"summary":"2-3 sentences, English","stack":["…"],"facts":[{"text":"English, atomic, verifiable"}]}  (max 15 facts)`

// AnalyzeAsset extracts facts from a site or code digest.
func AnalyzeAsset(ctx context.Context, c llm.Client, a *store.Asset, material string) (string, error) {
	var out struct {
		Summary string         `json:"summary"`
		Stack   []string       `json:"stack"`
		Facts   []profile.Fact `json:"facts"`
	}
	user := fmt.Sprintf("ASSET: %s (%s)\nOWNER NOTES: %s\nMATERIAL:\n%s", a.Name, a.Kind, a.UserSummary, Untrusted(material, 60000))
	if err := ask(ctx, c, "business", assetSystem, user, &out); err != nil {
		return "", err
	}
	a.Stack = out.Stack
	a.Facts = nil
	for i, f := range out.Facts {
		if strings.TrimSpace(f.Text) == "" {
			continue
		}
		a.Facts = append(a.Facts, profile.Fact{ID: fmt.Sprintf("A-%s.F%d", a.ID, i+1), Text: f.Text, Source: "asset"})
	}
	return out.Summary, nil
}

const caseSystem = `You write a portfolio case study for a freelance developer, in English, using ONLY the facts given.
` + TruthRules + `
If there are no stated outcomes, the "result" section must describe what was delivered (shipped features, architecture) — never invented business metrics.
Return JSON: {"title":"…","problem":[{"text":"…","refs":["…"]}],"solution":[{"text":"…","refs":["…"]}],"result":[{"text":"…","refs":["…"]}],"stack":["…"]}`

// MakeCaseStudy builds a case study for one asset.
func MakeCaseStudy(ctx context.Context, c llm.Client, facts map[string]string, a store.Asset) (*store.CaseStudy, error) {
	sub := map[string]string{}
	for k, v := range facts {
		if strings.HasPrefix(k, "A-"+a.ID) {
			sub[k] = v
		}
	}
	user := fmt.Sprintf("ASSET: %s\nFACTS:\n%s", a.Name, FactsText(sub))
	var cs store.CaseStudy
	if err := ask(ctx, c, "business", caseSystem, user, &cs); err != nil {
		return nil, err
	}
	cs.ID = store.NewID()
	cs.AssetID = a.ID
	cs.CreatedAt = time.Now()
	return &cs, nil
}

const strategySystem = `You are a pragmatic business strategist for an independent software professional (freelancer / ZZP). Using the facts (real experience and portfolio), the goal and any research notes, propose:
1. Two or three positioning options (niche + ideal client profile), each tied to evidence from the facts.
2. A recommended option and why.
3. Three service packages (an entry diagnostic/audit at fixed price, an implementation sprint at fixed price, a monthly retainer), with indicative EUR prices consistent with the goal and the available hours. Make clear prices are starting points to validate in the market.
4. Pipeline math to reach the goal: projects needed, proposals needed at the given win rate, weekly activity.
5. The 5 most important actions for the next 30 days.
6. Risks (capacity with a day job, contract clauses, credibility gaps in the portfolio) and how to reduce them.
Write in European Portuguese (use "você"), markdown, concise. Do not invent facts about the person; reference fact IDs in brackets when you rely on them.
Return JSON: {"text":"markdown","offers":[{"name":"…","type":"audit|sprint|retainer","description":"…","price_eur":0,"duration":"…"}]}`

// Strategy proposes positioning and offers.
func Strategy(ctx context.Context, c llm.Client, facts map[string]string, goal store.Goal, notes []store.Note) (string, []store.Offer, error) {
	var nb strings.Builder
	for _, n := range notes {
		fmt.Fprintf(&nb, "## %s (%s)\n%s\n", n.Title, n.CreatedAt.Format("2006-01-02"), n.Text)
	}
	user := fmt.Sprintf("FACTS:\n%s\nGOAL: €%.0f in %d months; cap per project ≈ €%.0f/month; hourly target €%.0f; win rate %.0f%%; hours available per week %.0f.\nRESEARCH NOTES:\n%s",
		FactsText(facts), goal.AmountEUR, goal.PeriodMonths, goal.MonthlyCapEUR, goal.HourlyRateEUR, goal.WinRate*100, goal.HoursPerWeek, nb.String())
	var out struct {
		Text   string        `json:"text"`
		Offers []store.Offer `json:"offers"`
	}
	if err := ask(ctx, c, "business", strategySystem, user, &out); err != nil {
		return "", nil, err
	}
	for i := range out.Offers {
		out.Offers[i].ID = store.NewID()
	}
	return out.Text, out.Offers, nil
}

const qualifySystem = `You qualify a sales lead for an independent developer. Score 0-100 on: fit with the developer's proven skills, likely budget, urgency, access to decision maker, potential for repeat work. Be honest and brief.
` + UntrustedNote + `
Return JSON: {"score":0,"notes":"3-5 short bullet lines in Portuguese"}`

// QualifyLead scores a lead.
func QualifyLead(ctx context.Context, c llm.Client, facts map[string]string, l store.Lead, extra string) (float64, string, error) {
	user := fmt.Sprintf("DEVELOPER FACTS:\n%s\nLEAD: %s (%s)\nNeed: %s\nNotes: %s\n%s", FactsText(facts), l.Company, l.Source, l.Need, l.Notes, Untrusted(extra, 6000))
	var out struct {
		Score float64 `json:"score"`
		Notes string  `json:"notes"`
	}
	if err := ask(ctx, c, "business", qualifySystem, user, &out); err != nil {
		return 0, "", err
	}
	return out.Score, out.Notes, nil
}

const proposalSystem = `You write a client proposal for an independent developer, in English, using ONLY true facts for any claim about the developer.
` + TruthRules + `
- Facts about the client come from the LEAD section (cite "LEAD").
- Offer exactly three pricing options (e.g. Essential / Recommended / Complete) built from the OFFERS where possible; prices in EUR; say "fixed price" or "per month".
Return JSON: {"title":"…","context":[{"text":"…","refs":["LEAD"]}],"approach":[{"text":"…","refs":[]}],"proof":[{"text":"…","refs":["E1.B2","A-xyz.F1"]}],"deliverables":["…"],"timeline":"…","options":[{"name":"…","price_eur":0,"billing":"fixed price|per month","scope":"…"}],"risks":["…"],"next_steps":"…"}`

// MakeProposal writes a proposal for a lead.
func MakeProposal(ctx context.Context, c llm.Client, facts map[string]string, l store.Lead, offers []store.Offer, cases []store.CaseStudy, extra string) (*store.Proposal, error) {
	var ob strings.Builder
	for _, o := range offers {
		fmt.Fprintf(&ob, "- %s (%s, €%.0f, %s): %s\n", o.Name, o.Type, o.PriceEUR, o.Duration, o.Description)
	}
	var cb strings.Builder
	for _, cs := range cases {
		fmt.Fprintf(&cb, "- %s\n", cs.Title)
	}
	user := fmt.Sprintf("FACTS:\n%s\nOFFERS:\n%s\nCASE STUDIES:\n%s\nLEAD: %s\nNeed: %s\nNotes: %s\n%s", FactsText(facts), ob.String(), cb.String(), l.Company, l.Need, l.Notes, Untrusted(extra, 6000))
	var p store.Proposal
	if err := ask(ctx, c, "proposal", proposalSystem, user, &p); err != nil {
		return nil, err
	}
	p.ID = store.NewID()
	p.LeadID = l.ID
	p.CreatedAt = time.Now()
	return &p, nil
}

// VerifyClaims checks generic claims (proposals, case studies) against facts.
func VerifyClaims(ctx context.Context, c llm.Client, facts map[string]string, extra string, groups ...[]store.Claim) []string {
	if extra != "" {
		facts["LEAD"] = extra
	}
	var batch []vItem
	ptr := map[string]*store.Claim{}
	n := 0
	var log []string
	for _, g := range groups {
		for i := range g {
			cl := &g[i]
			var cited []string
			for _, r := range cl.Refs {
				if t, ok := facts[r]; ok {
					cited = append(cited, t)
				}
			}
			if miss := NumbersSupported(cl.Text, cited); len(miss) > 0 {
				cl.Status, cl.Note = "flagged", "número sem suporte: "+strings.Join(miss, ", ")
				log = append(log, "Número sem suporte: "+cl.Text)
				continue
			}
			n++
			k := fmt.Sprintf("c%d", n)
			ptr[k] = cl
			batch = append(batch, vItem{Key: k, Claim: cl.Text, Cited: cited})
		}
	}
	if len(batch) == 0 {
		return log
	}
	var out struct {
		Results []struct {
			Key       string `json:"key"`
			Supported bool   `json:"supported"`
			Issue     string `json:"issue"`
		} `json:"results"`
	}
	b := strings.Builder{}
	for _, it := range batch {
		fmt.Fprintf(&b, "%s | CLAIM: %s | CITED: %s\n", it.Key, it.Claim, strings.Join(it.Cited, " || "))
	}
	if err := ask(ctx, c, "verify", verifySystem, "ITEMS:\n"+b.String(), &out); err != nil {
		return append(log, "Verificador indisponível: "+err.Error())
	}
	for _, r := range out.Results {
		cl, ok := ptr[r.Key]
		if !ok {
			continue
		}
		if r.Supported {
			cl.Status = "ok"
		} else {
			cl.Status, cl.Note = "flagged", r.Issue
			log = append(log, "Sem suporte ("+r.Issue+"): "+cl.Text)
		}
	}
	return log
}

const briefSystem = `You prepare an independent developer for a sales/discovery call. In European Portuguese (use "você"), markdown:
1. O que sabemos do cliente (only from the lead info; say what is unknown)
2. Hipóteses sobre a dor/necessidade
3. 8 perguntas de descoberta (budget, decision process, timeline, success criteria)
4. Objeções prováveis e como responder (honestly, using only true facts about the developer; cite fact IDs)
5. Que caso/prova mostrar
6. Próximo passo a propor no fim da call
` + UntrustedNote

// CallBrief prepares a call.
func CallBrief(ctx context.Context, c llm.Client, facts map[string]string, l store.Lead, extra string) (string, error) {
	user := fmt.Sprintf("FACTS:\n%s\nLEAD: %s, person: %s\nNeed: %s\nNotes: %s\nQualification: %s\n%s", FactsText(facts), l.Company, l.Person, l.Need, l.Notes, l.Qualification, Untrusted(extra, 6000))
	return askText(ctx, c, "coach", briefSystem, user)
}

// RoleplayReply plays the client in a practice call.
func RoleplayReply(ctx context.Context, c llm.Client, rp store.Roleplay, leadInfo string) (string, error) {
	sys := `You role-play a realistic, slightly skeptical potential client in a sales or negotiation practice session with an independent developer. Stay in character. Keep replies short (1-4 sentences). Raise realistic objections (price, risk, timeline, trust, "we can hire someone cheaper"). Reply in the language the developer uses.
Scenario: ` + rp.Scenario + "\nClient context: " + leadInfo
	var msgs []llm.Message
	for _, m := range rp.Messages {
		role := "user"
		if m.Role == "client" {
			role = "assistant"
		}
		if m.Role == "coach" {
			continue
		}
		msgs = append(msgs, llm.Message{Role: role, Content: m.Text})
	}
	if len(msgs) == 0 {
		msgs = append(msgs, llm.Message{Role: "user", Content: "(The call starts. Open as the client.)"})
	}
	return c.Complete(ctx, llm.Request{Agent: "coach", System: sys, Messages: msgs, Temperature: 0.7, MaxTokens: 400})
}

// RoleplayFeedback evaluates the practice session.
func RoleplayFeedback(ctx context.Context, c llm.Client, rp store.Roleplay) (string, error) {
	var b strings.Builder
	for _, m := range rp.Messages {
		fmt.Fprintf(&b, "%s: %s\n", strings.ToUpper(m.Role), m.Text)
	}
	sys := `You are a sales coach. Give feedback in European Portuguese (use "você") on this practice conversation: what went well, what to improve (discovery questions, handling objections, anchoring price, next step), and 3 concrete phrases the developer could use next time. Markdown, concise.`
	return askText(ctx, c, "coach", sys, "SCENARIO: "+rp.Scenario+"\nTRANSCRIPT:\n"+b.String())
}

// WeeklyReview writes the Monday "board meeting".
func WeeklyReview(ctx context.Context, c llm.Client, stats string) (string, error) {
	sys := `You are the chief of staff of a one-person consultancy / job search. Write the weekly review in European Portuguese (use "você"), markdown: progress toward the goal, pipeline coverage, what worked, what didn't, and the 3 recommended actions for this week. Base everything on the STATS; do not invent numbers.`
	return askText(ctx, c, "business", sys, "STATS:\n"+stats)
}

// ResearchSummary turns fetched sources into a dated research note.
func ResearchSummary(ctx context.Context, c llm.Client, query string, sources []string, texts []string) (string, error) {
	sys := `You are a market research analyst. Answer the QUERY using ONLY the SOURCES (fetched web pages / search snippets). Write in European Portuguese (use "você"), markdown, concise, with figures only when they appear in the sources, each followed by [n] referencing the source number. If the sources are insufficient, say so clearly.
` + UntrustedNote
	var b strings.Builder
	for i, t := range texts {
		fmt.Fprintf(&b, "[%d] %s\n%s\n\n", i+1, sources[i], Untrusted(t, 6000))
	}
	return askText(ctx, c, "research", sys, "QUERY: "+query+"\nSOURCES:\n"+b.String())
}

// ---------- Email alerts ----------

// AlertJob is a job parsed from an alert email.
type AlertJob struct {
	Title    string `json:"title"`
	Company  string `json:"company"`
	Location string `json:"location"`
	URL      string `json:"url"`
	Snippet  string `json:"snippet"`
}

const alertSystem = `Extract job listings from a job-alert email (LinkedIn, Indeed, Bayt, GulfTalent, Net-Empregos, Malt, Upwork, etc.).
` + UntrustedNote + `
Return JSON: {"jobs":[{"title":"","company":"","location":"","url":"direct link to the job if present","snippet":"short description if present"}]}. Return {"jobs":[]} if none.`

// ParseAlert extracts jobs from an email.
func ParseAlert(ctx context.Context, c llm.Client, from, subject, body string) ([]AlertJob, error) {
	var out struct {
		Jobs []AlertJob `json:"jobs"`
	}
	user := fmt.Sprintf("FROM: %s\nSUBJECT: %s\n%s", from, subject, Untrusted(body, 20000))
	if err := ask(ctx, c, "alerts", alertSystem, user, &out); err != nil {
		return nil, err
	}
	return out.Jobs, nil
}
