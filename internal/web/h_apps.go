package web

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"veritas/internal/app"
	"veritas/internal/store"
	"veritas/internal/tasks"
)

type appRow struct {
	*store.Application
	Job *store.Job
	Due bool
}

func (s *Server) apps(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	filter := r.URL.Query().Get("s")
	jd := ps.Jobs.Get()
	var rows []appRow
	counts := map[string]int{}
	for _, a := range ps.Apps.Get().Apps {
		counts[a.Status]++
		if filter != "" && a.Status != filter {
			continue
		}
		rows = append(rows, appRow{Application: a, Job: jd.Jobs[a.JobID], Due: a.FollowUpAt != nil && a.FollowUpAt.Before(time.Now()) && a.Status == store.AppSent})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].UpdatedAt.After(rows[j].UpdatedAt) })
	statuses := []string{store.AppDraft, store.AppReady, store.AppSent, store.AppInterview, store.AppOffer, store.AppRejected, store.AppNoReply, store.AppWithdrawn}
	s.render(w, r, "apps", page{"Rows": rows, "Counts": counts, "Filter": filter, "Statuses": statuses, "SentToday": app.SentToday(ps), "Max": ps.Config.Get().MaxEmailsDay})
}

func (s *Server) appPage(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	a, found := app.GetApp(ps, r.PathValue("aid"))
	if !found {
		http.NotFound(w, r)
		return
	}
	j, _ := app.Job(ps, a.JobID)
	if j == nil {
		j = &store.Job{Title: "(vaga apagada)"}
	}
	prof := ps.Master.Get().Profile
	type expView struct {
		ID, Title, Company, Period string
		Bullets                    []store.Claim
	}
	var exps []expView
	if a.CV != nil {
		for _, e := range a.CV.Experiences {
			x, _ := prof.Exp(e.ID)
			exps = append(exps, expView{e.ID, x.Title, x.Company, x.Period(), e.Bullets})
		}
	}
	type projView struct {
		ID, Name string
		Lines    []store.Claim
	}
	var projs []projView
	if a.CV != nil {
		for _, p := range a.CV.Projects {
			x, _ := prof.Proj(p.ID)
			projs = append(projs, projView{p.ID, x.Name, p.Lines})
		}
	}
	per, _ := s.A.Personal(pid)
	statuses := []string{store.AppDraft, store.AppReady, store.AppSent, store.AppInterview, store.AppOffer, store.AppRejected, store.AppNoReply, store.AppWithdrawn}
	var allSkills []string
	for _, sk := range prof.Skills {
		allSkills = append(allSkills, sk.Name)
	}
	follow := ""
	if a.SentAt != nil {
		follow = app.FollowUpDraft(per, j, a)
	}
	files := map[string]string{}
	for k, v := range a.Files {
		files[k] = filepath.Base(v)
	}
	s.render(w, r, "app", page{"A": a, "J": j, "Exps": exps, "Projs": projs, "Statuses": statuses, "Gmail": per.GmailToken != "", "From": per.GmailEmail,
		"AllSkills": strings.Join(allSkills, ", "), "Follow": follow, "Files": files, "Experiences": prof.Experiences, "SentToday": app.SentToday(ps), "Max": ps.Config.Get().MaxEmailsDay})
}

func (s *Server) appEdit(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid := r.PathValue("aid")
	_ = r.ParseForm()
	var edits []app.Edit
	for k, v := range r.PostForm {
		if strings.HasPrefix(k, "c:") && len(v) > 0 {
			edits = append(edits, app.Edit{Path: k[2:], Text: v[0]})
		}
	}
	prof := ps.Master.Get().Profile
	var skills []string
	if r.Form.Has("skills") {
		skills = []string{}
		for _, sk := range csv(r.FormValue("skills")) {
			if prof.HasSkill(sk) {
				skills = append(skills, sk)
			}
		}
	}
	subject, to := r.FormValue("subject"), r.FormValue("email_to")
	s.task(w, r, pid, "Guardar edições", "/p/"+pid+"/apps/"+aid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.SaveEdits(ctx, pid, aid, edits, skills, subject, to, rep)
	})
}

func (s *Server) appRegen(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid, sec := r.PathValue("aid"), r.FormValue("section")
	s.task(w, r, pid, "Regenerar "+sec, "/p/"+pid+"/apps/"+aid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.Regenerate(ctx, pid, aid, sec, rep)
	})
}

func (s *Server) appSend(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid := r.PathValue("aid")
	if r.FormValue("confirm") != "on" {
		redirect(w, r, withErr("/p/"+pid+"/apps/"+aid, errors.New("marque a confirmação antes de enviar")))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := s.A.Send(ctx, pid, aid); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/apps/"+aid, err))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/apps/"+aid, "Enviado! Lembrete de follow-up criado."))
}

func (s *Server) appApplied(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid := r.PathValue("aid")
	if err := s.A.MarkApplied(pid, aid); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/apps/"+aid, err))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/apps/"+aid, "Marcado como submetido."))
}

func (s *Server) appStatus(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid := r.PathValue("aid")
	if err := s.A.SetAppStatus(pid, aid, r.FormValue("status"), r.FormValue("notes"), r.FormValue("follow_up")); err != nil {
		redirect(w, r, withErr(back(r, "/p/"+pid+"/apps/"+aid), err))
		return
	}
	redirect(w, r, withMsg(back(r, "/p/"+pid+"/apps/"+aid), "Tracker atualizado."))
}

func (s *Server) appAddFact(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid := r.PathValue("aid")
	text, target := strings.TrimSpace(r.FormValue("text")), r.FormValue("target")
	if r.FormValue("true") != "on" {
		redirect(w, r, withErr("/p/"+pid+"/apps/"+aid, errors.New("confirme que a frase é verdadeira")))
		return
	}
	s.task(w, r, pid, "Adicionar fato ao perfil", "/p/"+pid+"/apps/"+aid, func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.AddFactFromEdit(ctx, pid, aid, text, target, rep)
	})
}

func (s *Server) appRender(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	aid := r.PathValue("aid")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	if err := s.A.RenderApp(ctx, pid, aid); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/apps/"+aid, err))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/apps/"+aid, "Ficheiros gerados de novo."))
}

func (s *Server) appFile(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	a, found := app.GetApp(ps, r.PathValue("aid"))
	if !found {
		http.NotFound(w, r)
		return
	}
	p := a.Files[r.PathValue("key")]
	if p == "" || !strings.HasPrefix(filepath.Clean(p), filepath.Clean(ps.Path("output"))) {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("dl") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(p)+`"`)
	}
	if strings.HasSuffix(p, ".txt") {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	http.ServeFile(w, r, p)
}
