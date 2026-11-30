// Package render turns verified CV content into HTML and PDF. The LLM never
// touches layout: templates are fixed, data is merged from the master profile
// and the vault only here, on the user's machine.
package render

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"veritas/internal/profile"
	"veritas/internal/store"
	"veritas/internal/vault"
)

//go:embed templates/*.html
var tfs embed.FS

var tpl = template.Must(template.New("").Funcs(template.FuncMap{
	"join":  strings.Join,
	"lower": strings.ToLower,
	"host": func(u string) string {
		u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
		return strings.TrimSuffix(strings.TrimPrefix(u, "www."), "/")
	},
}).ParseFS(tfs, "templates/*.html"))

// Exp is a resolved experience.
type Exp struct {
	Title, Company, Place, Period string
	Bullets                       []string
}

// Proj is a resolved project.
type Proj struct {
	Name, URL string
	Lines     []string
	Stack     []string
}

// SkillGroup groups skills by category.
type SkillGroup struct {
	Category string
	Skills   []string
}

// View is what templates render.
type View struct {
	Name, Headline, Email, Phone, LinkedIn, GitHub, Website, Location string
	Age                                                               int
	Photo                                                             template.URL
	Summary, Highlights                                               []string
	Experiences                                                       []Exp
	Projects                                                          []Proj
	Skills                                                            []string
	SkillGroups                                                       []SkillGroup
	Education                                                         []profile.Education
	Certifications                                                    []profile.Certification
	Languages                                                         []profile.Language
	Variant                                                           string
	Pages                                                             int
	// letter
	Date       string
	Subject    string
	Greeting   string
	Paragraphs []string
	Closing    string
	Company    string
	Title      string
	IsProposal bool
}

func keep(cs []store.Claim) []string {
	var out []string
	for _, c := range cs {
		if c.Status != "removed" && strings.TrimSpace(c.Text) != "" {
			out = append(out, c.Text)
		}
	}
	return out
}

// Build resolves the view for a CV (letter may be nil).
func Build(p profile.Profile, cv *store.CVDoc, letter *store.LetterDoc, per vault.Personal, g store.GenConfig, photoPath string, j *store.Job) View {
	v := View{Name: per.Name, Email: per.Email, Phone: per.Phone, LinkedIn: per.LinkedIn, GitHub: per.GitHub, Website: per.Website, Variant: g.Variant, Pages: g.Pages}
	v.Location = strings.Trim(strings.Join([]string{per.City, per.Country}, ", "), ", ")
	if g.ShowAge && per.Age > 0 {
		v.Age = per.Age
	}
	if g.ShowPhoto && photoPath != "" {
		if b, err := os.ReadFile(photoPath); err == nil {
			mt := "image/jpeg"
			if strings.HasSuffix(strings.ToLower(photoPath), ".png") {
				mt = "image/png"
			}
			v.Photo = template.URL("data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(b))
		}
	}
	if cv != nil {
		v.Headline = cv.Headline
		v.Summary = keep(cv.Summary)
		v.Highlights = keep(cv.Highlights)
		for _, e := range cv.Experiences {
			ex, ok := p.Exp(e.ID)
			if !ok {
				continue
			}
			v.Experiences = append(v.Experiences, Exp{Title: ex.Title, Company: ex.Company, Place: strings.Trim(ex.City+", "+ex.Country, ", "), Period: ex.Period(), Bullets: keep(e.Bullets)})
		}
		for _, pr := range cv.Projects {
			x, ok := p.Proj(pr.ID)
			if !ok {
				continue
			}
			v.Projects = append(v.Projects, Proj{Name: x.Name, URL: x.URL, Lines: keep(pr.Lines), Stack: x.Stack})
		}
		v.Skills = cv.Skills
		cat := map[string]string{}
		for _, s := range p.Skills {
			cat[strings.ToLower(s.Name)] = s.Category
		}
		idx := map[string]int{}
		for _, s := range cv.Skills {
			c := cat[strings.ToLower(s)]
			if c == "" {
				c = "Other"
			}
			if i, ok := idx[c]; ok {
				v.SkillGroups[i].Skills = append(v.SkillGroups[i].Skills, s)
			} else {
				idx[c] = len(v.SkillGroups)
				v.SkillGroups = append(v.SkillGroups, SkillGroup{Category: c, Skills: []string{s}})
			}
		}
	}
	v.Education = p.Education
	v.Certifications = p.Certifications
	v.Languages = p.Languages
	if letter != nil {
		v.Subject = letter.Subject
		v.Greeting = letter.Greeting
		v.Paragraphs = keep(letter.Paragraphs)
		v.Closing = letter.Closing
		v.IsProposal = letter.Kind == "gig_proposal"
		if v.Closing == "" {
			v.Closing = "Kind regards,"
		}
	}
	if g.Variant == "us" {
		v.Date = time.Now().Format("January 2, 2006")
	} else {
		v.Date = time.Now().Format("2 January 2006")
	}
	if j != nil {
		v.Company, v.Title = j.Company, j.Title
	}
	return v
}

// HTML renders a template ("cv-minimal", "cv-sidebar", "cv-impact", "letter").
func HTML(name string, v View) ([]byte, error) {
	var b bytes.Buffer
	if err := tpl.ExecuteTemplate(&b, name+".html", v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ChromePath finds a Chromium/Chrome binary.
func ChromePath() string {
	if p := os.Getenv("VERITAS_CHROME"); p != "" {
		return p
	}
	for _, n := range []string{"chrome-headless-shell", "chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	for _, p := range []string{"/opt/google/chrome/chrome", "/usr/bin/chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// PDF prints an HTML file to PDF with headless Chromium.
func PDF(ctx context.Context, htmlPath, pdfPath string) error {
	bin := ChromePath()
	if bin == "" {
		return errors.New("Chromium não encontrado (vem no Dev Container). Abra o HTML e use Imprimir → Guardar como PDF")
	}
	abs, _ := filepath.Abs(htmlPath)
	out, _ := filepath.Abs(pdfPath)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	tmp, _ := os.MkdirTemp("", "veritas-chrome")
	defer os.RemoveAll(tmp)
	args := []string{}
	if !strings.Contains(filepath.Base(bin), "headless-shell") {
		args = append(args, "--headless=new")
	}
	args = append(args, "--disable-gpu", "--no-sandbox", "--disable-dev-shm-usage", "--disable-background-networking",
		"--disable-component-update", "--disable-sync", "--no-first-run", "--no-default-browser-check",
		"--no-pdf-header-footer", "--print-to-pdf-no-header", "--virtual-time-budget=4000", "--run-all-compositor-stages-before-draw",
		"--user-data-dir="+tmp, "--print-to-pdf="+out, "file://"+abs)
	cmd := exec.CommandContext(ctx, bin, args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("chromium: %v: %s", err, lastLines(string(b), 3))
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		return errors.New("chromium não gerou o PDF")
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " / ")
}

// PlainLetter renders a letter as plain text for email bodies.
func PlainLetter(v View) string {
	var b strings.Builder
	if v.Greeting != "" {
		b.WriteString(v.Greeting + "\n\n")
	}
	for _, p := range v.Paragraphs {
		b.WriteString(p + "\n\n")
	}
	b.WriteString(v.Closing + "\n" + v.Name + "\n")
	var c []string
	for _, x := range []string{v.Email, v.Phone, v.LinkedIn} {
		if x != "" {
			c = append(c, x)
		}
	}
	if len(c) > 0 {
		b.WriteString(strings.Join(c, " · ") + "\n")
	}
	return b.String()
}

// FileBase builds a clean file name, e.g. "Jane-Doe-CV-Acme".
func FileBase(name, kind, company string) string {
	clean := func(s string) string {
		s = store.Slug(s)
		parts := strings.Split(s, "-")
		for i, p := range parts {
			if p != "" {
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
		return strings.Join(parts, "-")
	}
	out := clean(name) + "-" + kind
	if company != "" {
		out += "-" + clean(company)
	}
	return out
}
