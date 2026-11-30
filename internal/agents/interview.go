package agents

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"veritas/internal/llm"
	"veritas/internal/profile"
	"veritas/internal/store"
)

var leadEvidenceRe = regexp.MustCompile(`(?i)\b(led|lead|leading|managed|managing|mentor|mentored|mentoring|coordinated|supervised|head of|team lead)\b`)

// AutoFlag marks summary claims that the dated facts contradict as "no
// evidence", so they can never be cited until the user confirms them in the
// interview: years of experience above the computed total, and leadership
// claims with no supporting bullet anywhere.
func AutoFlag(p *profile.Profile) []string {
	var log []string
	years := p.TotalYears()
	leadEvidence := false
	for _, e := range p.Experiences {
		for _, b := range e.Bullets {
			if leadEvidenceRe.MatchString(b.Text) {
				leadEvidence = true
			}
		}
	}
	for i := range p.Summary {
		f := &p.Summary[i]
		if f.NoEvid {
			continue
		}
		low := strings.ToLower(f.Text)
		if strings.Contains(low, "year") && years > 0 {
			for _, n := range Numbers(f.Text) {
				var v int
				fmt.Sscanf(n, "%d", &v)
				if v > years+1 {
					f.NoEvid = true
					log = append(log, fmt.Sprintf("Sem evidência até confirmar: \"%s\" (as datas somam ~%d anos)", f.Text, years))
				}
			}
		}
		if !f.NoEvid && leadEvidenceRe.MatchString(f.Text) && !leadEvidence {
			f.NoEvid = true
			log = append(log, "Sem evidência até confirmar: \""+f.Text+"\" (nenhuma experiência mostra liderança)")
		}
	}
	return log
}

// Findings are deterministic checks run before the interview.
func Findings(p profile.Profile) []store.Question {
	var qs []store.Question
	add := func(topic, q, ctx string) {
		qs = append(qs, store.Question{Topic: topic, Question: q, Context: ctx})
	}
	years := p.TotalYears()
	for _, f := range p.Summary {
		for _, n := range Numbers(f.Text) {
			var v int
			fmt.Sscanf(n, "%d", &v)
			if strings.Contains(strings.ToLower(f.Text), "year") && v > years && years > 0 {
				add("Anos de experiência", fmt.Sprintf("O resumo diz \"%s\", mas as experiências registadas somam cerca de %d anos. Há experiência anterior (estágios, freelance, projetos) que não está no CV? Se sim, descreva cargo, empresa e datas. Se não, o sistema passará a usar \"%d+ years\".", f.Text, years, years), f.ID)
			}
		}
		low := strings.ToLower(f.Text)
		if strings.Contains(low, "lead") || strings.Contains(low, "manag") || strings.Contains(low, "mentor") {
			add("Liderança", fmt.Sprintf("O resumo afirma \"%s\". Em que empresa e como? Quantas pessoas, que tipo de liderança (formal, técnica, mentoria)? Sem um exemplo concreto, esta frase fica marcada como \"sem evidência\".", f.Text), f.ID)
		}
	}
	// gaps between jobs
	exps := append([]profile.Experience(nil), p.Experiences...)
	sort.Slice(exps, func(i, j int) bool { return exps[i].Start < exps[j].Start })
	for i := 1; i < len(exps); i++ {
		prevEnd, err1 := time.Parse("2006-01", exps[i-1].End)
		nextStart, err2 := time.Parse("2006-01", exps[i].Start)
		if err1 == nil && err2 == nil {
			months := (nextStart.Year()-prevEnd.Year())*12 + int(nextStart.Month()-prevEnd.Month())
			if months >= 6 {
				add("Período sem registo", fmt.Sprintf("Entre %s e %s (%d meses) não há registo. Houve freelance, projetos próprios, estudos, cuidados familiares ou outra coisa que queira registar? (Pode deixar em branco.)", prevEnd.Format("Jan 2006"), nextStart.Format("Jan 2006"), months), exps[i].ID)
			}
		}
	}
	// bullets without numbers, ask for metrics on the most important ones
	asked := 0
	for _, e := range p.Experiences {
		for _, b := range e.Bullets {
			low := strings.ToLower(b.Text)
			if len(Numbers(b.Text)) == 0 && (strings.Contains(low, "optimi") || strings.Contains(low, "reduc") || strings.Contains(low, "improv") || strings.Contains(low, "increas") || strings.Contains(low, "scal") || strings.Contains(low, "automat")) {
				add("Métricas", fmt.Sprintf("Em %s: \"%s\". Tem algum número real para isto (ex.: de 800 ms para 200 ms, -40%% de custos, X utilizadores, Y pedidos/dia)? Se não tiver, deixe em branco — nunca inventamos números.", e.Company, b.Text), b.ID)
				asked++
			}
			if asked >= 6 {
				break
			}
		}
	}
	for _, pr := range p.Projects {
		if pr.Role == "" || pr.Status == "" || pr.Kind == "" {
			add("Projeto", fmt.Sprintf("Projeto \"%s\": é o único autor? Está em produção, é protótipo ou foi descontinuado? É produto próprio ou trabalho para cliente? Tem utilizadores/clientes reais?", pr.Name), pr.ID)
		}
	}
	return qs
}

const interviewSystem = `You help build a TRUTHFUL master profile. Given the profile facts and a list of issues already detected, write additional short interview questions (in Portuguese, addressed with "você") that would let the candidate add real, specific evidence: metrics, scope, responsibilities, outcomes, technologies actually used. Do not suggest answers. Do not repeat the issues already listed. Max 6 questions.
Return JSON: {"questions":[{"topic":"short topic in Portuguese","question":"…","context":"related fact ID or empty"}]}`

// InterviewQuestions combines deterministic findings with LLM questions.
func InterviewQuestions(ctx context.Context, c llm.Client, p profile.Profile) ([]store.Question, error) {
	qs := Findings(p)
	var known []string
	for _, q := range qs {
		known = append(known, q.Question)
	}
	var out struct {
		Questions []store.Question `json:"questions"`
	}
	user := "FACTS:\n" + p.FactsForPrompt() + "\nISSUES ALREADY ASKED:\n" + bullets(known)
	if err := ask(ctx, c, "interview", interviewSystem, user, &out); err == nil {
		qs = append(qs, out.Questions...)
	}
	now := time.Now()
	for i := range qs {
		qs[i].ID = fmt.Sprintf("Q%d-%d", now.Unix(), i+1)
		qs[i].Status = "open"
		qs[i].CreatedAt = now
	}
	return qs, nil
}

const applySystem = `You convert interview answers into profile updates. The answers are the candidate's own words (often Portuguese) and are TRUE; translate them faithfully to English. Do not exaggerate or add anything beyond what the answer says. If an answer is empty, vague, or says "no"/"não", produce no change for it.
Operations:
- "add_bullet": add a new fact to an experience (target = experience ID like E2).
- "replace_bullet": rewrite an existing bullet to include specifics the candidate gave (target = bullet ID like E2.B3). Keep everything that was already true.
- "add_project_fact": add a fact to a project (target = project ID).
- "set_project": set project metadata (target = project ID, fields role/status/kind in English: role one of "sole author","co-author","client work","contributor"; status one of "live","prototype","discontinued"; kind one of "own product","client","community").
- "replace_summary": rewrite a summary fact so it is supported (target = summary ID, e.g. replace "over 10 years" with "8+ years" if the candidate confirms no earlier experience).
- "mark_no_evidence": the candidate could not support a summary claim (target = summary ID).
- "add_experience": a new role the candidate described (fields title, company, city, country, start YYYY-MM, end YYYY-MM or "", type, bullets as strings).
- "add_extra": any other true fact (e.g. what they did during a gap).
Return JSON: {"ops":[{"op":"…","target":"…","text":"English text","original":"answer excerpt","role":"","status":"","kind":"","experience":{…}}]}`

type applyOp struct {
	Op         string `json:"op"`
	Target     string `json:"target"`
	Text       string `json:"text"`
	Original   string `json:"original"`
	Role       string `json:"role"`
	Status     string `json:"status"`
	Kind       string `json:"kind"`
	Experience *struct {
		Title   string   `json:"title"`
		Company string   `json:"company"`
		City    string   `json:"city"`
		Country string   `json:"country"`
		Start   string   `json:"start"`
		End     string   `json:"end"`
		Type    string   `json:"type"`
		Bullets []string `json:"bullets"`
	} `json:"experience"`
}

// ApplyAnswers turns answered questions into profile changes and returns a log.
func ApplyAnswers(ctx context.Context, c llm.Client, p *profile.Profile, qs []store.Question) ([]string, error) {
	var qa strings.Builder
	n := 0
	for _, q := range qs {
		if q.Status != "answered" || strings.TrimSpace(q.Answer) == "" {
			continue
		}
		n++
		fmt.Fprintf(&qa, "QUESTION (context %s): %s\nANSWER: %s\n\n", q.Context, q.Question, q.Answer)
	}
	if n == 0 {
		return nil, nil
	}
	var out struct {
		Ops []applyOp `json:"ops"`
	}
	user := "PROFILE FACTS:\n" + p.FactsForPrompt() + "\n\nQ&A:\n" + qa.String()
	if err := ask(ctx, c, "interview", applySystem, user, &out); err != nil {
		return nil, err
	}
	var log []string
	for _, op := range out.Ops {
		switch op.Op {
		case "add_bullet":
			for i := range p.Experiences {
				if p.Experiences[i].ID == op.Target {
					p.Experiences[i].Bullets = append(p.Experiences[i].Bullets, profile.Fact{Text: op.Text, Original: op.Original, Source: "interview"})
					log = append(log, "Novo ponto em "+p.Experiences[i].Company+": "+op.Text)
				}
			}
		case "replace_bullet":
			for i := range p.Experiences {
				for j := range p.Experiences[i].Bullets {
					if p.Experiences[i].Bullets[j].ID == op.Target {
						p.Experiences[i].Bullets[j].Text = op.Text
						p.Experiences[i].Bullets[j].Original = joinNonEmpty(" | ", p.Experiences[i].Bullets[j].Original, op.Original)
						p.Experiences[i].Bullets[j].Source = "interview"
						log = append(log, "Atualizado: "+op.Text)
					}
				}
			}
		case "add_project_fact":
			for i := range p.Projects {
				if p.Projects[i].ID == op.Target {
					p.Projects[i].Facts = append(p.Projects[i].Facts, profile.Fact{Text: op.Text, Original: op.Original, Source: "interview"})
					log = append(log, "Projeto "+p.Projects[i].Name+": "+op.Text)
				}
			}
		case "set_project":
			for i := range p.Projects {
				if p.Projects[i].ID == op.Target {
					if op.Role != "" {
						p.Projects[i].Role = op.Role
					}
					if op.Status != "" {
						p.Projects[i].Status = op.Status
					}
					if op.Kind != "" {
						p.Projects[i].Kind = op.Kind
					}
					log = append(log, "Projeto "+p.Projects[i].Name+" atualizado")
				}
			}
		case "replace_summary":
			for i := range p.Summary {
				if p.Summary[i].ID == op.Target {
					log = append(log, fmt.Sprintf("Resumo: \"%s\" → \"%s\"", p.Summary[i].Text, op.Text))
					p.Summary[i].Text = op.Text
					p.Summary[i].Source = "interview"
					p.Summary[i].NoEvid = false
				}
			}
		case "mark_no_evidence":
			for i := range p.Summary {
				if p.Summary[i].ID == op.Target {
					p.Summary[i].NoEvid = true
					log = append(log, "Sem evidência (não será usado): "+p.Summary[i].Text)
				}
			}
		case "add_experience":
			if op.Experience != nil {
				e := profile.Experience{Title: op.Experience.Title, Company: op.Experience.Company, City: op.Experience.City, Country: op.Experience.Country, Start: op.Experience.Start, End: op.Experience.End, Type: op.Experience.Type}
				for _, b := range op.Experience.Bullets {
					e.Bullets = append(e.Bullets, profile.Fact{Text: b, Source: "interview"})
				}
				p.Experiences = append(p.Experiences, e)
				log = append(log, "Nova experiência: "+e.Title+" @ "+e.Company)
			}
		case "add_extra":
			p.AddExtraFact(op.Text, op.Original, "interview")
			log = append(log, "Novo fato: "+op.Text)
		}
	}
	p.Normalize()
	return log, nil
}
