package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"veritas/internal/llm"
	"veritas/internal/profile"
)

const extractSystem = `You are a meticulous CV parser. You convert a CV (in ANY language) into a structured master profile in ENGLISH.
Rules:
- Extract only what is written. Do not infer, embellish or add anything.
- Split each experience into atomic bullet facts (one achievement or responsibility each). Keep numbers exactly as written.
- For every fact, put the English text in "text" and the original sentence (in the CV's language) in "original".
- Dates as YYYY-MM (or YYYY if only the year is known). Current job: "end": "".
- Skills: list every skill/technology mentioned, with a category and "evidence" = IDs of experiences/projects where it appears (if any).
- Languages with CEFR levels (A1..C2) or "Native". Map "fluent" to "C1" unless stated otherwise.
- Headlines: the positioning title(s) the CV itself uses (e.g. "Senior Backend Engineer").
- Summary: split the profile/about paragraph into atomic facts, exactly as claimed (even if exaggerated — the reviewer will check them later).
- Projects: name, url, description, stack; role/status/kind only if stated, otherwise "".
- Contact data has been removed ([EMAIL], [PHONE], [CANDIDATE]); never reconstruct it.
- Also return "source_language" (ISO code of the CV language).
Return JSON with this shape:
{"source_language":"pt","profile":{
 "headlines":[{"id":"H1","text":""}],
 "summary":[{"id":"S1","text":"","original":""}],
 "experiences":[{"id":"E1","title":"","company":"","city":"","country":"","start":"YYYY-MM","end":"","type":"full-time","bullets":[{"id":"E1.B1","text":"","original":""}]}],
 "projects":[{"id":"P1","name":"","url":"","description":"","stack":[],"role":"","status":"","kind":"","facts":[{"id":"P1.F1","text":""}]}],
 "skills":[{"name":"","category":"","evidence":["E1"]}],
 "education":[{"id":"ED1","degree":"","institution":"","city":"","year":"","status":"completed"}],
 "certifications":[],
 "languages":[{"name":"English","level":"C1"}],
 "extra":[]
}}`

type extractOut struct {
	SourceLanguage string          `json:"source_language"`
	Profile        profile.Profile `json:"profile"`
}

// Extract parses redacted CV text into a master profile (English) and
// returns the detected source language.
func Extract(ctx context.Context, c llm.Client, cvText string) (profile.Profile, string, error) {
	var out extractOut
	if err := ask(ctx, c, "extract", extractSystem, "CV TEXT (contact data removed):\n\n"+cvText, &out); err != nil {
		return profile.Profile{}, "", err
	}
	for i := range out.Profile.Summary {
		out.Profile.Summary[i].Source = "cv"
	}
	for i := range out.Profile.Experiences {
		for j := range out.Profile.Experiences[i].Bullets {
			out.Profile.Experiences[i].Bullets[j].Source = "cv"
		}
	}
	for i := range out.Profile.Projects {
		for j := range out.Profile.Projects[i].Facts {
			out.Profile.Projects[i].Facts[j].Source = "cv"
		}
	}
	out.Profile.Normalize()
	return out.Profile, out.SourceLanguage, nil
}

// ---------- Diff for profile updates ----------

// DiffItem is one proposed change from a newly uploaded CV.
type DiffItem struct {
	Key     string          `json:"key"`
	Kind    string          `json:"kind"`
	Label   string          `json:"label"`
	Target  string          `json:"target"`
	Payload json.RawMessage `json:"payload"`
}

func norm(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// Diff compares an existing profile with a freshly extracted one.
func Diff(old, nu profile.Profile) []DiffItem {
	var out []DiffItem
	add := func(kind, label, target string, v any) {
		b, _ := json.Marshal(v)
		out = append(out, DiffItem{Key: fmt.Sprintf("d%d", len(out)+1), Kind: kind, Label: label, Target: target, Payload: b})
	}
	findExp := func(e profile.Experience) (profile.Experience, bool) {
		for _, o := range old.Experiences {
			if norm(o.Company) == norm(e.Company) && (norm(o.Title) == norm(e.Title) || o.Start == e.Start) {
				return o, true
			}
		}
		return profile.Experience{}, false
	}
	for _, e := range nu.Experiences {
		o, ok := findExp(e)
		if !ok {
			add("experience", fmt.Sprintf("Nova experiência: %s @ %s (%s)", e.Title, e.Company, e.Period()), "", e)
			continue
		}
		have := map[string]bool{}
		for _, b := range o.Bullets {
			have[norm(b.Text)] = true
		}
		for _, b := range e.Bullets {
			if !have[norm(b.Text)] {
				add("bullet", fmt.Sprintf("Novo ponto em %s: %s", o.Company, b.Text), o.ID, b)
			}
		}
		if e.End != o.End {
			add("end", fmt.Sprintf("Data de fim de %s: %q → %q", o.Company, o.End, e.End), o.ID, e.End)
		}
	}
	oldProj := map[string]bool{}
	for _, p := range old.Projects {
		oldProj[norm(p.Name)] = true
	}
	for _, p := range nu.Projects {
		if !oldProj[norm(p.Name)] {
			add("project", "Novo projeto: "+p.Name, "", p)
		}
	}
	for _, s := range nu.Skills {
		if !old.HasSkill(s.Name) {
			add("skill", "Nova competência: "+s.Name, "", s)
		}
	}
	for _, l := range nu.Languages {
		if old.LanguageLevel(l.Name) != profile.LevelRank(l.Level) {
			add("language", fmt.Sprintf("Idioma %s: %s", l.Name, l.Level), "", l)
		}
	}
	haveEd := map[string]bool{}
	for _, e := range old.Education {
		haveEd[norm(e.Degree+e.Institution)] = true
	}
	for _, e := range nu.Education {
		if !haveEd[norm(e.Degree+e.Institution)] {
			add("education", "Nova formação: "+e.Degree+" — "+e.Institution, "", e)
		}
	}
	haveSum := map[string]bool{}
	for _, f := range old.Summary {
		haveSum[norm(f.Text)] = true
	}
	for _, f := range nu.Summary {
		if !haveSum[norm(f.Text)] {
			add("summary", "Nova frase de resumo: "+f.Text, "", f)
		}
	}
	return out
}

// ApplyDiff applies the selected diff items.
func ApplyDiff(p *profile.Profile, items []DiffItem) {
	for _, it := range items {
		switch it.Kind {
		case "experience":
			var e profile.Experience
			if json.Unmarshal(it.Payload, &e) == nil {
				e.ID = ""
				for i := range e.Bullets {
					e.Bullets[i].ID = ""
				}
				p.Experiences = append(p.Experiences, e)
			}
		case "bullet":
			var f profile.Fact
			if json.Unmarshal(it.Payload, &f) == nil {
				for i := range p.Experiences {
					if p.Experiences[i].ID == it.Target {
						f.ID = ""
						p.Experiences[i].Bullets = append(p.Experiences[i].Bullets, f)
					}
				}
			}
		case "end":
			var s string
			if json.Unmarshal(it.Payload, &s) == nil {
				for i := range p.Experiences {
					if p.Experiences[i].ID == it.Target {
						p.Experiences[i].End = s
					}
				}
			}
		case "project":
			var pr profile.Project
			if json.Unmarshal(it.Payload, &pr) == nil {
				pr.ID = ""
				for i := range pr.Facts {
					pr.Facts[i].ID = ""
				}
				p.Projects = append(p.Projects, pr)
			}
		case "skill":
			var s profile.Skill
			if json.Unmarshal(it.Payload, &s) == nil {
				p.Skills = append(p.Skills, s)
			}
		case "language":
			var l profile.Language
			if json.Unmarshal(it.Payload, &l) == nil {
				found := false
				for i := range p.Languages {
					if strings.EqualFold(p.Languages[i].Name, l.Name) {
						p.Languages[i].Level = l.Level
						found = true
					}
				}
				if !found {
					p.Languages = append(p.Languages, l)
				}
			}
		case "education":
			var e profile.Education
			if json.Unmarshal(it.Payload, &e) == nil {
				e.ID = ""
				p.Education = append(p.Education, e)
			}
		case "summary":
			var f profile.Fact
			if json.Unmarshal(it.Payload, &f) == nil {
				f.ID = ""
				p.Summary = append(p.Summary, f)
			}
		}
	}
	p.Normalize()
}
