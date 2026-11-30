package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"veritas/internal/agents"
	"veritas/internal/app"
	"veritas/internal/store"
	"veritas/internal/tasks"
)

var companyTypes = []string{"startup", "scaleup", "enterprise", "consultancy", "agency", "public"}
var jobTypes = []string{"permanent", "contract", "temporary", "part_time", "gig"}
var jobTypeLabels = map[string]string{"permanent": "Permanente", "contract": "Contrato / freelance", "temporary": "Temporário", "part_time": "Part-time", "gig": "Trabalhos pontuais (gigs)"}
var regions = []string{"eu", "us", "gulf", "latam", "africa", "asia", "other"}
var regionLabels = map[string]string{"eu": "Europa", "us": "EUA/Canadá", "gulf": "Golfo", "latam": "América Latina", "africa": "África", "asia": "Ásia", "other": "Remoto/outros"}
var rejectReasons = []string{"salário", "stack errado", "senioridade", "localização", "idioma", "visto", "tipo de empresa", "consultoria", "não me interessa", "duplicada"}

func (s *Server) prefs(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	cfg := ps.Config.Get()
	var ccs []string
	seen := map[string]bool{}
	for _, g := range sortedGroups(cfg) {
		for _, c := range g.Countries {
			if c != "*" && !seen[c] {
				seen[c] = true
				ccs = append(ccs, c)
			}
		}
	}
	for c := range cfg.WorkAuth {
		if !seen[c] {
			ccs = append(ccs, c)
		}
	}
	s.render(w, r, "prefs", page{"C": cfg, "Groups": sortedGroups(cfg), "CompanyTypes": companyTypes, "JobTypes": jobTypes, "JobTypeLabels": jobTypeLabels,
		"Regions": regions, "RegionLabels": regionLabels, "CCs": ccs, "Agents": store.AgentNames, "AgentLabels": store.AgentLabels,
		"Providers": s.A.Root.Global.Get().Providers, "HasAdzuna": s.A.Secrets.Has("adzuna_app_id"), "HasJooble": s.A.Secrets.Has("jooble_key"),
		"Templates": []string{"minimal", "sidebar", "impact"}, "Prof": ps.Master.Get().Profile})
}

func fnum(r *http.Request, k string, def float64) float64 {
	v, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(r.FormValue(k)), ",", "."), 64)
	if err != nil {
		return def
	}
	return v
}

func inum(r *http.Request, k string, def int) int {
	v, err := strconv.Atoi(strings.TrimSpace(r.FormValue(k)))
	if err != nil {
		return def
	}
	return v
}

func linesOf(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, ",", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *Server) savePrefs(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = r.ParseForm()
	err := ps.Config.Update(func(c *store.ProfileConfig) error {
		c.Keywords = nil
		for _, l := range strings.Split(r.FormValue("keywords"), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				c.Keywords = append(c.Keywords, l)
			}
		}
		c.PerGroup = inum(r, "per_group", c.PerGroup)
		c.MinScore = inum(r, "min_score", c.MinScore)
		c.AnalyzePerRun = inum(r, "analyze_per_run", c.AnalyzePerRun)
		for i := range c.Groups {
			g := &c.Groups[i]
			g.Enabled = r.FormValue("g_en_"+g.Key) == "on"
			if v := r.FormValue("g_cc_" + g.Key); v != "" && g.Key != "global" {
				var ccs []string
				for _, x := range csv(v) {
					ccs = append(ccs, strings.ToUpper(x))
				}
				g.Countries = ccs
			}
			if v := strings.TrimSpace(r.FormValue("g_name_" + g.Key)); v != "" {
				g.Name = v
			}
			c.MinSalaryEUR[g.Key] = fnum(r, "ms_"+g.Key, 0)
		}
		if ord := csv(r.FormValue("country_order")); len(ord) > 0 {
			c.CountryOrder = ord
		}
		c.Weights = store.Weights{Stack: fnum(r, "w_stack", 35), Salary: fnum(r, "w_salary", 20), Remote: fnum(r, "w_remote", 20), Country: fnum(r, "w_country", 15), Company: fnum(r, "w_company", 10)}
		for _, k := range []string{"remote", "hybrid", "onsite"} {
			c.RemotePref[k] = fnum(r, "rp_"+k, c.RemotePref[k])
		}
		for _, t := range companyTypes {
			c.CompanyPrefs[t] = inum(r, "cp_"+t, 0)
		}
		c.MinHourlyEUR = fnum(r, "min_hourly", 0)
		for _, t := range jobTypes {
			c.JobTypes[t] = r.FormValue("jt_"+t) == "on"
		}
		c.HolidayMode = r.FormValue("holiday") == "on"
		for k, v := range r.Form {
			if strings.HasPrefix(k, "wa_") && len(v) > 0 {
				cc := strings.TrimPrefix(k, "wa_")
				if v[0] == "unknown" {
					delete(c.WorkAuth, cc)
				} else {
					c.WorkAuth[cc] = v[0]
				}
			}
		}
		if cc := strings.ToUpper(strings.TrimSpace(r.FormValue("wa_new_cc"))); len(cc) == 2 {
			c.WorkAuth[cc] = r.FormValue("wa_new")
		}
		src := &c.Sources
		src.Remotive, src.Arbeitnow, src.RemoteOK, src.Himalayas, src.WWR = r.FormValue("src_remotive") == "on", r.FormValue("src_arbeitnow") == "on", r.FormValue("src_remoteok") == "on", r.FormValue("src_himalayas") == "on", r.FormValue("src_wwr") == "on"
		src.Adzuna, src.Jooble, src.Gupy = r.FormValue("src_adzuna") == "on", r.FormValue("src_jooble") == "on", r.FormValue("src_gupy") == "on"
		src.Greenhouse, src.Lever, src.Ashby, src.Recruitee = linesOf(r.FormValue("greenhouse")), linesOf(r.FormValue("lever")), linesOf(r.FormValue("ashby")), linesOf(r.FormValue("recruitee"))
		src.RSS = nil
		for _, l := range strings.Split(r.FormValue("rss"), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				src.RSS = append(src.RSS, l)
			}
		}
		src.GmailAlerts = r.FormValue("gmail_alerts") == "on"
		if v := strings.TrimSpace(r.FormValue("gmail_label")); v != "" {
			src.GmailLabel = v
		}
		g := &c.Gen
		g.Mode, g.Template, g.ToneCV = r.FormValue("gen_mode"), r.FormValue("gen_template"), r.FormValue("gen_tone")
		g.LetterTone, g.LetterLength, g.LetterPolicy = r.FormValue("gen_letter_tone"), r.FormValue("gen_letter_length"), r.FormValue("gen_letter_policy")
		g.Pages = inum(r, "gen_pages", 2)
		g.NeverSidebarUS = r.FormValue("never_sidebar_us") == "on"
		for _, rg := range regions {
			g.ShowAge[rg] = r.FormValue("age_"+rg) == "on"
			g.ShowPhoto[rg] = r.FormValue("photo_"+rg) == "on"
		}
		for _, a := range store.AgentNames {
			c.AgentRoutes[a] = r.FormValue("ar_" + a)
		}
		c.RetentionDays = inum(r, "retention_days", 30)
		c.FollowUpDays = inum(r, "follow_up_days", 7)
		c.MaxEmailsDay = inum(r, "max_emails_day", 15)
		c.ApplyDefaults()
		return nil
	})
	if err != nil {
		redirect(w, r, withErr("/p/"+pid+"/prefs", err))
		return
	}
	s.A.Rescore(ps)
	redirect(w, r, withMsg(back(r, "/p/"+pid+"/prefs"), "Preferências guardadas e pontuações recalculadas."))
}

func (s *Server) quickPref(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	if ct := r.FormValue("company"); ct != "" {
		_ = ps.Config.Update(func(c *store.ProfileConfig) error { c.CompanyPrefs[ct] = inum(r, "val", -1); return nil })
		_ = ps.Jobs.Update(func(d *store.JobsDoc) error { delete(d.RejectStats, "company:"+ct); return nil })
	}
	if r.FormValue("dismiss") != "" {
		_ = ps.Jobs.Update(func(d *store.JobsDoc) error { delete(d.RejectStats, r.FormValue("dismiss")); return nil })
	}
	s.A.Rescore(ps)
	redirect(w, r, withMsg(back(r, "/p/"+pid+"/jobs"), "Ajuste aplicado."))
}

type jobCard struct {
	*store.Job
	IsNew bool
	App   *store.Application
}

func (s *Server) jobs(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	cfg := ps.Config.Get()
	jd := ps.Jobs.Get()
	groups := sortedGroups(cfg)
	cur := r.URL.Query().Get("g")
	view := r.URL.Query().Get("view")
	if view == "" {
		view = "new"
	}
	if cur == "" {
		for _, g := range groups {
			if g.Enabled {
				cur = g.Key
				break
			}
		}
	}
	showAll := r.URL.Query().Get("all") == "1"
	counts := map[string]int{}
	unanalyzed := 0
	var list []jobCard
	appByJob := map[string]*store.Application{}
	for _, a := range ps.Apps.Get().Apps {
		appByJob[a.JobID] = a
	}
	for _, j := range jd.Jobs {
		visible := j.Status == store.JobNew && !j.Filtered
		if visible && (j.Score == nil || j.Score.Total >= float64(cfg.MinScore)) {
			counts[j.Group]++
		}
		if j.Group != cur && cur != "*" {
			continue
		}
		match := false
		switch view {
		case "new":
			match = visible
		case "saved":
			match = j.Status == store.JobSaved
		case "approved":
			match = j.Status == store.JobApproved || j.Status == store.JobApplied
		case "rejected":
			match = j.Status == store.JobRejected
		case "filtered":
			match = j.Filtered && j.Status == store.JobNew
		case "all":
			match = true
		}
		if !match {
			continue
		}
		if view == "new" && j.Analysis == nil {
			unanalyzed++
		}
		list = append(list, jobCard{Job: j, IsNew: j.FetchedAt.After(jd.LastVisit), App: appByJob[j.ID]})
	}
	score := func(j *store.Job) float64 {
		if j.Score != nil {
			return j.Score.Total + 1000
		}
		return j.PreScore
	}
	sort.Slice(list, func(i, k int) bool { return score(list[i].Job) > score(list[k].Job) })
	hidden := 0
	if view == "new" && !showAll {
		var keep []jobCard
		for _, c := range list {
			if c.Score != nil && c.Score.Total < float64(cfg.MinScore) {
				hidden++
				continue
			}
			if c.Analysis == nil {
				hidden++
				continue
			}
			if len(keep) >= cfg.PerGroup {
				hidden++
				continue
			}
			keep = append(keep, c)
		}
		list = keep
	}
	// learning suggestions
	var sugg []string
	for k, v := range jd.RejectStats {
		if strings.HasPrefix(k, "company:") && v >= 5 && cfg.CompanyPrefs[strings.TrimPrefix(k, "company:")] != -1 {
			sugg = append(sugg, strings.TrimPrefix(k, "company:"))
		}
	}
	sort.Strings(sugg)
	if view == "new" {
		_ = ps.Jobs.Update(func(d *store.JobsDoc) error { d.LastVisit = time.Now(); return nil })
	}
	running, isRunning := s.A.Tasks.Running(pid, "Procurar vagas")
	s.render(w, r, "jobs", page{"Groups": groups, "Cur": cur, "View": view, "List": list, "Counts": counts, "Cfg": cfg, "Hidden": hidden, "ShowAll": showAll,
		"Unanalyzed": unanalyzed, "LastRun": jd.LastRun, "RunLog": jd.LastRunLog, "Reasons": rejectReasons, "Sugg": sugg, "Stats": jd.RejectStats,
		"Running": running, "IsRunning": isRunning, "GroupName": cfg.GroupName(cur)})
}

func (s *Server) discover(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	// Collectors use a 6-hour cache, so "analisar mais" re-runs cheaply and
	// spends the LLM budget on the next best unanalysed jobs.
	s.task(w, r, pid, "Procurar vagas", "/p/"+pid+"/jobs", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.RunDiscovery(ctx, pid, rep)
	})
}

func (s *Server) addJobForm(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.profile(w, r); !ok {
		return
	}
	s.render(w, r, "addjob", page{"Kind": r.URL.Query().Get("kind")})
}

func (s *Server) addJob(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	id, err := s.A.AddManualJob(ctx, pid, strings.TrimSpace(r.FormValue("url")), strings.TrimSpace(r.FormValue("title")), strings.TrimSpace(r.FormValue("company")),
		strings.TrimSpace(r.FormValue("location")), r.FormValue("text"), r.FormValue("kind"))
	if err != nil && id == "" {
		redirect(w, r, withErr("/p/"+pid+"/jobs/add", err))
		return
	}
	if err != nil {
		redirect(w, r, withErr("/p/"+pid+"/jobs/"+id, err))
		return
	}
	redirect(w, r, "/p/"+pid+"/jobs/"+id)
}

func (s *Server) jobDetail(w http.ResponseWriter, r *http.Request) {
	ps, _, ok := s.profile(w, r)
	if !ok {
		return
	}
	j, found := app.Job(ps, r.PathValue("jid"))
	if !found {
		http.NotFound(w, r)
		return
	}
	a, _ := app.AppForJob(ps, j.ID)
	s.render(w, r, "job", page{"J": j, "App": a, "Reasons": rejectReasons, "Cfg": ps.Config.Get(), "Biz": ps.Business.Get().Enabled})
}

func (s *Server) jobStatus(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	jid := r.PathValue("jid")
	st := r.FormValue("status")
	if err := s.A.SetJobStatus(ps, jid, st, r.FormValue("reason")); err != nil {
		redirect(w, r, withErr(back(r, "/p/"+pid+"/jobs"), err))
		return
	}
	if st == store.JobApproved {
		redirect(w, r, "/p/"+pid+"/jobs/"+jid+"/generate")
		return
	}
	redirect(w, r, back(r, "/p/"+pid+"/jobs"))
}

func (s *Server) jobAnalyze(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	jid := r.PathValue("jid")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	if err := s.A.AnalyzeOne(ctx, pid, jid); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/jobs/"+jid, err))
		return
	}
	redirect(w, r, withMsg("/p/"+pid+"/jobs/"+jid, "Vaga analisada."))
}

func (s *Server) jobToLead(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	id, err := s.A.LeadFromJob(ps, r.PathValue("jid"))
	if err != nil {
		redirect(w, r, withErr(back(r, "/p/"+pid+"/jobs"), err))
		return
	}
	_ = ps.Business.Update(func(d *store.BusinessDoc) error { d.Enabled = true; return nil })
	redirect(w, r, "/p/"+pid+"/biz/leads/"+id)
}

// ---------- generation ----------

func (s *Server) generateForm(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	j, found := app.Job(ps, r.PathValue("jid"))
	if !found {
		http.NotFound(w, r)
		return
	}
	cfg := ps.Config.Get()
	g := agents.Decide(cfg, j)
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = cfg.Gen.Mode
	}
	if mode == "auto" && r.URL.Query().Get("edit") != "1" {
		g.Mode = "auto"
		s.startGenerate(w, r, pid, j, g)
		return
	}
	prof := ps.Master.Get().Profile
	s.render(w, r, "generate", page{"J": j, "G": g, "Mode": mode, "Prof": prof, "Templates": []string{"minimal", "sidebar", "impact"}, "Photo": s.A.PhotoPath(ps) != ""})
}

func (s *Server) generate(w http.ResponseWriter, r *http.Request) {
	ps, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	j, found := app.Job(ps, r.PathValue("jid"))
	if !found {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	g := agents.Decide(ps.Config.Get(), j)
	g.Mode = r.FormValue("mode")
	g.Template = pick(r.FormValue("template"), g.Template)
	g.Variant = pick(r.FormValue("variant"), g.Variant)
	g.ToneCV = pick(r.FormValue("tone"), g.ToneCV)
	g.Pages = inum(r, "pages", g.Pages)
	g.WithLetter = r.FormValue("with_letter") == "on"
	g.LetterTone = pick(r.FormValue("letter_tone"), g.LetterTone)
	g.LetterLength = pick(r.FormValue("letter_length"), g.LetterLength)
	g.Format = pick(r.FormValue("format"), g.Format)
	g.Channel = pick(r.FormValue("channel"), g.Channel)
	g.ShowAge = r.FormValue("show_age") == "on"
	g.ShowPhoto = r.FormValue("show_photo") == "on"
	g.Emphasis = r.Form["emphasis"]
	if s.A.HasLLM() == false {
		redirect(w, r, withErr("/settings", errors.New("configure um fornecedor de IA")))
		return
	}
	s.startGenerate(w, r, pid, j, g)
}

func (s *Server) startGenerate(w http.ResponseWriter, r *http.Request, pid string, j *store.Job, g store.GenConfig) {
	ps, _ := s.A.Root.Profile(pid)
	if j.Status == store.JobNew || j.Status == store.JobSaved {
		_ = s.A.SetJobStatus(ps, j.ID, store.JobApproved, "")
	}
	s.task(w, r, pid, fmt.Sprintf("Gerar CV: %s", j.Title), "/p/"+pid+"/apps", func(ctx context.Context, rep tasks.Reporter) error {
		return s.A.Generate(ctx, pid, j.ID, g, rep)
	})
}

func pick(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
