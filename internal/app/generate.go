package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"veritas/internal/agents"
	"veritas/internal/gmail"
	"veritas/internal/profile"
	"veritas/internal/render"
	"veritas/internal/store"
	"veritas/internal/tasks"
	"veritas/internal/vault"
)

// Job returns a copy of a job.
func Job(ps *store.ProfileStore, id string) (*store.Job, bool) {
	var out *store.Job
	ps.Jobs.Read(func(d *store.JobsDoc) {
		if j, ok := d.Jobs[id]; ok {
			c := *j
			out = &c
		}
	})
	return out, out != nil
}

// GetApp returns an application by id.
func GetApp(ps *store.ProfileStore, id string) (*store.Application, bool) {
	for _, a := range ps.Apps.Get().Apps {
		if a.ID == id {
			return a, true
		}
	}
	return nil, false
}

// AppForJob returns the latest application for a job.
func AppForJob(ps *store.ProfileStore, jobID string) (*store.Application, bool) {
	var best *store.Application
	for _, a := range ps.Apps.Get().Apps {
		if a.JobID == jobID && (best == nil || a.CreatedAt.After(best.CreatedAt)) {
			best = a
		}
	}
	return best, best != nil
}

func (a *App) saveApp(ps *store.ProfileStore, app *store.Application) error {
	app.UpdatedAt = time.Now()
	return ps.Apps.Update(func(d *store.AppsDoc) error {
		for i, x := range d.Apps {
			if x.ID == app.ID {
				d.Apps[i] = app
				return nil
			}
		}
		d.Apps = append(d.Apps, app)
		return nil
	})
}

// Generate writes, verifies and renders a CV (+ letter) for an approved job.
func (a *App) Generate(ctx context.Context, pid, jobID string, g store.GenConfig, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	j, ok := Job(ps, jobID)
	if !ok {
		return errors.New("vaga não encontrada")
	}
	if j.Analysis == nil && a.HasLLM() {
		r.Logf("A analisar a vaga primeiro…")
		if err := a.AnalyzeOne(ctx, pid, jobID); err != nil {
			return err
		}
		j, _ = Job(ps, jobID)
	}
	prof := ps.Master.Get().Profile
	cli := a.Client(ps)
	app := &store.Application{ID: store.NewID(), JobID: jobID, CreatedAt: time.Now(), Status: store.AppDraft, Config: g, Files: map[string]string{}}
	if j.Analysis != nil && j.Analysis.ApplyEmail != "" {
		app.EmailTo, app.EmailFromJob = j.Analysis.ApplyEmail, true
	}
	r.Logf("Redator: a adaptar o CV (%s, tom %s)…", agents.TemplateNames[g.Template], agents.ToneNames[g.ToneCV])
	cv, err := agents.WriteCV(ctx, cli, prof, j, g, "")
	if err != nil {
		return err
	}
	app.CV = cv
	if g.WithLetter {
		r.Logf("A escrever a %s…", map[bool]string{true: "proposta curta", false: "carta de apresentação"}[g.Format == "gig"])
		l, err := agents.WriteLetter(ctx, cli, prof, j, g)
		if err != nil {
			r.Logf("⚠️ carta: %v", err)
		} else {
			app.Letter = l
			app.Subject = l.Subject
		}
	}
	if app.Subject == "" {
		app.Subject = "Application: " + j.Title
	}
	r.Logf("Verificador de verdade: a conferir cada frase com os fatos do perfil…")
	vr := agents.Verify(ctx, cli, prof, j, app.CV, app.Letter)
	logVerify(r, vr)
	app.ATS = agents.ATS(prof, j, app.CV, g)
	r.Logf("ATS: %.0f%% das palavras-chave da vaga cobertas.", app.ATS.Coverage)
	app.History = append(app.History, store.Event{At: time.Now(), Text: fmt.Sprintf("Gerado (%d ok, %d corrigidas, %d removidas, %d por rever)", vr.OK, vr.Fixed, vr.Removed, vr.Flagged)})
	if err := a.saveApp(ps, app); err != nil {
		return err
	}
	r.Logf("A gerar os PDFs…")
	if err := a.RenderApp(ctx, pid, app.ID); err != nil {
		r.Logf("⚠️ PDF: %v (o HTML está disponível)", err)
	}
	app, _ = GetApp(ps, app.ID)
	app.Status = store.AppReady
	_ = a.saveApp(ps, app)
	r.SetRedirect("/p/" + pid + "/apps/" + app.ID)
	return nil
}

// renderOrWarn renders the PDFs after a save. A failure (e.g. no Chromium) is
// logged, not returned: the HTML is already saved and the edit must not look failed.
func (a *App) renderOrWarn(ctx context.Context, pid, appID string, r tasks.Reporter) {
	if err := a.RenderApp(ctx, pid, appID); err != nil {
		r.Logf("⚠️ PDF: %v (o HTML está disponível)", err)
	}
}

func logVerify(r tasks.Reporter, vr agents.VerifyResult) {
	r.Logf("Verificação: %d frases confirmadas, %d corrigidas, %d removidas, %d por rever.", vr.OK, vr.Fixed, vr.Removed, vr.Flagged)
	for _, l := range vr.Log {
		r.Logf("  • %s", l)
	}
}

// Regenerate rewrites one section and re-verifies.
func (a *App) Regenerate(ctx context.Context, pid, appID, section string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	app, ok := GetApp(ps, appID)
	if !ok {
		return errors.New("candidatura não encontrada")
	}
	j, _ := Job(ps, app.JobID)
	prof := ps.Master.Get().Profile
	cli := a.Client(ps)
	switch section {
	case "letter":
		l, err := agents.WriteLetter(ctx, cli, prof, j, app.Config)
		if err != nil {
			return err
		}
		app.Letter = l
		if l.Subject != "" {
			app.Subject = l.Subject
		}
	default:
		cv, err := agents.WriteCV(ctx, cli, prof, j, app.Config, section)
		if err != nil {
			return err
		}
		switch section {
		case "summary":
			app.CV.Summary, app.CV.Highlights, app.CV.HeadlineID = cv.Summary, cv.Highlights, cv.HeadlineID
		case "experience":
			app.CV.Experiences = cv.Experiences
		case "projects":
			app.CV.Projects = cv.Projects
		case "skills":
			app.CV.Skills = cv.Skills
		default:
			app.CV = cv
		}
	}
	vr := agents.Verify(ctx, cli, prof, j, app.CV, app.Letter)
	logVerify(r, vr)
	app.ATS = agents.ATS(prof, j, app.CV, app.Config)
	app.History = append(app.History, store.Event{At: time.Now(), Text: "Regenerado: " + section})
	if err := a.saveApp(ps, app); err != nil {
		return err
	}
	r.SetRedirect("/p/" + pid + "/apps/" + appID)
	a.renderOrWarn(ctx, pid, appID, r)
	return nil
}

// Edit is a manual text change.
type Edit struct {
	Path string // e.g. "summary.0", "exp.E1.2", "proj.P1.0", "letter.3", "highlight.1"
	Text string
}

// SaveEdits applies user edits, re-verifies and re-renders.
func (a *App) SaveEdits(ctx context.Context, pid, appID string, edits []Edit, skills []string, subject, emailTo string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	app, ok := GetApp(ps, appID)
	if !ok {
		return errors.New("candidatura não encontrada")
	}
	changed := 0
	set := func(cl *store.Claim, text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			if cl.Status != "removed" {
				cl.Status, cl.Note = "removed", "removido por si"
				changed++
			}
			return
		}
		if text != cl.Text {
			cl.Text, cl.Status, cl.Note = text, "edited", ""
			changed++
		} else if cl.Status == "removed" && text != "" {
			cl.Status = "edited"
		}
	}
	for _, e := range edits {
		parts := strings.Split(e.Path, ".")
		idx := func(s string) int { var n int; fmt.Sscan(s, &n); return n }
		switch parts[0] {
		case "summary":
			if i := idx(parts[1]); app.CV != nil && i < len(app.CV.Summary) {
				set(&app.CV.Summary[i], e.Text)
			}
		case "highlight":
			if i := idx(parts[1]); app.CV != nil && i < len(app.CV.Highlights) {
				set(&app.CV.Highlights[i], e.Text)
			}
		case "exp":
			if app.CV != nil && len(parts) == 3 {
				for k := range app.CV.Experiences {
					if app.CV.Experiences[k].ID == parts[1] {
						if i := idx(parts[2]); i < len(app.CV.Experiences[k].Bullets) {
							set(&app.CV.Experiences[k].Bullets[i], e.Text)
						}
					}
				}
			}
		case "proj":
			if app.CV != nil && len(parts) == 3 {
				for k := range app.CV.Projects {
					if app.CV.Projects[k].ID == parts[1] {
						if i := idx(parts[2]); i < len(app.CV.Projects[k].Lines) {
							set(&app.CV.Projects[k].Lines[i], e.Text)
						}
					}
				}
			}
		case "letter":
			if i := idx(parts[1]); app.Letter != nil && i < len(app.Letter.Paragraphs) {
				set(&app.Letter.Paragraphs[i], e.Text)
			}
		}
	}
	if skills != nil && app.CV != nil {
		app.CV.Skills = skills
	}
	if subject != "" {
		app.Subject = subject
	}
	if emailTo != app.EmailTo {
		app.EmailTo = strings.TrimSpace(emailTo)
		app.EmailFromJob = false
	}
	j, _ := Job(ps, app.JobID)
	prof := ps.Master.Get().Profile
	if changed > 0 && a.HasLLM() {
		r.Logf("A verificar as suas %d alterações…", changed)
		vr := agents.Verify(ctx, a.Client(ps), prof, j, app.CV, app.Letter)
		logVerify(r, vr)
	}
	app.Unverified = collectUnverified(app)
	app.ATS = agents.ATS(prof, j, app.CV, app.Config)
	app.History = append(app.History, store.Event{At: time.Now(), Text: fmt.Sprintf("Editado por si (%d alterações)", changed)})
	if err := a.saveApp(ps, app); err != nil {
		return err
	}
	r.SetRedirect("/p/" + pid + "/apps/" + appID)
	a.renderOrWarn(ctx, pid, appID, r)
	return nil
}

func collectUnverified(app *store.Application) []string {
	var out []string
	add := func(cs []store.Claim) {
		for _, c := range cs {
			if c.Status == "unverified" {
				out = append(out, c.Text)
			}
		}
	}
	if app.CV != nil {
		add(app.CV.Summary)
		add(app.CV.Highlights)
		for _, e := range app.CV.Experiences {
			add(e.Bullets)
		}
		for _, p := range app.CV.Projects {
			add(p.Lines)
		}
	}
	if app.Letter != nil {
		add(app.Letter.Paragraphs)
	}
	return out
}

// AddFactFromEdit stores user-confirmed text as a true fact and re-verifies.
func (a *App) AddFactFromEdit(ctx context.Context, pid, appID, text, target string, r tasks.Reporter) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	err = ps.Master.Update(func(d *store.MasterDoc) error {
		if strings.HasPrefix(target, "E") {
			for i := range d.Profile.Experiences {
				if d.Profile.Experiences[i].ID == target {
					d.Profile.Experiences[i].Bullets = append(d.Profile.Experiences[i].Bullets, profile.Fact{Text: text, Source: "edit"})
					d.Profile.Normalize()
					return nil
				}
			}
		}
		d.Profile.AddExtraFact(text, "", "edit")
		return nil
	})
	if err != nil {
		return err
	}
	ps.SaveVersion("fato adicionado a partir de uma edição")
	app, ok := GetApp(ps, appID)
	if !ok {
		return nil
	}
	// let the verifier find the new fact: give unverified claims a ref to it
	prof := ps.Master.Get().Profile
	newID := ""
	for k, v := range prof.FactIndex() {
		if strings.HasPrefix(v, text) {
			newID = k
		}
	}
	fix := func(cs []store.Claim) {
		for i := range cs {
			if cs[i].Status == "unverified" && cs[i].Text == text && newID != "" {
				cs[i].Refs = append(cs[i].Refs, newID)
				cs[i].Status = "edited"
			}
		}
	}
	if app.CV != nil {
		fix(app.CV.Summary)
		fix(app.CV.Highlights)
		for k := range app.CV.Experiences {
			fix(app.CV.Experiences[k].Bullets)
		}
		for k := range app.CV.Projects {
			fix(app.CV.Projects[k].Lines)
		}
	}
	if app.Letter != nil {
		fix(app.Letter.Paragraphs)
	}
	j, _ := Job(ps, app.JobID)
	vr := agents.Verify(ctx, a.Client(ps), prof, j, app.CV, app.Letter)
	logVerify(r, vr)
	app.Unverified = collectUnverified(app)
	if err := a.saveApp(ps, app); err != nil {
		return err
	}
	r.SetRedirect("/p/" + pid + "/apps/" + appID)
	a.renderOrWarn(ctx, pid, appID, r)
	return nil
}

// RenderApp writes HTML and PDF files for an application.
func (a *App) RenderApp(ctx context.Context, pid, appID string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	app, ok := GetApp(ps, appID)
	if !ok {
		return errors.New("candidatura não encontrada")
	}
	per, err := a.Personal(pid)
	if err != nil {
		return err
	}
	j, _ := Job(ps, app.JobID)
	prof := ps.Master.Get().Profile
	dir := ps.Path("output", app.ID)
	_ = os.MkdirAll(dir, 0o700)
	name := per.Name
	if name == "" {
		m, _ := a.Root.Meta(pid)
		name = m.DisplayName
	}
	company := ""
	if j != nil {
		company = j.Company
	}
	files := map[string]string{}
	var firstErr error
	emit := func(key, tplName string, v render.View, base string) {
		html, err := render.HTML(tplName, v)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		hp := filepath.Join(dir, base+".html")
		_ = os.WriteFile(hp, html, 0o600)
		files[key+"_html"] = hp
		pp := filepath.Join(dir, base+".pdf")
		if err := render.PDF(ctx, hp, pp); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		files[key+"_pdf"] = pp
	}
	g := app.Config
	g2 := g
	v := render.Build(prof, app.CV, nil, per, g, a.PhotoPath(ps), j)
	v.Name = name
	kind := "CV"
	if g.Variant == "us" {
		kind = "Resume"
	}
	emit("cv", "cv-"+g.Template, v, render.FileBase(name, kind, company))
	if g.Template != "minimal" {
		g2.Template, g2.ShowPhoto = "minimal", false
		v2 := render.Build(prof, app.CV, nil, per, g2, "", j)
		v2.Name = name
		emit("ats", "cv-minimal", v2, render.FileBase(name, kind+"-ATS", company))
	}
	if app.Letter != nil {
		lv := render.Build(prof, nil, app.Letter, per, g, "", j)
		lv.Name = name
		k := "Cover-Letter"
		if app.Letter.Kind == "gig_proposal" {
			k = "Proposal"
		}
		emit("letter", "letter", lv, render.FileBase(name, k, company))
		_ = os.WriteFile(filepath.Join(dir, "letter.txt"), []byte(render.PlainLetter(lv)), 0o600)
		files["letter_txt"] = filepath.Join(dir, "letter.txt")
	}
	_ = os.WriteFile(filepath.Join(dir, "cv.txt"), []byte(name+"\n"+agents.PlainCV(prof, app.CV)), 0o600)
	files["cv_txt"] = filepath.Join(dir, "cv.txt")
	app.Files = files
	_ = a.saveApp(ps, app)
	return firstErr
}

// SentToday counts emails sent in the last 24h.
func SentToday(ps *store.ProfileStore) int {
	n := 0
	for _, t := range ps.Apps.Get().SentLog {
		if time.Since(t) < 24*time.Hour {
			n++
		}
	}
	return n
}

// Send emails the application via Gmail.
func (a *App) Send(ctx context.Context, pid, appID string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	app, ok := GetApp(ps, appID)
	if !ok {
		return errors.New("candidatura não encontrada")
	}
	if strings.TrimSpace(app.EmailTo) == "" {
		return errors.New("indique o endereço de email do destinatário")
	}
	cfg := ps.Config.Get()
	if SentToday(ps) >= cfg.MaxEmailsDay {
		return fmt.Errorf("limite diário de %d emails atingido (protege a reputação da conta)", cfg.MaxEmailsDay)
	}
	if len(app.Unverified) > 0 {
		return errors.New("há frases editadas sem fato de suporte: confirme-as no perfil ou remova-as antes de enviar")
	}
	gc, err := a.Gmail(pid)
	if err != nil {
		return err
	}
	per, err := a.Personal(pid)
	if err != nil {
		return err
	}
	from := per.GmailEmail
	if from == "" {
		from = per.Email
	}
	var atts []gmail.Attachment
	add := func(key string) {
		if p := app.Files[key]; p != "" {
			if b, err := os.ReadFile(p); err == nil {
				atts = append(atts, gmail.Attachment{Name: filepath.Base(p), MIME: "application/pdf", Data: b})
			}
		}
	}
	add("cv_pdf")
	if len(atts) == 0 {
		return errors.New("o PDF do CV não existe: gere-o primeiro (precisa de Chromium)")
	}
	body := ""
	if p := app.Files["letter_txt"]; p != "" {
		b, _ := os.ReadFile(p)
		body = string(b)
		add("letter_pdf")
	} else {
		j, _ := Job(ps, app.JobID)
		body = fmt.Sprintf("Dear Hiring Team,\n\nPlease find attached my CV for the %s position.\n\nKind regards,\n%s\n", j.Title, per.Name)
	}
	if err := gc.Send(ctx, from, per.Name, app.EmailTo, app.Subject, body, atts); err != nil {
		return err
	}
	now := time.Now()
	fu := now.AddDate(0, 0, cfg.FollowUpDays)
	app.Status, app.SentAt, app.FollowUpAt = store.AppSent, &now, &fu
	app.History = append(app.History, store.Event{At: now, Text: "Enviado por email para " + app.EmailTo})
	if err := a.saveApp(ps, app); err != nil {
		return err
	}
	_ = ps.Apps.Update(func(d *store.AppsDoc) error { d.SentLog = append(d.SentLog, now); return nil })
	return a.SetJobStatus(ps, app.JobID, store.JobApplied, "")
}

// MarkApplied records a portal submission done by the user.
func (a *App) MarkApplied(pid, appID string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	app, ok := GetApp(ps, appID)
	if !ok {
		return errors.New("candidatura não encontrada")
	}
	now := time.Now()
	fu := now.AddDate(0, 0, ps.Config.Get().FollowUpDays)
	app.Status, app.SentAt, app.FollowUpAt = store.AppSent, &now, &fu
	app.History = append(app.History, store.Event{At: now, Text: "Submetido no portal (marcado por si)"})
	if err := a.saveApp(ps, app); err != nil {
		return err
	}
	return a.SetJobStatus(ps, app.JobID, store.JobApplied, "")
}

// SetAppStatus updates the tracker.
func (a *App) SetAppStatus(pid, appID, status, note, followUp string) error {
	ps, err := a.Root.Profile(pid)
	if err != nil {
		return err
	}
	app, ok := GetApp(ps, appID)
	if !ok {
		return errors.New("candidatura não encontrada")
	}
	if status != "" && status != app.Status {
		app.Status = status
		app.History = append(app.History, store.Event{At: time.Now(), Text: "Estado: " + store.AppStatusLabels[status]})
	}
	if note != "" {
		app.Notes = note
	}
	if followUp != "" {
		if t, err := time.Parse("2006-01-02", followUp); err == nil {
			app.FollowUpAt = &t
		}
	} else if status == store.AppRejected || status == store.AppOffer || status == store.AppWithdrawn {
		app.FollowUpAt = nil
	}
	return a.saveApp(ps, app)
}

// FollowUpDraft writes a polite follow-up email text (no LLM needed).
func FollowUpDraft(per vault.Personal, j *store.Job, app *store.Application) string {
	sent := ""
	if app.SentAt != nil {
		sent = app.SentAt.Format("2 January")
	}
	return fmt.Sprintf("Subject: Follow-up: %s\n\nDear Hiring Team,\n\nI applied for the %s position on %s and wanted to follow up to confirm my application was received. I remain very interested in the role and would be glad to share any further information.\n\nKind regards,\n%s\n",
		j.Title, j.Title, sent, per.Name)
}
