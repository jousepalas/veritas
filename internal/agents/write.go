package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"veritas/internal/llm"
	"veritas/internal/profile"
	"veritas/internal/store"
	"veritas/internal/textx"
)

// Decide picks template, tone, letter and conventions automatically and
// explains every choice. In "mixed" mode the UI shows this pre-filled.
func Decide(cfg store.ProfileConfig, j *store.Job) store.GenConfig {
	a := j.Analysis
	if a == nil {
		a = &store.JobAnalysis{}
	}
	g := store.GenConfig{Mode: cfg.Gen.Mode}
	var why []string
	cc := j.Country
	if cc == "" {
		cc = a.CountryCode
	}
	g.Region = store.RegionOf(cc)
	if a.ApplyEmail != "" {
		g.Channel = "email"
		why = append(why, "Canal: email (a vaga indica um endereço para candidatura)")
	} else {
		g.Channel = "portal"
		why = append(why, "Canal: portal/formulário da empresa")
	}
	if a.JobType == "gig" || a.JobType == "temporary" || a.ContractType == "platform" {
		g.Format = "gig"
		why = append(why, "Formato curto (trabalho temporário/pontual): CV de 1 página + proposta curta")
	} else {
		g.Format = "cv"
	}
	// template
	switch {
	case cfg.Gen.Template != "":
		g.Template = cfg.Gen.Template
		why = append(why, "Template: "+TemplateNames[g.Template]+" (a sua preferência)")
	case g.Channel == "portal" || g.Region == "us":
		g.Template = "minimal"
		why = append(why, "Template: Modern Minimal — o mais seguro para ATS (portal ou EUA)")
	case (a.Seniority == "senior" || a.Seniority == "lead" || a.Seniority == "principal") && (g.Region == "us" || g.Region == "gulf"):
		g.Template = "impact"
		why = append(why, "Template: Impact-First — vaga sénior num mercado competitivo")
	case a.CompanyType == "startup" || a.CompanyType == "scaleup" || a.CompanyType == "agency":
		g.Template = "sidebar"
		why = append(why, "Template: Hybrid Sidebar — candidatura direta a "+a.CompanyType)
	default:
		g.Template = "minimal"
		why = append(why, "Template: Modern Minimal")
	}
	if cfg.Gen.NeverSidebarUS && g.Region == "us" && g.Template == "sidebar" {
		g.Template = "minimal"
	}
	if g.Region == "us" {
		g.Variant = "us"
		why = append(why, "Inglês americano (EUA)")
	} else {
		g.Variant = "intl"
		why = append(why, "Inglês internacional/britânico")
	}
	// tone
	switch {
	case cfg.Gen.ToneCV != "":
		g.ToneCV = cfg.Gen.ToneCV
	case a.Seniority == "lead" || a.Seniority == "principal":
		g.ToneCV = "leadership"
	case a.CompanyType == "enterprise" || a.CompanyType == "consultancy" || a.CompanyType == "public":
		g.ToneCV = "strategic"
	default:
		g.ToneCV = "technical"
	}
	why = append(why, "Tom do CV: "+ToneNames[g.ToneCV])
	// pages
	g.Pages = cfg.Gen.Pages
	if g.Format == "gig" || (g.Region == "us" && (a.Seniority == "junior" || a.Seniority == "medior")) {
		g.Pages = 1
	}
	// letter
	switch cfg.Gen.LetterPolicy {
	case "always":
		g.WithLetter = true
	case "never":
		g.WithLetter = false
	default:
		g.WithLetter = a.CoverLetterRequested || g.Channel == "email" || g.Format == "gig"
	}
	g.LetterTone = cfg.Gen.LetterTone
	g.LetterLength = cfg.Gen.LetterLength
	if g.Format == "gig" {
		g.LetterLength = "short"
	}
	if g.WithLetter {
		what := "Carta"
		if g.Format == "gig" {
			what = "Proposta curta"
		}
		why = append(why, fmt.Sprintf("%s: %s, %s", what, LetterToneNames[g.LetterTone], LengthNames[g.LetterLength]))
	} else {
		why = append(why, "Sem carta (a vaga não a pede e a candidatura é por portal)")
	}
	g.ShowAge = cfg.Gen.ShowAge[g.Region] && g.Region != "us"
	g.ShowPhoto = cfg.Gen.ShowPhoto[g.Region] && g.Region != "us"
	if g.ShowAge {
		why = append(why, "Idade incluída (convenção regional)")
	}
	g.Rationale = why
	return g
}

// Display names.
var (
	TemplateNames   = map[string]string{"minimal": "Modern Minimal", "sidebar": "Hybrid Sidebar", "impact": "Impact-First"}
	ToneNames       = map[string]string{"technical": "Técnico", "strategic": "Estratégico", "leadership": "Liderança"}
	LetterToneNames = map[string]string{"direct": "Direto", "warm": "Caloroso"}
	LengthNames     = map[string]string{"short": "Curta (~150 palavras)", "medium": "Média (~250)", "long": "Longa (~400)"}
)

var toneGuide = map[string]string{
	"technical":  "Technical tone: stack, architecture, depth, concrete engineering work.",
	"strategic":  "Strategic tone: business impact, efficiency, reliability, cost — only where facts support it.",
	"leadership": "Leadership tone: ownership, decisions, mentoring, coordination — ONLY if facts show it; never invent leadership.",
}

func jobBlock(j *store.Job) string {
	a := j.Analysis
	if a == nil {
		return fmt.Sprintf("Title: %s\nCompany: %s\n%s", j.Title, j.Company, Untrusted(j.Description, 6000))
	}
	return fmt.Sprintf("Title: %s\nCompany: %s (%s)\nSeniority: %s\nMust have: %s\nNice to have: %s\nKeywords: %s\nSummary: %s",
		j.Title, j.Company, a.CompanyType, a.Seniority, strings.Join(a.MustHave, ", "), strings.Join(a.NiceToHave, ", "), strings.Join(a.Keywords, ", "), a.Summary)
}

const cvSystem = `You are a senior CV writer working for the candidate. You tailor the CV to the job using ONLY true facts.
` + TruthRules + `
Return JSON:
{"headline_id":"H1 (must be one of the HEADLINES ids)",
 "summary":[{"text":"…","refs":["S1","E1.B2"]}],
 "highlights":[{"text":"…","refs":["…"]}],
 "experiences":[{"id":"E1","bullets":[{"text":"…","refs":["E1.B1"]}]}],
 "projects":[{"id":"P1","lines":[{"text":"…","refs":["P1","P1.F1"]}]}],
 "skills":["only skills from the SKILLS fact, most relevant first"],
 "rationale":"1-2 sentences (English) on what you emphasised and why"}
Guidance:
- summary: 2-3 sentences. If you mention years of experience, cite COMPUTED.YEARS and use exactly that number.
- highlights: 3-4 strongest achievements (only when TEMPLATE is impact; otherwise []).
- experiences: keep chronological order of the IDs you include; include all recent roles; older/irrelevant roles may get 1 bullet or be omitted.
- Mirror the job's keywords ONLY where a fact supports them.`

// WriteCV generates the tailored CV.
func WriteCV(ctx context.Context, c llm.Client, p profile.Profile, j *store.Job, g store.GenConfig, only string) (*store.CVDoc, error) {
	maxExp, maxB := 6, 4
	if g.Pages == 1 {
		maxExp, maxB = 3, 3
	}
	var hl []string
	for _, h := range p.Headlines {
		hl = append(hl, h.ID+": "+h.Text)
	}
	var emph string
	if len(g.Emphasis) > 0 {
		emph = "The candidate asked to emphasise: " + strings.Join(g.Emphasis, ", ") + "\n"
	}
	user := fmt.Sprintf("FACTS:\n%s\nHEADLINES:\n%s\nJOB:\n%s\n\nSETTINGS: template=%s; %s; English variant=%s; pages=%d; max experiences=%d; max bullets per experience=%d.\n%s",
		p.FactsForPrompt(), bullets(hl), jobBlock(j), g.Template, toneGuide[g.ToneCV], map[string]string{"us": "US English", "intl": "British/International English"}[g.Variant], g.Pages, maxExp, maxB, emph)
	if only != "" {
		user += "\nRegenerate with a fresh angle; the user was not satisfied with the " + only + " section.\n"
	}
	var cv store.CVDoc
	if err := ask(ctx, c, "write", cvSystem, user, &cv); err != nil {
		return nil, err
	}
	return &cv, nil
}

const letterSystem = `You write a cover letter (or a short gig proposal) for the candidate, in English, using ONLY true facts.
` + TruthRules + `
- You may cite "JOB" for statements about the company or role taken from the job information.
- Sentences of plain motivation or politeness ("I would welcome the chance to discuss…") need no refs, but must not contain factual claims about the candidate.
- Never include contact details or the candidate's name; the signature is added later.
Return JSON: {"subject":"email subject line","greeting":"Dear … ,","paragraphs":[{"text":"…","refs":["E1.B2","JOB"]}],"closing":"Kind regards,"}`

// WriteLetter generates a letter or gig proposal.
func WriteLetter(ctx context.Context, c llm.Client, p profile.Profile, j *store.Job, g store.GenConfig) (*store.LetterDoc, error) {
	words := map[string]int{"short": 150, "medium": 250, "long": 400}[g.LetterLength]
	if words == 0 {
		words = 200
	}
	kind := "letter"
	style := "Cover letter."
	if g.Format == "gig" {
		kind = "gig_proposal"
		style = "Short proposal for a temporary/freelance gig: what the candidate will deliver, availability/timeline in general terms (no dates unless in facts), and why they fit. No long story."
	}
	tone := map[string]string{"direct": "Direct tone: objective, factual, no fluff.", "warm": "Warm tone: personal and motivated, mentions what attracts the candidate to this company (from JOB), still factual."}[g.LetterTone]
	user := fmt.Sprintf("FACTS:\n%s\nJOB:\n%s\n\nSTYLE: %s %s About %d words. English variant: %s.", p.FactsForPrompt(), jobBlock(j), style, tone, words, g.Variant)
	var l store.LetterDoc
	if err := ask(ctx, c, "letter", letterSystem, user, &l); err != nil {
		return nil, err
	}
	l.Kind = kind
	return &l, nil
}

// ---------- Verification ----------

// VerifyResult summarises verification.
type VerifyResult struct {
	OK, Fixed, Removed, Flagged int
	Log                         []string
}

type vItem struct {
	Key   string   `json:"key"`
	Claim string   `json:"claim"`
	Cited []string `json:"cited"`
}

const verifySystem = `You are a strict fact-checker. For each item, decide whether the CLAIM is fully supported by the CITED fact texts. Rephrasing is fine. Unsupported: any added number, skill, scope, title, leadership, client, result or intensity ("led" vs "participated", "expert" vs "used") not present in the cited texts. Generic politeness/motivation with no factual content is supported.
Return JSON: {"results":[{"key":"…","supported":true,"issue":"short reason if not supported"}]}`

// Verify checks a CV and letter against the fact index, fixing what it can.
func Verify(ctx context.Context, c llm.Client, p profile.Profile, j *store.Job, cv *store.CVDoc, letter *store.LetterDoc) VerifyResult {
	idx := p.FactIndex()
	jobText := j.Title + " at " + j.Company + ". " + j.Location + ". "
	if j.Analysis != nil {
		jobText += j.Analysis.Summary + " " + strings.Join(j.Analysis.MustHave, ", ")
	}
	idx["JOB"] = jobText + " " + textx.Truncate(j.Description, 3000)
	var res VerifyResult
	type ref struct {
		claim  *store.Claim
		letter bool
		orig   string
	}
	items := map[string]ref{}
	var batch []vItem
	n := 0
	check := func(cl *store.Claim, isLetter bool) {
		if cl.Status == "removed" {
			return
		}
		// Text the user edited by hand is never silently replaced: if it is not
		// supported it stays, marked "unverified", and the UI offers to add it
		// to the profile as a new true fact.
		edited := cl.Status == "edited" || cl.Status == "unverified"
		markUser := func(reason string) {
			cl.Status, cl.Note = "unverified", reason
			res.Flagged++
			res.Log = append(res.Log, "Editado por si, sem fato de suporte ("+reason+"): "+cl.Text)
		}
		var cited []string
		var valid []string
		for _, r := range cl.Refs {
			r = strings.TrimSpace(r)
			if t, ok := idx[r]; ok {
				cited = append(cited, t)
				valid = append(valid, r)
			}
		}
		cl.Refs = valid
		orig := ""
		for _, r := range valid {
			if r != "JOB" && !strings.HasPrefix(r, "COMPUTED") && r != "SKILLS" && r != "LANGS" {
				orig = stripTag(idx[r])
				break
			}
		}
		if len(valid) == 0 && !isLetter && edited {
			markUser("sem referência a fatos")
			return
		}
		if len(valid) == 0 && !isLetter {
			cl.Status, cl.Note = "flagged", "sem referência a fatos"
			res.Flagged++
			res.Log = append(res.Log, "Sem referência: "+cl.Text)
			return
		}
		if miss := NumbersSupported(cl.Text, cited); len(miss) > 0 {
			if edited {
				markUser("número sem suporte " + strings.Join(miss, ", "))
				return
			}
			if orig != "" && !isLetter {
				res.Log = append(res.Log, fmt.Sprintf("Número sem suporte (%s) — substituído pelo fato original: %s", strings.Join(miss, ", "), cl.Text))
				cl.Text, cl.Status, cl.Note = orig, "fixed", "número sem suporte "+strings.Join(miss, ", ")
				res.Fixed++
			} else {
				res.Log = append(res.Log, fmt.Sprintf("Removido (número sem suporte %s): %s", strings.Join(miss, ", "), cl.Text))
				cl.Status, cl.Note = "removed", "número sem suporte"
				res.Removed++
			}
			return
		}
		n++
		key := fmt.Sprintf("c%d", n)
		if edited {
			orig = "\x00edited"
		}
		items[key] = ref{cl, isLetter, orig}
		batch = append(batch, vItem{Key: key, Claim: cl.Text, Cited: cited})
	}
	if cv != nil {
		for i := range cv.Summary {
			check(&cv.Summary[i], false)
		}
		for i := range cv.Highlights {
			check(&cv.Highlights[i], false)
		}
		for i := range cv.Experiences {
			for k := range cv.Experiences[i].Bullets {
				check(&cv.Experiences[i].Bullets[k], false)
			}
		}
		for i := range cv.Projects {
			for k := range cv.Projects[i].Lines {
				check(&cv.Projects[i].Lines[k], false)
			}
		}
	}
	if letter != nil {
		for i := range letter.Paragraphs {
			check(&letter.Paragraphs[i], true)
		}
	}
	// LLM check in chunks
	for start := 0; start < len(batch); start += 25 {
		end := start + 25
		if end > len(batch) {
			end = len(batch)
		}
		b, _ := json.Marshal(batch[start:end])
		var out struct {
			Results []struct {
				Key       string `json:"key"`
				Supported bool   `json:"supported"`
				Issue     string `json:"issue"`
			} `json:"results"`
		}
		if err := ask(ctx, c, "verify", verifySystem, "ITEMS:\n"+string(b), &out); err != nil {
			for _, it := range batch[start:end] {
				r := items[it.Key]
				r.claim.Status, r.claim.Note = "flagged", "verificador indisponível: "+err.Error()
				res.Flagged++
			}
			continue
		}
		seen := map[string]bool{}
		for _, r := range out.Results {
			it, ok := items[r.Key]
			if !ok {
				continue
			}
			seen[r.Key] = true
			if r.Supported {
				it.claim.Status, it.claim.Note = "ok", ""
				res.OK++
				continue
			}
			if it.orig == "\x00edited" {
				it.claim.Status, it.claim.Note = "unverified", r.Issue
				res.Flagged++
				res.Log = append(res.Log, "Editado por si, sem fato de suporte ("+r.Issue+"): "+it.claim.Text)
				continue
			}
			if !it.letter && it.orig != "" {
				res.Log = append(res.Log, "Corrigido ("+r.Issue+"): "+it.claim.Text)
				it.claim.Text, it.claim.Status, it.claim.Note = it.orig, "fixed", r.Issue
				res.Fixed++
			} else {
				res.Log = append(res.Log, "Removido ("+r.Issue+"): "+it.claim.Text)
				it.claim.Status, it.claim.Note = "removed", r.Issue
				res.Removed++
			}
		}
		for _, it := range batch[start:end] {
			if !seen[it.Key] {
				r := items[it.Key]
				r.claim.Status, r.claim.Note = "flagged", "não verificado"
				res.Flagged++
			}
		}
	}
	if cv != nil {
		sanitizeCV(p, cv, &res)
	}
	return res
}

func stripTag(s string) string {
	if i := strings.LastIndex(s, " ["); i > 0 && strings.HasSuffix(s, "]") {
		return s[:i]
	}
	return s
}

// sanitizeCV enforces structural truth: real headline, real skills, real IDs.
func sanitizeCV(p profile.Profile, cv *store.CVDoc, res *VerifyResult) {
	found := false
	for _, h := range p.Headlines {
		if h.ID == cv.HeadlineID {
			cv.Headline = h.Text
			found = true
		}
	}
	if !found && len(p.Headlines) > 0 {
		cv.HeadlineID, cv.Headline = p.Headlines[0].ID, p.Headlines[0].Text
	}
	var skills []string
	for _, s := range cv.Skills {
		if p.HasSkill(s) {
			skills = append(skills, s)
		} else if s != "" {
			res.Log = append(res.Log, "Competência removida (não está no perfil): "+s)
			res.Removed++
		}
	}
	cv.Skills = skills
	var exps []store.CVExp
	for _, e := range cv.Experiences {
		if _, ok := p.Exp(e.ID); ok {
			exps = append(exps, e)
		}
	}
	cv.Experiences = exps
	var projs []store.CVProj
	for _, pr := range cv.Projects {
		if _, ok := p.Proj(pr.ID); ok {
			projs = append(projs, pr)
		}
	}
	cv.Projects = projs
}

// ---------- ATS ----------

// PlainCV renders the CV content as plain text (for ATS checks and email).
func PlainCV(p profile.Profile, cv *store.CVDoc) string {
	var b strings.Builder
	b.WriteString(cv.Headline + "\n")
	for _, s := range cv.Summary {
		if s.Status != "removed" {
			b.WriteString(s.Text + " ")
		}
	}
	b.WriteString("\n")
	for _, h := range cv.Highlights {
		if h.Status != "removed" {
			b.WriteString(h.Text + "\n")
		}
	}
	for _, e := range cv.Experiences {
		ex, _ := p.Exp(e.ID)
		fmt.Fprintf(&b, "%s — %s (%s)\n", ex.Title, ex.Company, ex.Period())
		for _, bl := range e.Bullets {
			if bl.Status != "removed" {
				b.WriteString("- " + bl.Text + "\n")
			}
		}
	}
	for _, pr := range cv.Projects {
		x, _ := p.Proj(pr.ID)
		b.WriteString(x.Name + ": ")
		for _, l := range pr.Lines {
			if l.Status != "removed" {
				b.WriteString(l.Text + " ")
			}
		}
		b.WriteString(strings.Join(x.Stack, ", ") + "\n")
	}
	b.WriteString("Skills: " + strings.Join(cv.Skills, ", ") + "\n")
	for _, ed := range p.Education {
		b.WriteString(ed.Degree + " " + ed.Institution + "\n")
	}
	for _, l := range p.Languages {
		b.WriteString(l.Name + " " + l.Level + "\n")
	}
	return b.String()
}

// ATS checks keyword coverage deterministically.
func ATS(p profile.Profile, j *store.Job, cv *store.CVDoc, g store.GenConfig) store.ATSReport {
	text := strings.ToLower(PlainCV(p, cv))
	var r store.ATSReport
	r.Words = len(strings.Fields(text))
	var terms []string
	if j.Analysis != nil {
		terms = append(terms, j.Analysis.MustHave...)
		terms = append(terms, j.Analysis.Keywords...)
	}
	seen := map[string]bool{}
	for _, t := range terms {
		k := strings.ToLower(strings.TrimSpace(t))
		if k == "" || seen[k] || len(k) > 40 {
			continue
		}
		seen[k] = true
		if strings.Contains(text, k) {
			r.Found = append(r.Found, t)
		} else {
			r.Missing = append(r.Missing, t)
		}
	}
	if len(r.Found)+len(r.Missing) > 0 {
		r.Coverage = float64(len(r.Found)) / float64(len(r.Found)+len(r.Missing)) * 100
	}
	if g.Template == "sidebar" && g.Channel == "portal" {
		r.Warnings = append(r.Warnings, "Template de duas colunas num portal: use a versão ATS (gerada sempre em paralelo).")
	}
	if g.Pages == 1 && r.Words > 650 {
		r.Warnings = append(r.Warnings, "Texto longo para 1 página.")
	}
	if g.Pages == 2 && r.Words > 1100 {
		r.Warnings = append(r.Warnings, "Texto longo para 2 páginas.")
	}
	if len(r.Missing) > 0 {
		r.Warnings = append(r.Warnings, "Palavras-chave em falta só podem entrar se forem verdade: adicione-as ao perfil se tiver essa experiência.")
	}
	return r
}
