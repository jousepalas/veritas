package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"veritas/internal/agents"
	"veritas/internal/rules"
	"veritas/internal/store"
	"veritas/internal/tasks"
)

var regKeys = []string{"nl_zzp", "nl_bv", "pt_independente", "pt_empresa", "br_mei", "br_me", "ao_conta_propria", "other"}
var restrKeys = []string{"side_work_clause", "non_solicitation", "non_compete", "permit_conditions"}

func (s *Server) fiscal(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	fd := ps.Fiscal.Get()
	gross := fnum(r, "gross", 0)
	var eq float64
	var eqText string
	if gross > 0 {
		eq, eqText = agents.Equivalence(fd.Settings, gross)
	}
	cc := strings.ToLower(r.URL.Query().Get("rules"))
	var rulesText string
	if cc != "" {
		rulesText, _ = rules.Get(cc)
	}
	per, _ := s.A.Personal(pid)
	ccs := rules.Countries()
	reviewDue := len(fd.Fichas) > 0 && fd.Fichas[0].VerifiedYear < time.Now().Year()
	s.render(w, r, "fiscal", page{"F": fd, "S": fd.Settings, "RegKeys": regKeys, "RestrKeys": restrKeys, "Gross": gross, "Eq": eq, "EqText": eqText,
		"RulesCC": cc, "RulesText": rulesText, "RulesList": ccs, "FiscalIDs": per.FiscalIDs, "ReviewDue": reviewDue, "Year": time.Now().Year()})
}

func (s *Server) saveFiscal(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	_ = ps.Fiscal.Update(func(d *store.FiscalDoc) error {
		st := &d.Settings
		st.Residence = strings.ToUpper(strings.TrimSpace(r.FormValue("residence")))
		st.Statuses = r.Form["statuses"]
		st.Registrations = r.Form["registrations"]
		st.Restrictions = r.Form["restrictions"]
		st.Notes = r.FormValue("notes")
		if st.EffectiveRates == nil {
			st.EffectiveRates = map[string]float64{}
		}
		for _, k := range []string{"employee", "self_employed"} {
			v := fnum(r, "rate_"+k, 0)
			if v > 1 {
				v = v / 100
			}
			st.EffectiveRates[k] = v
		}
		st.BillableHours = fnum(r, "billable_hours", 1400)
		st.ExtrasPct = fnum(r, "extras_pct", 30)
		if st.ExtrasPct > 1 {
			st.ExtrasPct /= 100
		}
		st.CostsYearEUR = fnum(r, "costs_year", 0)
		return nil
	})
	s.A.Rescore(ps)
	redirect(w, r, withMsg("/p/"+pid+"/fiscal", "Situação guardada. Etiquetas e líquido das vagas recalculados."))
}

func (s *Server) ficha(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.task(w, r, pid, "Ficha de enquadramento", "/p/"+pid+"/fiscal", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.Ficha(ctx, pid, rep)
	})
}

func (s *Server) fichaConfirm(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = ps.Fiscal.Update(func(d *store.FiscalDoc) error {
		if len(d.Fichas) > 0 {
			if t := strings.TrimSpace(r.FormValue("text")); t != "" {
				d.Fichas[0].Text = t
			}
			d.Fichas[0].Confirmed = true
			d.Fichas[0].VerifiedYear = time.Now().Year()
		}
		return nil
	})
	redirect(w, r, withMsg("/p/"+pid+"/fiscal", "Ficha confirmada."))
}

func (s *Server) saveRules(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	cc := strings.ToLower(r.PathValue("cc"))
	if err := rules.Save(cc, r.FormValue("text")); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/fiscal?rules="+cc, err))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/fiscal?rules="+cc, "Base de regras atualizada (cópia local)."))
}
