package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"veritas/internal/app"
	"veritas/internal/store"
	"veritas/internal/tasks"
)

var checklistItems = []struct{ Key, Label string }{
	{"contract", "Li o meu contrato atual: trabalho paralelo (nevenwerkzaamheden), não-angariação (relatiebeding) e não-concorrência"},
	{"permission", "Se necessário, pedi autorização por escrito ao empregador"},
	{"kvk", "Inscrição como autónomo feita (ex.: KVK) e número de IVA/BTW recebido"},
	{"invoice", "Modelo de fatura com os elementos obrigatórios"},
	{"insurance", "Seguro de responsabilidade profissional avaliado"},
	{"terms", "Condições gerais, SOW e cláusula de propriedade intelectual do código"},
	{"accountant", "Falei com um contabilista sobre a minha situação"},
	{"cases", "2–3 case studies profundos publicados (com domínio próprio)"},
}

func (s *Server) biz(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	b := ps.Business.Get()
	s.render(w, r, "biz", page{"B": b, "M": app.ComputeGoal(b), "Checklist": checklistItems, "Leads": app.SortedLeads(b)})
}

func (s *Server) saveBiz(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	_ = ps.Business.Update(func(d *store.BusinessDoc) error {
		switch r.FormValue("section") {
		case "enable":
			d.Enabled = r.FormValue("enabled") == "on"
		case "goal":
			d.Goal = store.Goal{AmountEUR: fnum(r, "amount", 0), PeriodMonths: inum(r, "months", 12), Start: r.FormValue("start"), MonthlyCapEUR: fnum(r, "cap", 0),
				HourlyRateEUR: fnum(r, "hourly", 0), WinRate: fnum(r, "win", 20) / 100, HoursPerWeek: fnum(r, "hours", 0)}
		case "checklist":
			d.Checklist = map[string]bool{}
			for _, c := range checklistItems {
				d.Checklist[c.Key] = r.FormValue("ck_"+c.Key) == "on"
			}
		}
		return nil
	})
	redirect(w, r, withMsg("/p/"+pid+"/biz", "Guardado."))
}

func (s *Server) portfolio(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.render(w, r, "portfolio", page{"B": ps.Business.Get()})
}

func (s *Server) addAsset(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseMultipartForm(80 << 20)
	as := store.Asset{Kind: r.FormValue("kind"), Name: strings.TrimSpace(r.FormValue("name")), Ref: strings.TrimSpace(r.FormValue("ref")),
		Confidential: r.FormValue("confidential") == "on", UserSummary: r.FormValue("summary"), Outcomes: r.FormValue("outcomes")}
	var zipData []byte
	if f, _, err := r.FormFile("zip"); err == nil {
		zipData, _ = io.ReadAll(io.LimitReader(f, 80<<20))
		f.Close()
		as.Kind = "code"
	}
	if as.Name == "" {
		as.Name = as.Ref
	}
	if as.Name == "" {
		redirect(w, r, withErr("/p/"+pid+"/biz/portfolio", errors.New("dê um nome ao projeto")))
		return
	}
	s.task(w, r, pid, "Analisar portfólio: "+as.Name, "/p/"+pid+"/biz/portfolio", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.AddAsset(ctx, pid, as, zipData, rep)
	})
}

func (s *Server) updateAsset(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	_ = ps.Business.Update(func(d *store.BusinessDoc) error {
		if r.FormValue("delete") == "on" {
			out := d.Assets[:0]
			for _, a := range d.Assets {
				if a.ID != id {
					out = append(out, a)
				}
			}
			d.Assets = out
			return nil
		}
		for i := range d.Assets {
			if d.Assets[i].ID == id {
				d.Assets[i].Outcomes = r.FormValue("outcomes")
				d.Assets[i].UserSummary = r.FormValue("summary")
				// facts edited by the user
				var keep []int
				for k := range d.Assets[i].Facts {
					if r.FormValue("del_"+d.Assets[i].Facts[k].ID) != "on" {
						keep = append(keep, k)
					}
				}
				var nf = d.Assets[i].Facts[:0:0]
				for _, k := range keep {
					nf = append(nf, d.Assets[i].Facts[k])
				}
				d.Assets[i].Facts = nf
			}
		}
		return nil
	})
	redirect(w, r, withMsg("/p/"+pid+"/biz/portfolio", "Guardado."))
}

func (s *Server) caseStudy(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	s.task(w, r, pid, "Case study", "/p/"+pid+"/biz/portfolio", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.CaseStudy(ctx, pid, id, rep)
	})
}

func (s *Server) deleteCase(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	_ = ps.Business.Update(func(d *store.BusinessDoc) error {
		out := d.CaseStudies[:0]
		for _, c := range d.CaseStudies {
			if c.ID != id {
				out = append(out, c)
			}
		}
		d.CaseStudies = out
		return nil
	})
	redirect(w, r, "/p/"+pid+"/biz/portfolio")
}

func (s *Server) strategy(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.render(w, r, "strategy", page{"B": ps.Business.Get()})
}

func (s *Server) runStrategy(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.task(w, r, pid, "Estratégia", "/p/"+pid+"/biz/strategy", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.RunStrategy(ctx, pid, rep)
	})
}

func (s *Server) saveOffers(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	ids := r.Form["o_id"]
	var offers []store.Offer
	for i := range ids {
		name := at(r.Form["o_name"], i)
		if name == "" || r.FormValue("o_del_"+at(ids, i)) == "on" {
			continue
		}
		id := at(ids, i)
		if id == "" {
			id = store.NewID()
		}
		var price float64
		if v := at(r.Form["o_price"], i); v != "" {
			price = fnumStr(v)
		}
		offers = append(offers, store.Offer{ID: id, Name: name, Type: at(r.Form["o_type"], i), Description: at(r.Form["o_desc"], i), PriceEUR: price, Duration: at(r.Form["o_dur"], i)})
	}
	_ = ps.Business.Update(func(d *store.BusinessDoc) error { d.Offers = offers; return nil })
	redirect(w, r, withMsg("/p/"+pid+"/biz/strategy", "Ofertas guardadas."))
}

// fnumStr parses "5.000", "5000", "5000,50" or "€ 5.000".
func fnumStr(s string) float64 {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "€"))
	if strings.Count(s, ".") >= 1 && strings.Contains(s, ",") || strings.Count(s, ".") > 1 || (strings.Count(s, ".") == 1 && len(s)-strings.Index(s, ".") == 4) {
		s = strings.ReplaceAll(s, ".", "")
	}
	s = strings.ReplaceAll(s, ",", ".")
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func (s *Server) leads(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	b := ps.Business.Get()
	cols := map[string][]store.Lead{}
	for _, l := range b.Leads {
		cols[l.Stage] = append(cols[l.Stage], l)
	}
	s.render(w, r, "leads", page{"B": b, "Cols": cols, "Stages": store.LeadStages, "M": app.ComputeGoal(b)})
}

func (s *Server) addLead(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	l := store.Lead{ID: store.NewID(), Company: strings.TrimSpace(r.FormValue("company")), Person: r.FormValue("person"), Source: r.FormValue("source"), URL: r.FormValue("url"),
		Need: r.FormValue("need"), Notes: r.FormValue("notes"), Stage: "lead", MonthlyEUR: fnum(r, "monthly", 0), Months: inum(r, "months", 3), CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if l.Company == "" {
		redirect(w, r, withErr("/p/"+pid+"/biz/leads", errors.New("indique a empresa")))
		return
	}
	_ = ps.Business.Update(func(d *store.BusinessDoc) error { d.Leads = append(d.Leads, l); d.Enabled = true; return nil })
	redirect(w, r, "/p/"+pid+"/biz/leads/"+l.ID)
}

func (s *Server) leadPage(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	b := ps.Business.Get()
	l, found := app.Lead(b, r.PathValue("lid"))
	if !found {
		http.NotFound(w, r)
		return
	}
	var props []store.Proposal
	for _, p := range b.Proposals {
		if p.LeadID == l.ID {
			props = append(props, p)
		}
	}
	var rps []store.Roleplay
	for _, x := range b.Roleplays {
		if x.LeadID == l.ID {
			rps = append(rps, x)
		}
	}
	s.render(w, r, "lead", page{"L": l, "Props": props, "RPs": rps, "Stages": store.LeadStages})
}

func (s *Server) saveLead(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	lid := r.PathValue("lid")
	if r.FormValue("delete") == "on" {
		_ = ps.Business.Update(func(d *store.BusinessDoc) error {
			out := d.Leads[:0]
			for _, l := range d.Leads {
				if l.ID != lid {
					out = append(out, l)
				}
			}
			d.Leads = out
			return nil
		})
		redirect(w, r, "/p/"+pid+"/biz/leads")
		return
	}
	err := app.UpdateLead(ps, lid, func(l *store.Lead) {
		if r.Form.Has("stage") || r.FormValue("stage") != "" {
			l.Stage = pick(r.FormValue("stage"), l.Stage)
		}
		if r.FormValue("only_stage") == "1" {
			return
		}
		l.Company, l.Person, l.Source, l.URL = r.FormValue("company"), r.FormValue("person"), r.FormValue("source"), r.FormValue("url")
		l.Need, l.Notes = r.FormValue("need"), r.FormValue("notes")
		l.MonthlyEUR, l.Months, l.Probability = fnum(r, "monthly", 0), inum(r, "months", 1), fnum(r, "prob", 0)/100
		l.NextAction, l.NextActionAt, l.LostReason = r.FormValue("next_action"), r.FormValue("next_at"), r.FormValue("lost_reason")
	})
	if err != nil {
		redirect(w, r, withErr(back(r, "/p/"+pid+"/biz/leads"), err))
		return
	}
	redirect(w, r, withMsg(back(r, "/p/"+pid+"/biz/leads/"+lid), "Lead atualizado."))
}

func (s *Server) qualify(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	lid := r.PathValue("lid")
	s.task(w, r, pid, "Qualificar lead", "/p/"+pid+"/biz/leads/"+lid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.QualifyLead(ctx, pid, lid)
	})
}

func (s *Server) brief(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	lid := r.PathValue("lid")
	s.task(w, r, pid, "Preparar call", "/p/"+pid+"/biz/leads/"+lid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.Brief(ctx, pid, lid)
	})
}

func (s *Server) proposal(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	lid := r.PathValue("lid")
	s.task(w, r, pid, "Proposta", "/p/"+pid+"/biz/leads/"+lid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.Proposal(ctx, pid, lid, rep)
	})
}

func (s *Server) proposalPage(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	b := ps.Business.Get()
	var p *store.Proposal
	for i := range b.Proposals {
		if b.Proposals[i].ID == r.PathValue("id") {
			p = &b.Proposals[i]
		}
	}
	if p == nil {
		http.NotFound(w, r)
		return
	}
	l, _ := app.Lead(b, p.LeadID)
	per, _ := s.A.Personal(pid)
	s.render(w, r, "proposal", page{"P": p, "L": l, "Per": per, "Print": r.URL.Query().Get("print") == "1"})
}

func (s *Server) newRoleplay(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	rp := store.Roleplay{ID: store.NewID(), LeadID: r.PathValue("lid"), Scenario: pick(r.FormValue("scenario"), "Discovery call: the client explains a need and asks about price and timeline."), CreatedAt: time.Now()}
	_ = ps.Business.Update(func(d *store.BusinessDoc) error { d.Roleplays = append(d.Roleplays, rp); return nil })
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := s.A.RoleplayStep(ctx, pid, rp.ID, ""); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/biz/roleplay/"+rp.ID, err))
		return
	}
	redirect(w, r, "/p/"+pid+"/biz/roleplay/"+rp.ID)
}

func (s *Server) roleplay(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	for _, x := range ps.Business.Get().Roleplays {
		if x.ID == r.PathValue("rid") {
			s.render(w, r, "roleplay", page{"R": x})
			return
		}
	}
	http.NotFound(w, r)
}

func (s *Server) roleplayMsg(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	rid := r.PathValue("rid")
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := s.A.RoleplayStep(ctx, pid, rid, r.FormValue("msg")); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/biz/roleplay/"+rid, err))
		return
	}
	redirect(w, r, "/p/"+pid+"/biz/roleplay/"+rid+"#end")
}

func (s *Server) roleplayFeedback(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	rid := r.PathValue("rid")
	s.task(w, r, pid, "Feedback do coach", "/p/"+pid+"/biz/roleplay/"+rid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.RoleplayFeedback(ctx, pid, rid)
	})
}

func (s *Server) research(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.render(w, r, "research", page{"B": ps.Business.Get(), "API": s.A.Root.Global.Get().SearchAPI})
}

func (s *Server) runResearch(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.FormValue("q"))
	urls := strings.Split(r.FormValue("urls"), "\n")
	if q == "" {
		redirect(w, r, withErr("/p/"+pid+"/biz/research", errors.New("escreva a pergunta")))
		return
	}
	s.task(w, r, pid, "Pesquisa de mercado", "/p/"+pid+"/biz/research", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.Research(ctx, pid, q, urls, rep)
	})
}

func (s *Server) reviews(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.render(w, r, "reviews", page{"B": ps.Business.Get(), "Stats": s.A.WeeklyStats(ps)})
}

func (s *Server) runReview(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.task(w, r, pid, "Reunião semanal", "/p/"+pid+"/biz/reviews", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.RunWeeklyReview(ctx, pid)
	})
}
