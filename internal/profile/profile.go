// Package profile defines the master profile: the single source of truth.
// Every statement that may appear in a CV, letter or proposal is a Fact with
// a stable ID, so generated text can always be traced back to what the user
// really said.
package profile

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Fact is an atomic, true statement about the person (in English).
type Fact struct {
	ID       string `json:"id"`
	Text     string `json:"text"`               // English
	Original string `json:"original,omitempty"` // as written in the source language
	Source   string `json:"source,omitempty"`   // cv | interview | edit | asset | computed
	NoEvid   bool   `json:"no_evidence,omitempty"`
}

// Headline is an approved positioning title.
type Headline struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Experience is one job.
type Experience struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Company string `json:"company"`
	City    string `json:"city"`
	Country string `json:"country"`
	Start   string `json:"start"` // YYYY-MM
	End     string `json:"end"`   // YYYY-MM or "" for present
	Type    string `json:"type"`  // full-time | part-time | freelance | contract | internship
	Bullets []Fact `json:"bullets"`
	Hidden  bool   `json:"hidden,omitempty"`
}

// Project is a personal, client or community project.
type Project struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Description string   `json:"description"`
	Stack       []string `json:"stack"`
	Role        string   `json:"role"`   // sole author | co-author | client work | contributor
	Status      string   `json:"status"` // live | prototype | discontinued
	Kind        string   `json:"kind"`   // own product | client | community
	Facts       []Fact   `json:"facts"`
}

// Skill links a skill to evidence (experience/project IDs).
type Skill struct {
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Evidence []string `json:"evidence"`
}

// Education entry.
type Education struct {
	ID          string `json:"id"`
	Degree      string `json:"degree"`
	Institution string `json:"institution"`
	City        string `json:"city"`
	Year        string `json:"year"`
	Status      string `json:"status"` // completed | incomplete | in progress
}

// Certification entry.
type Certification struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Issuer  string `json:"issuer"`
	Date    string `json:"date"`
	Expires string `json:"expires"`
}

// Language with CEFR level (A1..C2) or Native.
type Language struct {
	Name  string `json:"name"`
	Level string `json:"level"`
}

// Profile is the master profile. It never contains contact data: that lives
// encrypted in the vault and is only merged at render time.
type Profile struct {
	Headlines      []Headline      `json:"headlines"`
	Summary        []Fact          `json:"summary"`
	Experiences    []Experience    `json:"experiences"`
	Projects       []Project       `json:"projects"`
	Skills         []Skill         `json:"skills"`
	Education      []Education     `json:"education"`
	Certifications []Certification `json:"certifications"`
	Languages      []Language      `json:"languages"`
	Extra          []Fact          `json:"extra"` // interview answers, gap explanations…
}

// Normalize assigns missing IDs and trims whitespace.
func (p *Profile) Normalize() {
	for i := range p.Headlines {
		if p.Headlines[i].ID == "" {
			p.Headlines[i].ID = fmt.Sprintf("H%d", i+1)
		}
	}
	p.Summary = normFacts(p.Summary, "S")
	for i := range p.Experiences {
		e := &p.Experiences[i]
		if e.ID == "" {
			e.ID = fmt.Sprintf("E%d", i+1)
		}
		e.Bullets = normFacts(e.Bullets, e.ID+".B")
		e.Start, e.End = NormDate(e.Start), NormDate(e.End)
	}
	for i := range p.Projects {
		pr := &p.Projects[i]
		if pr.ID == "" {
			pr.ID = fmt.Sprintf("P%d", i+1)
		}
		pr.Facts = normFacts(pr.Facts, pr.ID+".F")
	}
	for i := range p.Education {
		if p.Education[i].ID == "" {
			p.Education[i].ID = fmt.Sprintf("ED%d", i+1)
		}
	}
	for i := range p.Certifications {
		if p.Certifications[i].ID == "" {
			p.Certifications[i].ID = fmt.Sprintf("C%d", i+1)
		}
	}
	p.Extra = normFacts(p.Extra, "X")
	// dedupe skills
	seen := map[string]bool{}
	out := p.Skills[:0]
	for _, s := range p.Skills {
		k := strings.ToLower(strings.TrimSpace(s.Name))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		s.Name = strings.TrimSpace(s.Name)
		out = append(out, s)
	}
	p.Skills = out
}

func normFacts(fs []Fact, prefix string) []Fact {
	used := map[string]bool{}
	for _, f := range fs {
		if f.ID != "" {
			used[f.ID] = true
		}
	}
	n := 1
	out := fs[:0]
	for _, f := range fs {
		f.Text = strings.TrimSpace(f.Text)
		if f.Text == "" {
			continue
		}
		if f.ID == "" {
			for used[fmt.Sprintf("%s%d", prefix, n)] {
				n++
			}
			f.ID = fmt.Sprintf("%s%d", prefix, n)
			used[f.ID] = true
		}
		out = append(out, f)
	}
	return out
}

// NormDate accepts "2025-10", "10/2025", "Oct 2025", "2025" and returns YYYY-MM (or YYYY).
func NormDate(s string) string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	if low == "" || low == "present" || low == "current" || low == "now" || low == "atual" || low == "presente" {
		return ""
	}
	for _, layout := range []string{"2006-01", "01/2006", "1/2006", "Jan 2006", "January 2006", "2006-01-02", "2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			if layout == "2006" {
				return t.Format("2006")
			}
			return t.Format("2006-01")
		}
	}
	return s
}

func parseYM(s string) (time.Time, bool) {
	if s == "" {
		return time.Now(), true
	}
	if t, err := time.Parse("2006-01", s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006", s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// Months returns the duration of an experience in months.
func (e Experience) Months() int {
	a, ok1 := parseYM(e.Start)
	b, ok2 := parseYM(e.End)
	if !ok1 || !ok2 || b.Before(a) {
		return 0
	}
	return (b.Year()-a.Year())*12 + int(b.Month()-a.Month()) + 1
}

// Period renders "Oct 2025 – Present".
func (e Experience) Period() string {
	f := func(s string) string {
		if s == "" {
			return "Present"
		}
		if t, err := time.Parse("2006-01", s); err == nil {
			return t.Format("Jan 2006")
		}
		return s
	}
	return f(e.Start) + " – " + f(e.End)
}

// TotalYears sums non-overlapping experience time, in whole years.
func (p Profile) TotalYears() int {
	type iv struct{ a, b time.Time }
	var ivs []iv
	for _, e := range p.Experiences {
		a, ok1 := parseYM(e.Start)
		b, ok2 := parseYM(e.End)
		if ok1 && ok2 && !b.Before(a) {
			ivs = append(ivs, iv{a, b.AddDate(0, 1, 0)})
		}
	}
	sort.Slice(ivs, func(i, j int) bool { return ivs[i].a.Before(ivs[j].a) })
	var total time.Duration
	var cur *iv
	for i := range ivs {
		if cur == nil || ivs[i].a.After(cur.b) {
			if cur != nil {
				total += cur.b.Sub(cur.a)
			}
			c := ivs[i]
			cur = &c
		} else if ivs[i].b.After(cur.b) {
			cur.b = ivs[i].b
		}
	}
	if cur != nil {
		total += cur.b.Sub(cur.a)
	}
	return int(total.Hours() / 24 / 365.25)
}

// FactIndex maps every citable ID to its text. Structural facts (job header,
// education, languages, computed totals) are included so they can be cited.
func (p Profile) FactIndex() map[string]string {
	m := map[string]string{}
	for _, h := range p.Headlines {
		m[h.ID] = "Positioning headline: " + h.Text
	}
	for _, f := range p.Summary {
		if f.NoEvid {
			continue // claims without evidence can never be cited
		}
		m[f.ID] = f.Text
	}
	for _, e := range p.Experiences {
		if e.Hidden {
			continue
		}
		m[e.ID] = fmt.Sprintf("%s at %s (%s, %s), %s, %s", e.Title, e.Company, e.City, e.Country, e.Period(), e.Type)
		for _, b := range e.Bullets {
			m[b.ID] = b.Text + " [at " + e.Company + "]"
		}
	}
	for _, pr := range p.Projects {
		m[pr.ID] = fmt.Sprintf("Project %s (%s; role: %s; status: %s; stack: %s): %s", pr.Name, pr.Kind, pr.Role, pr.Status, strings.Join(pr.Stack, ", "), pr.Description)
		for _, f := range pr.Facts {
			m[f.ID] = f.Text + " [project " + pr.Name + "]"
		}
	}
	for _, ed := range p.Education {
		m[ed.ID] = fmt.Sprintf("%s, %s, %s (%s)", ed.Degree, ed.Institution, ed.Year, ed.Status)
	}
	for _, c := range p.Certifications {
		m[c.ID] = fmt.Sprintf("Certification %s by %s (%s)", c.Name, c.Issuer, c.Date)
	}
	for _, f := range p.Extra {
		m[f.ID] = f.Text
	}
	var langs []string
	for _, l := range p.Languages {
		langs = append(langs, l.Name+" ("+l.Level+")")
	}
	if len(langs) > 0 {
		m["LANGS"] = "Languages: " + strings.Join(langs, ", ")
	}
	var skills []string
	for _, s := range p.Skills {
		skills = append(skills, s.Name)
	}
	if len(skills) > 0 {
		m["SKILLS"] = "Skills: " + strings.Join(skills, ", ")
	}
	if y := p.TotalYears(); y > 0 {
		m["COMPUTED.YEARS"] = fmt.Sprintf("Total professional experience computed from dated roles: %d years (%d+ years)", y, y)
	}
	return m
}

// FactsForPrompt renders the fact index as stable lines "ID: text".
func (p Profile) FactsForPrompt() string {
	idx := p.FactIndex()
	keys := make([]string, 0, len(idx))
	for k := range idx {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s: %s\n", k, idx[k])
	}
	return b.String()
}

// Experience lookup.
func (p Profile) Exp(id string) (Experience, bool) {
	for _, e := range p.Experiences {
		if e.ID == id {
			return e, true
		}
	}
	return Experience{}, false
}

// Proj lookup.
func (p Profile) Proj(id string) (Project, bool) {
	for _, pr := range p.Projects {
		if pr.ID == id {
			return pr, true
		}
	}
	return Project{}, false
}

// HasSkill reports whether the profile lists a skill (case-insensitive).
func (p Profile) HasSkill(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, s := range p.Skills {
		if strings.ToLower(s.Name) == n {
			return true
		}
	}
	return false
}

// LanguageLevel returns the CEFR rank 0..7 (0 = none, 1 = A1 … 6 = C2, 7 = native).
func (p Profile) LanguageLevel(lang string) int {
	l := strings.ToLower(lang)
	for _, x := range p.Languages {
		if strings.ToLower(x.Name) == l || strings.HasPrefix(strings.ToLower(x.Name), l) {
			return LevelRank(x.Level)
		}
	}
	return 0
}

// LevelRank converts a level label to a rank.
func LevelRank(level string) int {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "A1":
		return 1
	case "A2":
		return 2
	case "B1":
		return 3
	case "B2":
		return 4
	case "C1", "FLUENT":
		return 5
	case "C2":
		return 6
	case "NATIVE", "NATIVO", "MOTHER TONGUE":
		return 7
	}
	return 0
}

// AddExtraFact appends a new fact (from interview or edits) and returns its ID.
func (p *Profile) AddExtraFact(text, original, source string) string {
	p.Extra = append(p.Extra, Fact{Text: text, Original: original, Source: source})
	p.Extra = normFacts(p.Extra, "X")
	return p.Extra[len(p.Extra)-1].ID
}
