// Package app wires storage, vault, LLMs, collectors and agents together.
// The web layer only calls methods defined here.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"veritas/internal/agents"
	"veritas/internal/collect"
	"veritas/internal/gmail"
	"veritas/internal/llm"
	"veritas/internal/profile"
	"veritas/internal/rules"
	"veritas/internal/store"
	"veritas/internal/tasks"
	"veritas/internal/textx"
	"veritas/internal/vault"
)

// App is the application core.
type App struct {
	Root    *store.Root
	Secrets *vault.Secrets
	LLM     *llm.Router
	Fetch   *collect.Fetcher
	Tasks   *tasks.Manager
	BaseURL string

	mu   sync.Mutex
	pins map[string]string
}

// New opens the data directory.
func New(dataDir, baseURL string) (*App, error) {
	root, err := store.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	sec, err := vault.OpenSecrets(dataDir)
	if err != nil {
		return nil, err
	}
	rules.SetOverrideDir(filepath.Join(dataDir, "rules", "fiscal"))
	a := &App{Root: root, Secrets: sec, Fetch: collect.NewFetcher(filepath.Join(dataDir, "cache")), Tasks: tasks.New(), BaseURL: baseURL, pins: map[string]string{}}
	a.LLM = llm.NewRouter(root.Global.Get, func(k string) string { return sec.Get("llm_" + k) })
	return a, nil
}

// Client returns an LLM client bound to a profile's routes.
func (a *App) Client(ps *store.ProfileStore) llm.Client {
	return llm.Bound{R: a.LLM, Routes: ps.Config.Get().AgentRoutes}
}

// HasLLM reports whether any provider is usable.
func (a *App) HasLLM() bool { return a.LLM.Override != nil || len(a.LLM.Usable()) > 0 }

// ---------- vault ----------

// Locked reports whether the profile's vault needs a PIN.
func (a *App) Locked(pid string) bool {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return false
	}
	if !vault.HasPIN(ps.Dir, "vault") {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pins[pid] == ""
}

// Unlock opens a PIN-protected vault for this session.
func (a *App) Unlock(pid, pin string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	if _, err := vault.Open(ps.Dir, "vault", pin); err != nil {
		return err
	}
	a.mu.Lock()
	a.pins[pid] = pin
	a.mu.Unlock()
	return nil
}

// Lock forgets the PIN.
func (a *App) Lock(pid string) {
	a.mu.Lock()
	delete(a.pins, pid)
	a.mu.Unlock()
}

func (a *App) box(pid string) (*vault.Box, error) {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	pin := a.pins[pid]
	a.mu.Unlock()
	return vault.Open(ps.Dir, "vault", pin)
}

// Personal loads personal data.
func (a *App) Personal(pid string) (vault.Personal, error) {
	var p vault.Personal
	b, err := a.box(pid)
	if err != nil {
		return p, err
	}
	err = b.Load(&p)
	return p, err
}

// SavePersonal stores personal data.
func (a *App) SavePersonal(pid string, fn func(*vault.Personal)) error {
	b, err := a.box(pid)
	if err != nil {
		return err
	}
	var p vault.Personal
	if err := b.Load(&p); err != nil {
		return err
	}
	fn(&p)
	return b.Save(p)
}

// SetPIN sets or removes the PIN.
func (a *App) SetPIN(pid, pin string) error {
	b, err := a.box(pid)
	if err != nil {
		return err
	}
	if err := b.SetPIN(pin); err != nil {
		return err
	}
	a.mu.Lock()
	if pin == "" {
		delete(a.pins, pid)
	} else {
		a.pins[pid] = pin
	}
	a.mu.Unlock()
	return a.Root.UpdateMeta(pid, func(m *store.ProfileMeta) { m.PinProtected = pin != "" })
}

// PhotoPath returns the profile photo path if present.
func (a *App) PhotoPath(ps *store.ProfileStore) string {
	for _, n := range []string{"photo.jpg", "photo.png"} {
		if _, err := os.Stat(ps.Path(n)); err == nil {
			return ps.Path(n)
		}
	}
	return ""
}

// ---------- Gmail ----------

// GmailApp returns the OAuth app if configured.
func (a *App) GmailApp() (gmail.App, bool) {
	g := gmail.App{ClientID: a.Secrets.Get("google_client_id"), ClientSecret: a.Secrets.Get("google_client_secret")}
	return g, g.ClientID != "" && g.ClientSecret != ""
}

// Gmail returns a client for the profile's connected account.
func (a *App) Gmail(pid string) (*gmail.Client, error) {
	app, ok := a.GmailApp()
	if !ok {
		return nil, errors.New("configure o cliente OAuth do Google em Configurações → Email")
	}
	per, err := a.Personal(pid)
	if err != nil {
		return nil, err
	}
	if per.GmailToken == "" {
		return nil, errors.New("Gmail não ligado para este perfil (Perfil → Email)")
	}
	var tok gmail.Token
	if err := json.Unmarshal([]byte(per.GmailToken), &tok); err != nil {
		return nil, err
	}
	return &gmail.Client{App: app, Tok: tok, OnToken: func(t gmail.Token) {
		b, _ := json.Marshal(t)
		_ = a.SavePersonal(pid, func(p *vault.Personal) { p.GmailToken = string(b) })
	}}, nil
}

// ---------- onboarding ----------

// Upload is an uploaded file.
type Upload struct {
	Name string
	Data []byte
}

// IngestCV converts files/text, redacts, extracts the profile and prepares the interview.
func (a *App) IngestCV(ctx context.Context, pid string, files []Upload, pasted string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	per, err := a.Personal(pid)
	if err != nil {
		return err
	}
	var parts []string
	for _, f := range files {
		r.Logf("A ler %s…", f.Name)
		t, err := textx.FromFile(f.Name, f.Data)
		if err != nil {
			r.Logf("⚠️ %s: %v", f.Name, err)
			continue
		}
		parts = append(parts, "=== "+f.Name+" ===\n"+t)
	}
	if strings.TrimSpace(pasted) != "" {
		parts = append(parts, "=== texto colado ===\n"+pasted)
	}
	if len(parts) == 0 {
		return errors.New("nenhum conteúdo legível")
	}
	raw := strings.Join(parts, "\n\n")
	lits := []string{per.Name, per.Email, per.Phone, per.LinkedIn, per.GitHub}
	for _, w := range strings.Fields(per.Name) {
		if len(w) > 3 {
			lits = append(lits, w)
		}
	}
	red := textx.Redact(raw, lits...)
	r.Logf("Dados de contacto removidos antes de enviar à IA.")
	_ = os.WriteFile(ps.Path("sources", time.Now().Format("20060102-150405")+"-redacted.txt"), []byte(red), 0o600)
	r.Logf("A extrair o perfil (pode demorar 1–2 minutos)…")
	nu, lang, err := agents.Extract(ctx, a.Client(ps), textx.Truncate(red, 60000))
	if err != nil {
		return err
	}
	r.Logf("Perfil extraído: %d experiências, %d projetos, %d competências (idioma de origem: %s).", len(nu.Experiences), len(nu.Projects), len(nu.Skills), lang)
	for _, l := range agents.AutoFlag(&nu) {
		r.Logf("⚠️ %s", l)
	}
	doc := ps.Master.Get()
	if doc.Confirmed && len(doc.Profile.Experiences) > 0 {
		diff := agents.Diff(doc.Profile, nu)
		b, _ := json.MarshalIndent(diff, "", "  ")
		_ = os.WriteFile(ps.Path("pending-diff.json"), b, 0o600)
		r.Logf("Perfil já existente: %d alterações propostas para rever.", len(diff))
		r.SetRedirect("/p/" + pid + "/profile/diff")
		return nil
	}
	if err := ps.Master.Update(func(d *store.MasterDoc) error {
		d.Profile = nu
		d.SourceLang = lang
		d.UpdatedAt = time.Now()
		return nil
	}); err != nil {
		return err
	}
	ps.SaveVersion("extração inicial")
	r.Logf("A preparar a entrevista para reforçar o perfil…")
	qs, _ := agents.InterviewQuestions(ctx, a.Client(ps), nu)
	_ = ps.Interview.Update(func(d *store.InterviewDoc) error { d.Questions = qs; return nil })
	r.Logf("%d perguntas preparadas.", len(qs))
	r.SetRedirect("/p/" + pid + "/onboarding/interview")
	return nil
}

// PendingDiff reads the pending diff.
func (a *App) PendingDiff(ps *store.ProfileStore) []agents.DiffItem {
	var d []agents.DiffItem
	b, err := os.ReadFile(ps.Path("pending-diff.json"))
	if err == nil {
		_ = json.Unmarshal(b, &d)
	}
	return d
}

// ApplyDiff applies selected keys.
func (a *App) ApplyDiff(ps *store.ProfileStore, keys map[string]bool) error {
	var sel []agents.DiffItem
	for _, it := range a.PendingDiff(ps) {
		if keys[it.Key] {
			sel = append(sel, it)
		}
	}
	err := ps.Master.Update(func(d *store.MasterDoc) error {
		agents.ApplyDiff(&d.Profile, sel)
		agents.AutoFlag(&d.Profile)
		d.UpdatedAt = time.Now()
		return nil
	})
	if err == nil {
		ps.SaveVersion(fmt.Sprintf("atualização via novo CV (%d alterações)", len(sel)))
		_ = os.Remove(ps.Path("pending-diff.json"))
	}
	return err
}

// MoreQuestions asks the interviewer again (e.g. after edits).
func (a *App) MoreQuestions(ctx context.Context, pid string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	qs, err := agents.InterviewQuestions(ctx, a.Client(ps), ps.Master.Get().Profile)
	if err != nil {
		return err
	}
	_ = ps.Interview.Update(func(d *store.InterviewDoc) error {
		known := map[string]bool{}
		for _, q := range d.Questions {
			known[q.Question] = true
		}
		for _, q := range qs {
			if !known[q.Question] {
				d.Questions = append(d.Questions, q)
			}
		}
		return nil
	})
	r.Logf("%d perguntas.", len(qs))
	return nil
}

// ApplyInterview converts answers into profile updates.
func (a *App) ApplyInterview(ctx context.Context, pid string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	qs := ps.Interview.Get().Questions
	doc := ps.Master.Get()
	r.Logf("A integrar as respostas no perfil…")
	log, err := agents.ApplyAnswers(ctx, a.Client(ps), &doc.Profile, qs)
	if err != nil {
		return err
	}
	for _, l := range log {
		r.Logf("✓ %s", l)
	}
	if err := ps.Master.Update(func(d *store.MasterDoc) error { d.Profile = doc.Profile; d.UpdatedAt = time.Now(); return nil }); err != nil {
		return err
	}
	ps.SaveVersion("respostas da entrevista")
	_ = ps.Interview.Update(func(d *store.InterviewDoc) error {
		for i := range d.Questions {
			if d.Questions[i].Status == "answered" {
				d.Questions[i].Status = "applied"
			}
		}
		return nil
	})
	return nil
}

// Confirm activates the profile.
func (a *App) Confirm(pid string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	doc := ps.Master.Get()
	if err := ps.Master.Update(func(d *store.MasterDoc) error { d.Confirmed = true; d.Profile.Normalize(); return nil }); err != nil {
		return err
	}
	ps.SaveVersion("perfil confirmado")
	head := ""
	if len(doc.Profile.Headlines) > 0 {
		head = doc.Profile.Headlines[0].Text
	}
	_ = ps.Config.Update(func(c *store.ProfileConfig) error {
		if len(c.Keywords) == 0 {
			c.Keywords = DefaultKeywords(doc.Profile)
		}
		return nil
	})
	return a.Root.UpdateMeta(pid, func(m *store.ProfileMeta) { m.Active = true; m.Headline = head })
}

// DefaultKeywords derives search keywords from the profile.
func DefaultKeywords(p profile.Profile) []string {
	var kw []string
	seen := map[string]bool{}
	add := func(s string) {
		k := strings.ToLower(strings.TrimSpace(s))
		if k != "" && !seen[k] {
			seen[k] = true
			kw = append(kw, s)
		}
	}
	for _, h := range p.Headlines {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(h.Text, "Senior "), "Lead "))
		add(t)
	}
	for _, e := range p.Experiences {
		if len(kw) >= 3 {
			break
		}
		add(e.Title)
	}
	n := 0
	for _, s := range p.Skills {
		if n >= 5 {
			break
		}
		if len(s.Evidence) > 0 {
			add(s.Name)
			n++
		}
	}
	return kw
}

// ---------- discovery ----------

// RunDiscovery collects, filters, analyses and scores jobs.
func (a *App) RunDiscovery(ctx context.Context, pid string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	cfg := ps.Config.Get()
	prof := ps.Master.Get().Profile
	if len(cfg.Keywords) == 0 {
		cfg.Keywords = DefaultKeywords(prof)
	}
	var countries []string
	for _, g := range cfg.Groups {
		if !g.Enabled {
			continue
		}
		for _, c := range g.Countries {
			if c != "*" {
				countries = append(countries, c)
			}
		}
	}
	q := collect.Query{Keywords: cfg.Keywords, Countries: countries, Secrets: a.Secrets.Get}
	r.Logf("Palavras-chave: %s", strings.Join(cfg.Keywords, ", "))
	var all []*store.Job
	var runLog []string
	run := func(name string, fn func() ([]*store.Job, error)) {
		if ctx.Err() != nil {
			return
		}
		js, err := fn()
		msg := fmt.Sprintf("%s: %d vagas", name, len(js))
		if err != nil {
			msg += " (" + err.Error() + ")"
		}
		r.Logf("%s", msg)
		runLog = append(runLog, msg)
		all = append(all, js...)
	}
	s := cfg.Sources
	if s.Remotive {
		run("Remotive", func() ([]*store.Job, error) { return a.Fetch.Remotive(ctx, q) })
	}
	if s.Arbeitnow {
		run("Arbeitnow", func() ([]*store.Job, error) { return a.Fetch.Arbeitnow(ctx, q) })
	}
	if s.RemoteOK {
		run("RemoteOK", func() ([]*store.Job, error) { return a.Fetch.RemoteOK(ctx, q) })
	}
	if s.Himalayas {
		run("Himalayas", func() ([]*store.Job, error) { return a.Fetch.Himalayas(ctx, q) })
	}
	if s.WWR {
		run("We Work Remotely", func() ([]*store.Job, error) {
			return a.Fetch.RSS(ctx, "We Work Remotely", "https://weworkremotely.com/categories/remote-programming-jobs.rss", q)
		})
	}
	if s.Adzuna && a.Secrets.Has("adzuna_app_id") {
		run("Adzuna", func() ([]*store.Job, error) { return a.Fetch.Adzuna(ctx, q) })
	}
	if s.Jooble && a.Secrets.Has("jooble_key") {
		run("Jooble", func() ([]*store.Job, error) { return a.Fetch.Jooble(ctx, q) })
	}
	if s.Gupy {
		run("Gupy", func() ([]*store.Job, error) { return a.Fetch.Gupy(ctx, q) })
	}
	if len(s.Greenhouse) > 0 {
		run("Greenhouse", func() ([]*store.Job, error) { return a.Fetch.Greenhouse(ctx, s.Greenhouse, q) })
	}
	if len(s.Lever) > 0 {
		run("Lever", func() ([]*store.Job, error) { return a.Fetch.Lever(ctx, s.Lever, q) })
	}
	if len(s.Ashby) > 0 {
		run("Ashby", func() ([]*store.Job, error) { return a.Fetch.Ashby(ctx, s.Ashby, q) })
	}
	if len(s.Recruitee) > 0 {
		run("Recruitee", func() ([]*store.Job, error) { return a.Fetch.Recruitee(ctx, s.Recruitee, q) })
	}
	for _, feed := range s.RSS {
		feed := strings.TrimSpace(feed)
		if feed == "" {
			continue
		}
		run("RSS "+hostOf(feed), func() ([]*store.Job, error) { return a.Fetch.RSS(ctx, "RSS "+hostOf(feed), feed, q) })
	}
	if s.GmailAlerts {
		run("Alertas Gmail", func() ([]*store.Job, error) { return a.alertJobs(ctx, pid, ps, s.GmailLabel, r) })
	}

	// merge
	added := 0
	_ = ps.Jobs.Update(func(d *store.JobsDoc) error {
		if d.Jobs == nil {
			d.Jobs = map[string]*store.Job{}
		}
		for _, j := range all {
			if j.Title == "" {
				continue
			}
			if old, ok := d.Jobs[j.ID]; ok {
				if old.Source != j.Source && !containsStr(old.AltSources, j.Source) {
					old.AltSources = append(old.AltSources, j.Source)
				}
				continue
			}
			j.Group = cfg.GroupFor(j.Country)
			j.PreScore = agents.PreScore(j, prof, cfg.Keywords)
			if fl := agents.QuickFlags(j, prof); len(fl) > 0 {
				j.Filtered, j.FilterReasons = true, fl
			}
			j.UpdatedAt = time.Now()
			d.Jobs[j.ID] = j
			added++
		}
		return nil
	})
	r.Logf("%d vagas novas (após remover duplicados).", added)

	// analyse
	if !a.HasLLM() {
		r.Logf("⚠️ Sem IA configurada: as vagas ficam listadas só com a pontuação preliminar.")
	} else {
		a.analyzePending(ctx, ps, cfg, prof, r)
	}
	ps.RetentionSweep(cfg.RetentionDays)
	_ = ps.Jobs.Update(func(d *store.JobsDoc) error {
		d.LastRun = time.Now()
		d.LastRunLog = runLog
		return nil
	})
	r.SetRedirect("/p/" + pid + "/jobs")
	r.Logf("Concluído.")
	return nil
}

func (a *App) analyzePending(ctx context.Context, ps *store.ProfileStore, cfg store.ProfileConfig, prof profile.Profile, r tasks.Reporter) {
	doc := ps.Jobs.Get()
	byGroup := map[string][]*store.Job{}
	for _, j := range doc.Jobs {
		if j.Status == store.JobNew && j.Analysis == nil && !j.Filtered && j.PreScore >= 15 {
			byGroup[j.Group] = append(byGroup[j.Group], j)
		}
	}
	for g := range byGroup {
		sort.Slice(byGroup[g], func(i, k int) bool { return byGroup[g][i].PreScore > byGroup[g][k].PreScore })
	}
	// how many already analysed & visible per group
	have := map[string]int{}
	for _, j := range doc.Jobs {
		if j.Status == store.JobNew && j.Analysis != nil && !j.Filtered {
			have[j.Group]++
		}
	}
	var queue []*store.Job
	budget := cfg.AnalyzePerRun
	for round := 0; len(queue) < budget; round++ {
		progressed := false
		for _, g := range cfg.CountryOrder {
			list := byGroup[g]
			want := cfg.PerGroup + 3 - have[g]
			if round < len(list) && round < want && len(queue) < budget {
				queue = append(queue, list[round])
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	fs := ps.Fiscal.Get().Settings
	rates := a.Root.Global.Get().RatesToEUR
	cli := a.Client(ps)
	r.Logf("A analisar %d vagas com IA…", len(queue))
	for i, j := range queue {
		if ctx.Err() != nil {
			return
		}
		an, err := agents.AnalyzeJob(ctx, cli, j, prof)
		if err != nil {
			r.Logf("⚠️ %s: %v", j.Title, err)
			if errors.Is(err, llm.ErrNoProvider) {
				return
			}
			continue
		}
		j.Analysis = an
		agents.ScoreJob(agents.ScoreInput{Cfg: cfg, Fiscal: fs, Rates: rates, Profile: prof}, j)
		j.UpdatedAt = time.Now()
		jj := j
		_ = ps.Jobs.Update(func(d *store.JobsDoc) error { d.Jobs[jj.ID] = jj; return nil })
		r.Logf("[%d/%d] %s — %s: %.0f pontos%s", i+1, len(queue), j.Title, j.Company, j.Score.Total, filteredNote(j))
	}
}

func filteredNote(j *store.Job) string {
	if j.Filtered {
		return " (excluída: " + strings.Join(j.FilterReasons, "; ") + ")"
	}
	return ""
}

// Rescore recomputes scores after settings change (no LLM calls).
func (a *App) Rescore(ps *store.ProfileStore) {
	cfg := ps.Config.Get()
	prof := ps.Master.Get().Profile
	fs := ps.Fiscal.Get().Settings
	rates := a.Root.Global.Get().RatesToEUR
	_ = ps.Jobs.Update(func(d *store.JobsDoc) error {
		for _, j := range d.Jobs {
			if j.Analysis != nil {
				j.Filtered, j.FilterReasons = false, nil
				agents.ScoreJob(agents.ScoreInput{Cfg: cfg, Fiscal: fs, Rates: rates, Profile: prof}, j)
			} else {
				j.Group = cfg.GroupFor(j.Country)
			}
		}
		return nil
	})
}

// AnalyzeOne analyses a single job on demand.
func (a *App) AnalyzeOne(ctx context.Context, pid, jobID string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	var j *store.Job
	ps.Jobs.Read(func(d *store.JobsDoc) { j = d.Jobs[jobID] })
	if j == nil {
		return errors.New("vaga não encontrada")
	}
	jc := *j
	prof := ps.Master.Get().Profile
	an, err := agents.AnalyzeJob(ctx, a.Client(ps), &jc, prof)
	if err != nil {
		return err
	}
	jc.Analysis = an
	jc.Filtered, jc.FilterReasons = false, nil
	agents.ScoreJob(agents.ScoreInput{Cfg: ps.Config.Get(), Fiscal: ps.Fiscal.Get().Settings, Rates: a.Root.Global.Get().RatesToEUR, Profile: prof}, &jc)
	jc.UpdatedAt = time.Now()
	return ps.Jobs.Update(func(d *store.JobsDoc) error { d.Jobs[jc.ID] = &jc; return nil })
}

// AddManualJob adds a job from pasted text or a URL.
func (a *App) AddManualJob(ctx context.Context, pid, urlStr, title, company, location, text, kind string) (string, error) {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" && urlStr != "" {
		t, err := textx.FetchURL(ctx, urlStr)
		if err != nil {
			return "", fmt.Errorf("não consegui abrir o link (%v): cole o texto da vaga", err)
		}
		text = t
	}
	if strings.TrimSpace(text) == "" {
		return "", errors.New("cole o texto da vaga ou um link")
	}
	if title == "" {
		title = firstLine(text)
	}
	j := &store.Job{Kind: kind, Source: "Manual", URL: urlStr, Title: title, Company: company, Location: location, Description: textx.Truncate(text, 20000), FetchedAt: time.Now(), UpdatedAt: time.Now(), Status: store.JobNew}
	if j.Kind == "" {
		j.Kind = "job"
	}
	j.Country = collect.DetectCountry(location)
	j.Hash = collect.Hash(j.Title, j.Company+j.URL)
	j.ID = j.Hash
	cfg := ps.Config.Get()
	j.Group = cfg.GroupFor(j.Country)
	prof := ps.Master.Get().Profile
	j.PreScore = agents.PreScore(j, prof, cfg.Keywords)
	if err := ps.Jobs.Update(func(d *store.JobsDoc) error { d.Jobs[j.ID] = j; return nil }); err != nil {
		return "", err
	}
	if a.HasLLM() {
		if err := a.AnalyzeOne(ctx, pid, j.ID); err != nil {
			return j.ID, err
		}
	}
	return j.ID, nil
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if len(l) > 3 {
			return textx.Truncate(l, 90)
		}
	}
	return "Vaga"
}

func (a *App) alertJobs(ctx context.Context, pid string, ps *store.ProfileStore, label string, r tasks.Reporter) ([]*store.Job, error) {
	gc, err := a.Gmail(pid)
	if err != nil {
		return nil, err
	}
	if label == "" {
		label = "job-alerts"
	}
	msgs, err := gc.LabelMessages(ctx, label, 4, 30)
	if err != nil {
		return nil, err
	}
	seen := ps.Jobs.Get().SeenEmails
	var out []*store.Job
	cli := a.Client(ps)
	var done []string
	for _, m := range msgs {
		if seen[m.ID] {
			continue
		}
		js, err := agents.ParseAlert(ctx, cli, m.From, m.Subject, m.Body)
		if err != nil {
			r.Logf("⚠️ alerta %q: %v", m.Subject, err)
			continue
		}
		done = append(done, m.ID)
		src := "Alerta: " + senderName(m.From)
		for _, x := range js {
			j := &store.Job{Kind: "job", Source: src, URL: x.URL, Title: x.Title, Company: x.Company, Location: x.Location, Description: x.Snippet, FetchedAt: time.Now(), Status: store.JobNew}
			j.Country = collect.DetectCountry(x.Location)
			j.Remote = strings.Contains(strings.ToLower(x.Location), "remote")
			j.Hash = collect.Hash(j.Title, j.Company)
			j.ID = j.Hash
			if strings.TrimSpace(j.Description) == "" {
				j.Description = j.Title + " — " + j.Company + " — " + j.Location
			}
			out = append(out, j)
		}
	}
	_ = ps.Jobs.Update(func(d *store.JobsDoc) error {
		if d.SeenEmails == nil {
			d.SeenEmails = map[string]bool{}
		}
		for _, id := range done {
			d.SeenEmails[id] = true
		}
		return nil
	})
	return out, nil
}

func senderName(from string) string {
	if i := strings.Index(from, "<"); i > 0 {
		return strings.Trim(strings.TrimSpace(from[:i]), `"`)
	}
	return from
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.Index(u, "/"); i > 0 {
		u = u[:i]
	}
	return u
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// SetJobStatus changes a job's triage status.
func (a *App) SetJobStatus(ps *store.ProfileStore, jobID, status, reason string) error {
	return ps.Jobs.Update(func(d *store.JobsDoc) error {
		j, ok := d.Jobs[jobID]
		if !ok {
			return errors.New("vaga não encontrada")
		}
		j.Status = status
		j.UpdatedAt = time.Now()
		if status == store.JobRejected {
			j.RejectReason = reason
			if d.RejectStats == nil {
				d.RejectStats = map[string]int{}
			}
			if reason != "" {
				d.RejectStats[reason]++
			}
			if j.Analysis != nil && j.Analysis.CompanyType != "" {
				d.RejectStats["company:"+j.Analysis.CompanyType]++
			}
		}
		return nil
	})
}
