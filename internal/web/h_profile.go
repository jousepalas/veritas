package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"veritas/internal/agents"
	"veritas/internal/app"
	"veritas/internal/profile"
	"veritas/internal/rules"
	"veritas/internal/store"
	"veritas/internal/tasks"
	"veritas/internal/vault"
)

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	meta, _ := s.A.Root.Meta(pid)
	if !meta.Active {
		redirect(w, r, "/p/"+pid+"/onboarding")
		return
	}
	s.A.Root.Touch(pid)
	cfg := ps.Config.Get()
	jd := ps.Jobs.Get()
	type gstat struct {
		Key, Name        string
		New, Total, Good int
	}
	var gs []gstat
	for _, g := range cfg.Groups {
		if !g.Enabled {
			continue
		}
		st := gstat{Key: g.Key, Name: g.Name}
		for _, j := range jd.Jobs {
			if j.Group != g.Key || j.Status != store.JobNew || j.Filtered {
				continue
			}
			st.Total++
			if j.FetchedAt.After(jd.LastVisit) {
				st.New++
			}
			if j.Score != nil && j.Score.Total >= float64(cfg.MinScore) {
				st.Good++
			}
		}
		gs = append(gs, st)
	}
	var due []*store.Application
	counts := map[string]int{}
	for _, a := range ps.Apps.Get().Apps {
		counts[a.Status]++
		if a.FollowUpAt != nil && a.FollowUpAt.Before(time.Now()) && a.Status == store.AppSent {
			due = append(due, a)
		}
	}
	per, _ := s.A.Personal(pid)
	fd := ps.Fiscal.Get()
	fiscalReview := false
	if len(fd.Fichas) > 0 && fd.Fichas[0].VerifiedYear < time.Now().Year() {
		fiscalReview = true
	}
	rulesOld := rules.ReviewYear([]string{fd.Settings.Residence}) < time.Now().Year()
	biz := ps.Business.Get()
	var gm app.GoalMath
	if biz.Enabled {
		gm = app.ComputeGoal(biz)
	}
	jobsByID := jd.Jobs
	s.render(w, r, "dashboard", page{"Groups": gs, "Due": due, "Counts": counts, "Jobs": jobsByID, "LastRun": jd.LastRun, "RunLog": jd.LastRunLog,
		"Tasks": s.A.Tasks.Recent(pid, 5), "Gmail": per.GmailToken != "", "FiscalReview": fiscalReview, "RulesOld": rulesOld && fd.Settings.Residence != "",
		"Biz": biz, "Goal": gm, "Cfg": cfg, "Global": s.A.Root.Global.Get(), "HasFicha": len(fd.Fichas) > 0, "Reviews": biz.Reviews})
}

// ---------- onboarding ----------

func (s *Server) onboarding(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	per, _ := s.A.Personal(pid)
	doc := ps.Master.Get()
	s.render(w, r, "onboarding", page{"Per": per, "HasProfile": len(doc.Profile.Experiences) > 0, "Doc": doc, "Photo": s.A.PhotoPath(ps) != ""})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	per, _ := s.A.Personal(pid)
	_, gmailApp := s.A.GmailApp()
	s.render(w, r, "me", page{"Per": per, "Photo": s.A.PhotoPath(ps) != "", "PIN": vault.HasPIN(ps.Dir, "vault"), "GmailApp": gmailApp, "Versions": ps.Versions()})
}

func (s *Server) saveMe(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	age, _ := strconv.Atoi(r.FormValue("age"))
	err := s.A.SavePersonal(pid, func(p *vault.Personal) {
		p.Name = strings.TrimSpace(r.FormValue("name"))
		p.Email = strings.TrimSpace(r.FormValue("email"))
		p.Phone = strings.TrimSpace(r.FormValue("phone"))
		p.LinkedIn = strings.TrimSpace(r.FormValue("linkedin"))
		p.GitHub = strings.TrimSpace(r.FormValue("github"))
		p.Website = strings.TrimSpace(r.FormValue("website"))
		p.City = strings.TrimSpace(r.FormValue("city"))
		p.Country = strings.TrimSpace(r.FormValue("country"))
		p.Age = age
		if r.Form.Has("fiscal_ids") {
			p.FiscalIDs = r.FormValue("fiscal_ids")
		}
	})
	if err != nil {
		redirect(w, r, withErr(back(r, "/p/"+pid+"/me"), err))
		return
	}
	if n := strings.TrimSpace(r.FormValue("name")); n != "" {
		_ = s.A.Root.UpdateMeta(pid, func(m *store.ProfileMeta) {
			if m.DisplayName == "" || r.FormValue("rename") == "on" {
				m.DisplayName = n
			}
		})
	}
	redirect(w, r, withMsg(back(r, "/p/"+pid+"/me"), "Dados pessoais guardados no cofre encriptado."))
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(40 << 20); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/onboarding", err))
		return
	}
	var ups []app.Upload
	for _, fh := range r.MultipartForm.File["files"] {
		f, err := fh.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(f, 30<<20))
		f.Close()
		ups = append(ups, app.Upload{Name: fh.Filename, Data: b})
	}
	pasted := r.FormValue("pasted")
	if len(ups) == 0 && strings.TrimSpace(pasted) == "" {
		redirect(w, r, withErr("/p/"+pid+"/onboarding", errors.New("escolha um ficheiro ou cole o texto do CV")))
		return
	}
	if !s.A.HasLLM() {
		redirect(w, r, withErr("/settings", errors.New("adicione primeiro uma chave de IA (Gemini é grátis) para extrair o perfil")))
		return
	}
	s.task(w, r, pid, "Criar perfil a partir do CV", "/p/"+pid+"/onboarding/interview", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.IngestCV(ctx, pid, ups, pasted, rep)
	})
}

func (s *Server) interview(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	qs := ps.Interview.Get().Questions
	open := 0
	for _, q := range qs {
		if q.Status == "open" || q.Status == "answered" {
			open++
		}
	}
	s.render(w, r, "interview", page{"Qs": qs, "Open": open})
}

func (s *Server) saveInterview(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	_ = ps.Interview.Update(func(d *store.InterviewDoc) error {
		for i := range d.Questions {
			q := &d.Questions[i]
			if v, ok := r.Form["a_"+q.ID]; ok {
				ans := strings.TrimSpace(v[0])
				q.Answer = ans
				if ans != "" && q.Status != "applied" {
					q.Status = "answered"
				}
			}
			if r.FormValue("skip_"+q.ID) == "on" {
				q.Status = "skipped"
			}
		}
		return nil
	})
	switch r.FormValue("action") {
	case "apply":
		s.task(w, r, pid, "Integrar respostas da entrevista", "/p/"+pid+"/profile", func(ctx context.Context, rep tasks.Reporter) error {
			return s.A.ApplyInterview(ctx, pid, rep)
		})
	case "more":
		s.task(w, r, pid, "Novas perguntas da entrevista", "/p/"+pid+"/onboarding/interview", func(ctx context.Context, rep tasks.Reporter) error {
			return s.A.MoreQuestions(ctx, pid, rep)
		})
	default:
		redirect(w, r, withMsg("/p/"+pid+"/onboarding/interview", "Respostas guardadas."))
	}
}

// ---------- master profile editor ----------

func (s *Server) profilePage(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	doc := ps.Master.Get()
	b, _ := json.MarshalIndent(doc.Profile, "", "  ")
	var skills, edu, certs, langs []string
	for _, sk := range doc.Profile.Skills {
		skills = append(skills, strings.Join([]string{sk.Name, sk.Category, strings.Join(sk.Evidence, ", ")}, " | "))
	}
	for _, e := range doc.Profile.Education {
		edu = append(edu, strings.Join([]string{e.Degree, e.Institution, e.City, e.Year, e.Status}, " | "))
	}
	for _, c := range doc.Profile.Certifications {
		certs = append(certs, strings.Join([]string{c.Name, c.Issuer, c.Date, c.Expires}, " | "))
	}
	for _, l := range doc.Profile.Languages {
		langs = append(langs, l.Name+" | "+l.Level)
	}
	findings := agents.Findings(doc.Profile)
	s.render(w, r, "profile", page{"Doc": doc, "P": doc.Profile, "JSON": string(b), "Skills": strings.Join(skills, "\n"), "Edu": strings.Join(edu, "\n"),
		"Certs": strings.Join(certs, "\n"), "Langs": strings.Join(langs, "\n"), "Years": doc.Profile.TotalYears(), "Findings": findings, "Versions": ps.Versions()})
}

func formList(r *http.Request, k string) []string { return r.Form[k] }

func at(l []string, i int) string {
	if i < len(l) {
		return strings.TrimSpace(l[i])
	}
	return ""
}

func splitPipe(line string, n int) []string {
	parts := strings.Split(line, "|")
	out := make([]string, n)
	for i := 0; i < n && i < len(parts); i++ {
		out[i] = strings.TrimSpace(parts[i])
	}
	return out
}

func csv(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func (s *Server) saveProfile(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	old := ps.Master.Get().Profile
	oldFacts := map[string]profile.Fact{}
	collect := func(fs []profile.Fact) {
		for _, f := range fs {
			oldFacts[f.ID] = f
		}
	}
	collect(old.Summary)
	collect(old.Extra)
	for _, e := range old.Experiences {
		collect(e.Bullets)
	}
	for _, p := range old.Projects {
		collect(p.Facts)
	}
	fact := func(id, text string) profile.Fact {
		f := profile.Fact{ID: id, Text: text, Source: "edit"}
		if o, ok := oldFacts[id]; ok && id != "" {
			f.Original, f.Source, f.NoEvid = o.Original, o.Source, o.NoEvid
			if o.Text != text {
				f.Source = "edit"
			}
		}
		return f
	}
	var p profile.Profile
	ids, texts := formList(r, "h_id"), formList(r, "h_text")
	for i := range texts {
		if t := at(texts, i); t != "" {
			p.Headlines = append(p.Headlines, profile.Headline{ID: at(ids, i), Text: t})
		}
	}
	ids, texts = formList(r, "s_id"), formList(r, "s_text")
	for i := range texts {
		if t := at(texts, i); t != "" {
			f := fact(at(ids, i), t)
			f.NoEvid = r.FormValue("s_noev_"+at(ids, i)) == "on" && at(ids, i) != ""
			p.Summary = append(p.Summary, f)
		}
	}
	eid := formList(r, "e_id")
	for i := range eid {
		id := at(eid, i)
		key := id
		if key == "" {
			key = "new" + strconv.Itoa(i)
		}
		if r.FormValue("e_del_"+key) == "on" {
			continue
		}
		e := profile.Experience{ID: id, Title: at(formList(r, "e_title"), i), Company: at(formList(r, "e_company"), i), City: at(formList(r, "e_city"), i),
			Country: at(formList(r, "e_country"), i), Start: at(formList(r, "e_start"), i), End: at(formList(r, "e_end"), i), Type: at(formList(r, "e_type"), i),
			Hidden: r.FormValue("e_hidden_"+key) == "on"}
		if e.Title == "" && e.Company == "" {
			continue
		}
		bids, btx := formList(r, "b_"+key+"_id"), formList(r, "b_"+key+"_text")
		for k := range btx {
			if t := at(btx, k); t != "" {
				e.Bullets = append(e.Bullets, fact(at(bids, k), t))
			}
		}
		p.Experiences = append(p.Experiences, e)
	}
	pidl := formList(r, "p_id")
	for i := range pidl {
		id := at(pidl, i)
		key := id
		if key == "" {
			key = "new" + strconv.Itoa(i)
		}
		if r.FormValue("p_del_"+key) == "on" {
			continue
		}
		pr := profile.Project{ID: id, Name: at(formList(r, "p_name"), i), URL: at(formList(r, "p_url"), i), Description: at(formList(r, "p_desc"), i),
			Stack: csv(at(formList(r, "p_stack"), i)), Role: at(formList(r, "p_role"), i), Status: at(formList(r, "p_status"), i), Kind: at(formList(r, "p_kind"), i)}
		if pr.Name == "" {
			continue
		}
		fids, ftx := formList(r, "pf_"+key+"_id"), formList(r, "pf_"+key+"_text")
		for k := range ftx {
			if t := at(ftx, k); t != "" {
				pr.Facts = append(pr.Facts, fact(at(fids, k), t))
			}
		}
		p.Projects = append(p.Projects, pr)
	}
	for _, line := range strings.Split(r.FormValue("skills"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := splitPipe(line, 3)
		p.Skills = append(p.Skills, profile.Skill{Name: f[0], Category: f[1], Evidence: csv(f[2])})
	}
	for _, line := range strings.Split(r.FormValue("education"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := splitPipe(line, 5)
		st := f[4]
		if st == "" {
			st = "completed"
		}
		p.Education = append(p.Education, profile.Education{Degree: f[0], Institution: f[1], City: f[2], Year: f[3], Status: st})
	}
	for _, line := range strings.Split(r.FormValue("certs"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := splitPipe(line, 4)
		p.Certifications = append(p.Certifications, profile.Certification{Name: f[0], Issuer: f[1], Date: f[2], Expires: f[3]})
	}
	for _, line := range strings.Split(r.FormValue("languages"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := splitPipe(line, 2)
		p.Languages = append(p.Languages, profile.Language{Name: f[0], Level: strings.ToUpper(f[1])})
	}
	ids, texts = formList(r, "x_id"), formList(r, "x_text")
	for i := range texts {
		if t := at(texts, i); t != "" {
			p.Extra = append(p.Extra, fact(at(ids, i), t))
		}
	}
	// keep education/cert IDs stable when unchanged
	for i := range p.Education {
		for _, o := range old.Education {
			if o.Degree == p.Education[i].Degree && o.Institution == p.Education[i].Institution {
				p.Education[i].ID = o.ID
			}
		}
	}
	p.Normalize()
	if err := ps.Master.Update(func(d *store.MasterDoc) error { d.Profile = p; d.UpdatedAt = time.Now(); return nil }); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/profile", err))
		return
	}
	ps.SaveVersion("edição manual")
	s.A.Rescore(ps)
	redirect(w, r, withMsg("/p/"+pid+"/profile", "Perfil guardado (versão anterior arquivada)."))
}

func (s *Server) saveProfileJSON(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	var p profile.Profile
	if err := json.Unmarshal([]byte(r.FormValue("json")), &p); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/profile", fmt.Errorf("JSON inválido: %w", err)))
		return
	}
	p.Normalize()
	_ = ps.Master.Update(func(d *store.MasterDoc) error { d.Profile = p; d.UpdatedAt = time.Now(); return nil })
	ps.SaveVersion("edição JSON")
	redirect(w, r, withMsg("/p/"+pid+"/profile", "Perfil guardado."))
}

func (s *Server) confirmProfile(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	if len(ps.Master.Get().Profile.Experiences) == 0 {
		redirect(w, r, withErr("/p/"+pid+"/profile", errors.New("o perfil ainda não tem experiências")))
		return
	}
	if err := s.A.Confirm(pid); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/profile", err))
		return
	}
	per, _ := s.A.Personal(pid)
	if per.Name == "" {
		redirect(w, r, withMsg("/p/"+pid+"/me", "Perfil ativo! Complete os contactos dedicados (só ficam no cofre)."))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/prefs", "Perfil ativo! Revise as preferências de procura e depois clique em “Procurar agora”."))
}

func (s *Server) restoreVersion(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	v := filepath.Base(r.FormValue("v"))
	b, err := os.ReadFile(ps.Path("versions", v+".json"))
	if err != nil {
		redirect(w, r, withErr("/p/"+pid+"/profile", err))
		return
	}
	var doc store.MasterDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/profile", err))
		return
	}
	ps.SaveVersion("antes de restaurar " + v)
	_ = ps.Master.Update(func(d *store.MasterDoc) error { d.Profile = doc.Profile; d.UpdatedAt = time.Now(); return nil })
	redirect(w, r, withMsg("/p/"+pid+"/profile", "Versão "+v+" restaurada."))
}

func (s *Server) diffPage(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	s.render(w, r, "diff", page{"Items": s.A.PendingDiff(ps)})
}

func (s *Server) applyDiff(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	keys := map[string]bool{}
	for _, k := range r.Form["k"] {
		keys[k] = true
	}
	if err := s.A.ApplyDiff(ps, keys); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/profile/diff", err))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/profile", fmt.Sprintf("%d alterações aplicadas.", len(keys))))
}

func (s *Server) photo(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	if r.FormValue("remove") == "on" {
		_ = os.Remove(ps.Path("photo.jpg"))
		_ = os.Remove(ps.Path("photo.png"))
		redirect(w, r, withMsg(back(r, "/p/"+pid+"/me"), "Foto removida."))
		return
	}
	f, fh, err := r.FormFile("photo")
	if err != nil {
		redirect(w, r, withErr(back(r, "/p/"+pid+"/me"), err))
		return
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 6<<20))
	ext := ".jpg"
	if strings.HasSuffix(strings.ToLower(fh.Filename), ".png") || http.DetectContentType(b) == "image/png" {
		ext = ".png"
	}
	_ = os.Remove(ps.Path("photo.jpg"))
	_ = os.Remove(ps.Path("photo.png"))
	_ = os.WriteFile(ps.Path("photo"+ext), b, 0o600)
	redirect(w, r, withMsg(back(r, "/p/"+pid+"/me"), "Foto guardada localmente."))
}

func (s *Server) photoGet(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	p := s.A.PhotoPath(ps)
	if p == "" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, p)
}

func (s *Server) setPIN(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	pin := r.FormValue("pin")
	if pin != r.FormValue("pin2") {
		redirect(w, r, withErr("/p/"+pid+"/me", errors.New("os PINs não coincidem")))
		return
	}
	if pin != "" && len(pin) < 4 {
		redirect(w, r, withErr("/p/"+pid+"/me", errors.New("use pelo menos 4 caracteres")))
		return
	}
	if err := s.A.SetPIN(pid, pin); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/me", err))
		return
	}
	msg := "PIN definido: o cofre deste perfil passa a pedir o PIN em cada arranque."
	if pin == "" {
		msg = "PIN removido."
	}
	redirect(w, r, withMsg("/p/"+pid+"/me", msg))
}

// sortedGroups helper for templates.
func sortedGroups(cfg store.ProfileConfig) []store.Group {
	gs := append([]store.Group(nil), cfg.Groups...)
	sort.SliceStable(gs, func(i, j int) bool { return cfg.GroupRank(gs[i].Key) < cfg.GroupRank(gs[j].Key) })
	return gs
}
