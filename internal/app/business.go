package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"veritas/internal/agents"
	"veritas/internal/store"
	"veritas/internal/tasks"
	"veritas/internal/textx"
)

// AddAsset registers a site, code base or text and analyses it.
func (a *App) AddAsset(ctx context.Context, pid string, as store.Asset, zipData []byte, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	as.ID = store.NewID()
	as.CreatedAt = time.Now()
	material := ""
	switch as.Kind {
	case "url":
		if as.Confidential {
			break
		}
		r.Logf("A ler %s…", as.Ref)
		t, err := textx.FetchURL(ctx, as.Ref)
		if err != nil {
			return fmt.Errorf("não consegui abrir o site: %v", err)
		}
		material = textx.Redact(t)
	case "code":
		if as.Confidential {
			r.Logf("Projeto confidencial: o código não sai da máquina; só o seu resumo será usado.")
			break
		}
		var d textx.CodeDigest
		if len(zipData) > 0 {
			r.Logf("A analisar o ZIP (%d KB)…", len(zipData)/1024)
			d, err = textx.DigestZip(zipData, 55000)
		} else {
			st, statErr := os.Stat(as.Ref)
			if statErr != nil || !st.IsDir() {
				return fmt.Errorf("pasta %q não encontrada dentro do contentor (coloque-a em ./workspace e use /workspaces/... )", as.Ref)
			}
			r.Logf("A analisar a pasta %s…", as.Ref)
			d, err = textx.DigestDir(as.Ref, 55000)
		}
		if err != nil {
			return err
		}
		as.FilesScanned, as.SecretsRemoved = d.FilesScanned, d.SecretsRemoved
		r.Logf("%d ficheiros lidos; %d segredos removidos; %d ficheiros sensíveis ignorados (.env, chaves…).", d.FilesScanned, d.SecretsRemoved, len(d.SkippedSecrets))
		material = "FILE TREE:\n" + d.Tree + "\nEXCERPTS:\n" + d.Excerpts
	case "text":
		material = textx.Redact(as.UserSummary)
	}
	if material != "" && a.HasLLM() {
		r.Logf("Analista de portfólio: a extrair fatos verificáveis…")
		sum, err := agents.AnalyzeAsset(ctx, a.Client(ps), &as, material)
		if err != nil {
			return err
		}
		if as.UserSummary == "" {
			as.UserSummary = sum
		}
		r.Logf("%d fatos extraídos.", len(as.Facts))
	}
	as.Status = "ready"
	return ps.Business.Update(func(d *store.BusinessDoc) error { d.Assets = append(d.Assets, as); return nil })
}

// Facts returns the combined business fact index.
func (a *App) Facts(ps *store.ProfileStore) map[string]string {
	return agents.BusinessFacts(ps.Master.Get().Profile, ps.Business.Get().Assets)
}

// CaseStudy builds a case study from an asset.
func (a *App) CaseStudy(ctx context.Context, pid, assetID string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	var as *store.Asset
	for _, x := range ps.Business.Get().Assets {
		if x.ID == assetID {
			y := x
			as = &y
		}
	}
	if as == nil {
		return errors.New("ativo não encontrado")
	}
	facts := a.Facts(ps)
	cs, err := agents.MakeCaseStudy(ctx, a.Client(ps), facts, *as)
	if err != nil {
		return err
	}
	log := agents.VerifyClaims(ctx, a.Client(ps), facts, "", cs.Problem, cs.Solution, cs.Result)
	for _, l := range log {
		r.Logf("• %s", l)
	}
	r.SetRedirect("/p/" + pid + "/biz/portfolio")
	return ps.Business.Update(func(d *store.BusinessDoc) error { d.CaseStudies = append(d.CaseStudies, *cs); return nil })
}

// GoalMath computes pipeline numbers for the goal.
type GoalMath struct {
	WonEUR, PipelineEUR, WeightedEUR, RemainingEUR float64
	ProjectMonthsNeeded                            float64
	ProposalsNeeded                                float64
	HoursPerMonthAtCap                             float64
	MonthsLeft                                     int
	Notes                                          []string
}

// ComputeGoal returns the goal math.
func ComputeGoal(b store.BusinessDoc) GoalMath {
	g := b.Goal
	var m GoalMath
	for _, l := range b.Leads {
		v := l.MonthlyEUR * float64(max(l.Months, 1))
		switch l.Stage {
		case "won":
			m.WonEUR += v
		case "lost":
		default:
			m.PipelineEUR += v
			p := l.Probability
			if p <= 0 {
				p = map[string]float64{"lead": 0.05, "contacted": 0.1, "call": 0.25, "proposal": 0.4, "negotiation": 0.6}[l.Stage]
			}
			m.WeightedEUR += v * p
		}
	}
	m.RemainingEUR = math.Max(0, g.AmountEUR-m.WonEUR)
	if g.MonthlyCapEUR > 0 {
		m.ProjectMonthsNeeded = m.RemainingEUR / g.MonthlyCapEUR
	}
	win := g.WinRate
	if win <= 0 {
		win = 0.2
	}
	avgMonths := 3.0
	if m.ProjectMonthsNeeded > 0 {
		m.ProposalsNeeded = math.Ceil(m.ProjectMonthsNeeded / avgMonths / win)
	}
	if g.HourlyRateEUR > 0 && g.MonthlyCapEUR > 0 {
		m.HoursPerMonthAtCap = g.MonthlyCapEUR / g.HourlyRateEUR
		if g.HoursPerWeek > 0 && m.HoursPerMonthAtCap > g.HoursPerWeek*4.33 {
			m.Notes = append(m.Notes, fmt.Sprintf("A €%.0f/h, €%.0f/mês exige ≈%.0f h/mês, acima das ≈%.0f h/mês disponíveis: prefira pacotes de preço fixo ou retainer.", g.HourlyRateEUR, g.MonthlyCapEUR, m.HoursPerMonthAtCap, g.HoursPerWeek*4.33))
		}
	}
	if g.Start != "" && g.PeriodMonths > 0 {
		if t, err := time.Parse("2006-01", g.Start); err == nil {
			end := t.AddDate(0, g.PeriodMonths, 0)
			m.MonthsLeft = int(math.Max(0, math.Ceil(time.Until(end).Hours()/24/30.4)))
		}
	}
	if m.WeightedEUR < m.RemainingEUR && m.RemainingEUR > 0 {
		m.Notes = append(m.Notes, fmt.Sprintf("Cobertura do pipeline: €%.0f ponderado para €%.0f em falta — precisa de mais leads qualificados.", m.WeightedEUR, m.RemainingEUR))
	}
	return m
}

// RunStrategy generates positioning and offers.
func (a *App) RunStrategy(ctx context.Context, pid string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	b := ps.Business.Get()
	r.Logf("Estrategista: a analisar experiência, portfólio e meta…")
	text, offers, err := agents.Strategy(ctx, a.Client(ps), a.Facts(ps), b.Goal, b.Research)
	if err != nil {
		return err
	}
	r.SetRedirect("/p/" + pid + "/biz/strategy")
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		d.Strategy = store.Note{ID: store.NewID(), Title: "Estratégia", Text: text, CreatedAt: time.Now()}
		if len(d.Offers) == 0 {
			d.Offers = offers
		} else {
			for _, o := range offers {
				o.Name = o.Name + " (sugestão)"
				d.Offers = append(d.Offers, o)
			}
		}
		return nil
	})
}

// Lead lookup.
func Lead(b store.BusinessDoc, id string) (store.Lead, bool) {
	for _, l := range b.Leads {
		if l.ID == id {
			return l, true
		}
	}
	return store.Lead{}, false
}

// UpdateLead mutates a lead.
func UpdateLead(ps *store.ProfileStore, id string, fn func(*store.Lead)) error {
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		for i := range d.Leads {
			if d.Leads[i].ID == id {
				fn(&d.Leads[i])
				d.Leads[i].UpdatedAt = time.Now()
				return nil
			}
		}
		return errors.New("lead não encontrado")
	})
}

func (a *App) leadExtra(ps *store.ProfileStore, l store.Lead) string {
	if l.JobID == "" {
		return ""
	}
	if j, ok := Job(ps, l.JobID); ok {
		return j.Title + "\n" + j.Description
	}
	return ""
}

// QualifyLead scores a lead.
func (a *App) QualifyLead(ctx context.Context, pid, id string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	l, ok := Lead(ps.Business.Get(), id)
	if !ok {
		return errors.New("lead não encontrado")
	}
	score, notes, err := agents.QualifyLead(ctx, a.Client(ps), a.Facts(ps), l, a.leadExtra(ps, l))
	if err != nil {
		return err
	}
	return UpdateLead(ps, id, func(x *store.Lead) { x.QualScore, x.Qualification = score, notes })
}

// Proposal writes and verifies a proposal.
func (a *App) Proposal(ctx context.Context, pid, leadID string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	b := ps.Business.Get()
	l, ok := Lead(b, leadID)
	if !ok {
		return errors.New("lead não encontrado")
	}
	facts := a.Facts(ps)
	extra := a.leadExtra(ps, l)
	r.Logf("Redator de propostas: a preparar 3 opções…")
	p, err := agents.MakeProposal(ctx, a.Client(ps), facts, l, b.Offers, b.CaseStudies, extra)
	if err != nil {
		return err
	}
	r.Logf("Verificador: a conferir as afirmações sobre si…")
	leadText := l.Company + ". " + l.Need + ". " + l.Notes + " " + textx.Truncate(extra, 3000)
	for _, s := range agents.VerifyClaims(ctx, a.Client(ps), facts, leadText, p.Context, p.Approach, p.Proof) {
		r.Logf("• %s", s)
	}
	r.SetRedirect("/p/" + pid + "/biz/leads/" + leadID)
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		d.Proposals = append(d.Proposals, *p)
		for i := range d.Leads {
			if d.Leads[i].ID == leadID && (d.Leads[i].Stage == "lead" || d.Leads[i].Stage == "contacted" || d.Leads[i].Stage == "call") {
				d.Leads[i].Stage = "proposal"
			}
		}
		return nil
	})
}

// Brief prepares a call brief.
func (a *App) Brief(ctx context.Context, pid, leadID string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	l, ok := Lead(ps.Business.Get(), leadID)
	if !ok {
		return errors.New("lead não encontrado")
	}
	text, err := agents.CallBrief(ctx, a.Client(ps), a.Facts(ps), l, a.leadExtra(ps, l))
	if err != nil {
		return err
	}
	return UpdateLead(ps, leadID, func(x *store.Lead) { x.Brief = text })
}

// RoleplayStep adds the user's message and the client's reply.
func (a *App) RoleplayStep(ctx context.Context, pid, rpID, msg string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	b := ps.Business.Get()
	var rp *store.Roleplay
	for i := range b.Roleplays {
		if b.Roleplays[i].ID == rpID {
			rp = &b.Roleplays[i]
		}
	}
	if rp == nil {
		return errors.New("sessão não encontrada")
	}
	if strings.TrimSpace(msg) != "" {
		rp.Messages = append(rp.Messages, store.Msg{Role: "user", Text: msg})
	}
	info := ""
	if l, ok := Lead(b, rp.LeadID); ok {
		info = l.Company + ": " + l.Need
	}
	reply, err := agents.RoleplayReply(ctx, a.Client(ps), *rp, info)
	if err != nil {
		return err
	}
	rp.Messages = append(rp.Messages, store.Msg{Role: "client", Text: reply})
	cp := *rp
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		for i := range d.Roleplays {
			if d.Roleplays[i].ID == rpID {
				d.Roleplays[i] = cp
			}
		}
		return nil
	})
}

// RoleplayFeedback evaluates a session.
func (a *App) RoleplayFeedback(ctx context.Context, pid, rpID string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	var rp store.Roleplay
	for _, x := range ps.Business.Get().Roleplays {
		if x.ID == rpID {
			rp = x
		}
	}
	fb, err := agents.RoleplayFeedback(ctx, a.Client(ps), rp)
	if err != nil {
		return err
	}
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		for i := range d.Roleplays {
			if d.Roleplays[i].ID == rpID {
				d.Roleplays[i].Feedback = fb
			}
		}
		return nil
	})
}

// WeeklyStats builds the stats text for the review.
func (a *App) WeeklyStats(ps *store.ProfileStore) string {
	var b strings.Builder
	week := time.Now().AddDate(0, 0, -7)
	jobs := ps.Jobs.Get()
	newJobs, approved, rejected := 0, 0, 0
	for _, j := range jobs.Jobs {
		if j.FetchedAt.After(week) {
			newJobs++
		}
		if j.UpdatedAt.After(week) {
			switch j.Status {
			case store.JobApproved, store.JobApplied:
				approved++
			case store.JobRejected:
				rejected++
			}
		}
	}
	fmt.Fprintf(&b, "Job search (last 7 days): %d new jobs found, %d approved, %d rejected.\n", newJobs, approved, rejected)
	counts := map[string]int{}
	for _, ap := range ps.Apps.Get().Apps {
		counts[ap.Status]++
	}
	fmt.Fprintf(&b, "Applications by status (all time): %v\n", counts)
	if len(jobs.RejectStats) > 0 {
		fmt.Fprintf(&b, "Rejection reasons: %v\n", jobs.RejectStats)
	}
	biz := ps.Business.Get()
	if biz.Enabled {
		m := ComputeGoal(biz)
		fmt.Fprintf(&b, "Business goal: €%.0f in %d months (start %s). Won so far €%.0f. Remaining €%.0f. Pipeline €%.0f (weighted €%.0f). Proposals needed ≈ %.0f. Months left %d.\n",
			biz.Goal.AmountEUR, biz.Goal.PeriodMonths, biz.Goal.Start, m.WonEUR, m.RemainingEUR, m.PipelineEUR, m.WeightedEUR, m.ProposalsNeeded, m.MonthsLeft)
		stages := map[string]int{}
		for _, l := range biz.Leads {
			stages[l.Stage]++
		}
		fmt.Fprintf(&b, "Leads by stage: %v\n", stages)
		var lost []string
		for _, l := range biz.Leads {
			if l.Stage == "lost" && l.LostReason != "" {
				lost = append(lost, l.LostReason)
			}
		}
		if len(lost) > 0 {
			fmt.Fprintf(&b, "Lost reasons: %s\n", strings.Join(lost, "; "))
		}
		fmt.Fprintf(&b, "Proposals written: %d. Case studies: %d. Portfolio assets: %d.\n", len(biz.Proposals), len(biz.CaseStudies), len(biz.Assets))
	}
	return b.String()
}

// RunWeeklyReview writes the review note.
func (a *App) RunWeeklyReview(ctx context.Context, pid string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	text, err := agents.WeeklyReview(ctx, a.Client(ps), a.WeeklyStats(ps))
	if err != nil {
		return err
	}
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		d.Reviews = append([]store.Note{{ID: store.NewID(), Title: "Reunião semanal " + time.Now().Format("02/01/2006"), Text: text, CreatedAt: time.Now()}}, d.Reviews...)
		if len(d.Reviews) > 26 {
			d.Reviews = d.Reviews[:26]
		}
		return nil
	})
}

// Research runs a market research query using a search API (if configured)
// plus any URLs the user gives.
func (a *App) Research(ctx context.Context, pid, query string, urls []string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	var srcs, texts []string
	api := a.Root.Global.Get().SearchAPI
	if api != "" {
		r.Logf("A pesquisar na web (%s)…", api)
		res, err := a.search(ctx, api, query)
		if err != nil {
			r.Logf("⚠️ pesquisa: %v", err)
		}
		for _, x := range res {
			srcs = append(srcs, x[0])
			texts = append(texts, x[1])
		}
	}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		r.Logf("A ler %s…", u)
		t, err := textx.FetchURL(ctx, u)
		if err != nil {
			r.Logf("⚠️ %s: %v", u, err)
			continue
		}
		srcs = append(srcs, u)
		texts = append(texts, t)
	}
	// enrich top search hits with page text
	for i := 0; i < len(srcs) && i < 4 && api != ""; i++ {
		if t, err := textx.FetchURL(ctx, srcs[i]); err == nil && len(t) > len(texts[i]) {
			texts[i] = t
		}
	}
	if len(srcs) == 0 {
		return errors.New("sem fontes: configure uma API de pesquisa (Brave/Tavily) em Configurações ou cole links")
	}
	r.Logf("Analista de mercado: a resumir %d fontes…", len(srcs))
	text, err := agents.ResearchSummary(ctx, a.Client(ps), query, srcs, texts)
	if err != nil {
		return err
	}
	r.SetRedirect("/p/" + pid + "/biz/research")
	return ps.Business.Update(func(d *store.BusinessDoc) error {
		d.Research = append([]store.Note{{ID: store.NewID(), Title: query, Text: text, Sources: srcs, CreatedAt: time.Now()}}, d.Research...)
		return nil
	})
}

func (a *App) search(ctx context.Context, api, q string) ([][2]string, error) {
	cl := &http.Client{Timeout: 30 * time.Second}
	var out [][2]string
	switch api {
	case "brave":
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.search.brave.com/res/v1/web/search?count=8&q="+url.QueryEscape(q), nil)
		req.Header.Set("X-Subscription-Token", a.Secrets.Get("brave_key"))
		req.Header.Set("Accept", "application/json")
		resp, err := cl.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("Brave HTTP %d", resp.StatusCode)
		}
		var r struct {
			Web struct {
				Results []struct {
					URL         string `json:"url"`
					Title       string `json:"title"`
					Description string `json:"description"`
				} `json:"results"`
			} `json:"web"`
		}
		_ = json.Unmarshal(b, &r)
		for _, x := range r.Web.Results {
			out = append(out, [2]string{x.URL, x.Title + "\n" + textx.HTMLToText(x.Description)})
		}
	case "tavily":
		body, _ := json.Marshal(map[string]any{"api_key": a.Secrets.Get("tavily_key"), "query": q, "max_results": 8})
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.tavily.com/search", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cl.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("Tavily HTTP %d", resp.StatusCode)
		}
		var r struct {
			Results []struct {
				URL     string `json:"url"`
				Title   string `json:"title"`
				Content string `json:"content"`
			} `json:"results"`
		}
		_ = json.Unmarshal(b, &r)
		for _, x := range r.Results {
			out = append(out, [2]string{x.URL, x.Title + "\n" + x.Content})
		}
	}
	return out, nil
}

// LeadFromJob creates a CRM lead from a project/contract job.
func (a *App) LeadFromJob(ps *store.ProfileStore, jobID string) (string, error) {
	j, ok := Job(ps, jobID)
	if !ok {
		return "", errors.New("vaga não encontrada")
	}
	l := store.Lead{ID: store.NewID(), Company: j.Company, Source: j.Source, URL: j.URL, Need: j.Title, Stage: "lead", JobID: j.ID, CreatedAt: time.Now(), UpdatedAt: time.Now(), Months: 3}
	if j.Analysis != nil {
		l.Need = j.Title + " — " + j.Analysis.Summary
		if j.Analysis.DurationWeeks > 0 {
			l.Months = max(1, j.Analysis.DurationWeeks/4)
		}
	}
	err := ps.Business.Update(func(d *store.BusinessDoc) error { d.Leads = append(d.Leads, l); return nil })
	return l.ID, err
}

// SortedLeads returns leads ordered by stage then next action.
func SortedLeads(b store.BusinessDoc) []store.Lead {
	order := map[string]int{"negotiation": 0, "proposal": 1, "call": 2, "contacted": 3, "lead": 4, "won": 5, "lost": 6}
	ls := append([]store.Lead(nil), b.Leads...)
	sort.SliceStable(ls, func(i, j int) bool {
		if order[ls[i].Stage] != order[ls[j].Stage] {
			return order[ls[i].Stage] < order[ls[j].Stage]
		}
		return ls[i].NextActionAt < ls[j].NextActionAt
	})
	return ls
}

// ---------- fiscal ----------

// Ficha generates a new fiscal brief version.
func (a *App) Ficha(ctx context.Context, pid string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	m, _ := a.Root.Meta(pid)
	fd := ps.Fiscal.Get()
	if fd.Settings.Residence == "" {
		return errors.New("indique primeiro a residência fiscal")
	}
	r.Logf("A preparar a ficha a partir da base de regras…")
	text, err := agents.GenerateFicha(ctx, a.Client(ps), m.DisplayName, fd.Settings)
	if err != nil {
		return err
	}
	r.SetRedirect("/p/" + pid + "/fiscal")
	return ps.Fiscal.Update(func(d *store.FiscalDoc) error {
		d.Fichas = append([]store.Ficha{{Version: len(d.Fichas) + 1, CreatedAt: time.Now(), VerifiedYear: time.Now().Year(), Text: text}}, d.Fichas...)
		return nil
	})
}
