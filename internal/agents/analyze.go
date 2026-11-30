package agents

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"

	"veritas/internal/llm"
	"veritas/internal/profile"
	"veritas/internal/store"
)

const analyzeSystem = `You are a senior technical recruiter and job-posting analyst. Analyse the job posting (any language) and compare it with the candidate summary.
` + UntrustedNote + `
Return JSON (all text values in English, except keep company names as written):
{"summary":"2 sentences on the role",
 "country_code":"ISO-2 of where the job is based or the employer's country for remote roles; '' if worldwide",
 "city":"",
 "remote_model":"remote|hybrid|onsite",
 "remote_restriction":"e.g. 'US only', 'EU timezones', 'CET ±2h', or ''",
 "job_type":"permanent|contract|temporary|part_time|gig",
 "contract_type":"employment|eor|b2b_contractor|platform|agency|unknown",
 "seniority":"junior|medior|senior|lead|principal|unknown",
 "must_have":["skills/requirements explicitly required"],
 "nice_to_have":["optional ones"],
 "languages":[{"language":"Dutch","level":"C1","required":true}],
 "visa_sponsorship":"yes|no|unknown",
 "work_auth_required":"quote-like summary of any right-to-work requirement or ''",
 "salary":{"min":0,"max":0,"currency":"EUR","period":"year|month|day|hour"},
 "company_type":"startup|scaleup|enterprise|consultancy|agency|public|unknown",
 "apply_email":"email address to apply to, only if the posting explicitly says to apply by email, else ''",
 "cover_letter_requested":false,
 "duration_weeks":0, "hours_per_week":0, "start_immediate":false,
 "red_flags":["unrealistic requirements, unpaid trial work, requests for payment, etc."],
 "false_freelance_signals":["for freelance/contract roles: fixed hours, single client full-time, embedded in team, manager supervision, long indefinite duration"],
 "stack_score":0-100 (how well the candidate's REAL skills cover the must-haves; be strict),
 "matched":["requirements the candidate clearly has"],
 "missing":["requirements the candidate lacks"],
 "match_notes":"1-2 sentences, honest",
 "keywords":["10-20 ATS keywords from the posting"]}`

// CandidateSummary is a compact view of the profile for matching.
func CandidateSummary(p profile.Profile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Total experience: %d years\n", p.TotalYears())
	for _, h := range p.Headlines {
		fmt.Fprintf(&b, "Headline: %s\n", h.Text)
	}
	for _, e := range p.Experiences {
		if e.Hidden {
			continue
		}
		fmt.Fprintf(&b, "- %s @ %s (%s)\n", e.Title, e.Company, e.Period())
	}
	var sk []string
	for _, s := range p.Skills {
		sk = append(sk, s.Name)
	}
	fmt.Fprintf(&b, "Skills: %s\n", strings.Join(sk, ", "))
	var langs []string
	for _, l := range p.Languages {
		langs = append(langs, l.Name+" "+l.Level)
	}
	fmt.Fprintf(&b, "Languages: %s\n", strings.Join(langs, ", "))
	for _, pr := range p.Projects {
		fmt.Fprintf(&b, "Project: %s — %s [%s]\n", pr.Name, pr.Description, strings.Join(pr.Stack, ", "))
	}
	return b.String()
}

// AnalyzeJob runs the analyst agent.
func AnalyzeJob(ctx context.Context, c llm.Client, j *store.Job, p profile.Profile) (*store.JobAnalysis, error) {
	user := fmt.Sprintf("CANDIDATE:\n%s\nJOB (source %s):\nTitle: %s\nCompany: %s\nLocation: %s\nSalary: %s\nURL: %s\n%s",
		CandidateSummary(p), j.Source, j.Title, j.Company, j.Location, j.SalaryText, j.URL, Untrusted(j.Description, 12000))
	var a store.JobAnalysis
	if err := ask(ctx, c, "analyze", analyzeSystem, user, &a); err != nil {
		return nil, err
	}
	a.CountryCode = strings.ToUpper(strings.TrimSpace(a.CountryCode))
	if a.StackScore < 0 {
		a.StackScore = 0
	}
	if a.StackScore > 100 {
		a.StackScore = 100
	}
	return &a, nil
}

// ---------- Deterministic pre-filter ----------

var wordRe = regexp.MustCompile(`[a-z0-9+#.]+`)

// PreScore is a cheap relevance score (0..100) used before spending LLM calls.
func PreScore(j *store.Job, p profile.Profile, keywords []string) float64 {
	text := strings.ToLower(j.Title + " " + j.Title + " " + j.Description)
	words := map[string]bool{}
	for _, w := range wordRe.FindAllString(text, -1) {
		words[strings.Trim(w, ".")] = true
	}
	hits, total := 0.0, 0.0
	check := func(term string, weight float64) {
		t := strings.ToLower(strings.TrimSpace(term))
		if t == "" {
			return
		}
		total += weight
		if strings.Contains(t, " ") || strings.ContainsAny(t, ".#+") {
			if strings.Contains(text, t) {
				hits += weight
			}
		} else if words[t] {
			hits += weight
		}
	}
	for _, k := range keywords {
		check(k, 3)
	}
	for _, s := range p.Skills {
		check(s.Name, 1)
	}
	if total == 0 {
		return 50
	}
	// normalise: a handful of hits is already a good signal
	score := math.Min(100, hits/math.Min(total, 12)*100)
	title := strings.ToLower(j.Title)
	for _, k := range keywords {
		if k != "" && strings.Contains(title, strings.ToLower(k)) {
			score = math.Min(100, score+20)
			break
		}
	}
	return math.Round(score)
}

var (
	dutchReq  = regexp.MustCompile(`(?i)(vloeiend nederlands|nederlands(e)? (taal )?(is )?(vereist|een must)|fluent (in )?dutch|dutch (is )?(required|mandatory|a must)|native dutch|beheersing van de nederlandse taal)`)
	germanReq = regexp.MustCompile(`(?i)(fließend deutsch|sehr gute deutschkenntnisse|fluent (in )?german|german (is )?(required|mandatory))`)
	frenchReq = regexp.MustCompile(`(?i)(fluent (in )?french|french (is )?(required|mandatory)|français courant)`)
	arabicReq = regexp.MustCompile(`(?i)(fluent (in )?arabic|arabic (is )?(required|mandatory))`)
	usOnly    = regexp.MustCompile(`(?i)(us[- ]only|usa only|united states only|must (be )?(located|based|reside) in the (us|usa|united states)|authorized to work in the (us|united states)|us citizens? only|green card)`)
	noSponsor = regexp.MustCompile(`(?i)(no (visa )?sponsorship|not able to sponsor|unable to sponsor|cannot sponsor|without (the need for )?sponsorship)`)
)

// QuickFlags detects obvious blockers without an LLM.
func QuickFlags(j *store.Job, p profile.Profile) []string {
	var out []string
	d := j.Title + " " + j.Description
	if dutchReq.MatchString(d) && p.LanguageLevel("dutch") < 4 {
		out = append(out, "Exige holandês fluente")
	}
	if germanReq.MatchString(d) && p.LanguageLevel("german") < 4 {
		out = append(out, "Exige alemão fluente")
	}
	if frenchReq.MatchString(d) && p.LanguageLevel("french") < 4 {
		out = append(out, "Exige francês fluente")
	}
	if arabicReq.MatchString(d) && p.LanguageLevel("arabic") < 4 {
		out = append(out, "Exige árabe fluente")
	}
	return out
}

// ---------- Scoring ----------

// AnnualEUR converts a salary to annual EUR (midpoint).
func AnnualEUR(s store.Salary, rates map[string]float64) (float64, bool) {
	if s.Min <= 0 && s.Max <= 0 {
		return 0, false
	}
	v := s.Max
	if s.Min > 0 && s.Max > 0 {
		v = (s.Min + s.Max) / 2
	} else if s.Min > 0 {
		v = s.Min
	}
	cur := strings.ToUpper(s.Currency)
	if cur == "" {
		cur = "EUR"
	}
	r, ok := rates[cur]
	if !ok {
		return 0, false
	}
	switch s.Period {
	case "month":
		v *= 12
	case "day":
		v *= 220
	case "hour":
		v *= 1760
	}
	return v * r, true
}

// ScoreInput bundles what scoring needs.
type ScoreInput struct {
	Cfg     store.ProfileConfig
	Fiscal  store.FiscalSettings
	Rates   map[string]float64
	Profile profile.Profile
}

// ScoreJob computes the explained score, tags and hard filters.
func ScoreJob(in ScoreInput, j *store.Job) {
	a := j.Analysis
	cfg := in.Cfg
	w := cfg.Weights
	var notes, reasons []string
	var tags []store.Tag
	sc := &store.Score{}

	if a == nil {
		return
	}
	// --- group by analysed country
	if a.CountryCode != "" {
		j.Country = a.CountryCode
	}
	if a.RemoteModel == "remote" && (a.CountryCode == "" || a.RemoteRestriction == "") && j.Country == "" {
		j.Group = cfg.GroupFor("")
	} else {
		j.Group = cfg.GroupFor(j.Country)
	}
	if a.JobType != "" {
		j.JobType = a.JobType
	}

	// --- hard filters
	for _, l := range a.Languages {
		if !l.Required || strings.EqualFold(l.Language, "english") {
			continue
		}
		need := profile.LevelRank(l.Level)
		if need == 0 {
			need = 4
		}
		have := in.Profile.LanguageLevel(l.Language)
		if have < need {
			reasons = append(reasons, fmt.Sprintf("Idioma obrigatório: %s %s (tem %s)", l.Language, l.Level, levelName(have)))
		}
	}
	if jt := a.JobType; jt != "" && !cfg.JobTypes[jt] {
		reasons = append(reasons, "Tipo de trabalho desativado nas preferências: "+jt)
	}
	auth := cfg.WorkAuth[j.Country]
	if j.Country != "" && auth == "sponsorship" && (a.VisaSponsorship == "no" || noSponsor.MatchString(j.Description)) {
		reasons = append(reasons, "Precisa de visto em "+store.CountryName(j.Country)+" e a vaga não patrocina")
	}
	if rr := strings.ToLower(a.RemoteRestriction); rr != "" {
		if (strings.Contains(rr, "us only") || strings.Contains(rr, "united states") || strings.Contains(rr, "usa")) && cfg.WorkAuth["US"] != "allowed" {
			reasons = append(reasons, "Falso remoto: "+a.RemoteRestriction)
		}
	}
	if usOnly.MatchString(j.Description) && cfg.WorkAuth["US"] != "allowed" && (j.Country == "US" || j.Country == "") {
		reasons = append(reasons, "Exige autorização de trabalho nos EUA")
	}
	annual, haveSalary := AnnualEUR(a.Salary, in.Rates)
	if !haveSalary {
		annual, haveSalary = AnnualEUR(j.Salary, in.Rates)
	}
	isHourly := a.Salary.Period == "hour" || a.Salary.Period == "day" || a.JobType == "gig" || a.JobType == "temporary"
	if min := cfg.MinSalaryEUR[j.Group]; haveSalary && min > 0 && !isHourly {
		maxAnnual, _ := AnnualEUR(store.Salary{Max: math.Max(a.Salary.Max, a.Salary.Min), Currency: a.Salary.Currency, Period: a.Salary.Period}, in.Rates)
		if maxAnnual > 0 && maxAnnual < min {
			reasons = append(reasons, fmt.Sprintf("Salário abaixo do mínimo (≈ €%.0f/ano < €%.0f)", maxAnnual, min))
		}
	}
	for _, f := range QuickFlags(j, in.Profile) {
		dup := false
		for _, r := range reasons {
			if strings.Contains(r, "Idioma") {
				dup = true
			}
		}
		if !dup {
			reasons = append(reasons, f)
		}
	}

	// --- stack
	sc.Stack = round1(a.StackScore / 100 * w.Stack)
	if len(a.Missing) > 0 {
		notes = append(notes, "Falta: "+strings.Join(a.Missing, ", "))
	}
	// --- salary
	sal := 0.5
	if isHourly {
		hourly := 0.0
		if haveSalary {
			hourly = annual / 1760
		}
		if hourly > 0 && cfg.MinHourlyEUR > 0 {
			switch {
			case hourly >= cfg.MinHourlyEUR*1.3:
				sal = 1
			case hourly >= cfg.MinHourlyEUR:
				sal = 0.75
			default:
				sal = 0.1
				notes = append(notes, fmt.Sprintf("Tarifa ≈ €%.0f/h abaixo do mínimo €%.0f/h", hourly, cfg.MinHourlyEUR))
			}
		} else if hourly > 0 {
			sal = 0.6
		}
		if hourly > 0 {
			notes = append(notes, fmt.Sprintf("Tarifa ≈ €%.0f/h", hourly))
		}
	} else if haveSalary {
		min := cfg.MinSalaryEUR[j.Group]
		switch {
		case min <= 0:
			sal = 0.6
		case annual >= min*1.3:
			sal = 1
		case annual >= min:
			sal = 0.75
		default:
			sal = 0.15
		}
		notes = append(notes, fmt.Sprintf("Salário ≈ €%.0f/ano bruto", annual))
	} else {
		notes = append(notes, "Salário não indicado (pontuação neutra)")
	}
	sc.Salary = round1(sal * w.Salary)
	// --- remote
	rp := cfg.RemotePref[a.RemoteModel]
	if a.RemoteModel == "" {
		rp = 0.5
	}
	sc.Remote = round1(rp * w.Remote)
	// --- country priority
	rank := cfg.GroupRank(j.Group)
	n := len(cfg.CountryOrder)
	cs := 0.5
	if n > 1 && rank < n {
		cs = 1 - float64(rank)/float64(n)
	}
	sc.Country = round1(cs * w.Country)
	// --- company type
	cp := 0.5
	switch cfg.CompanyPrefs[a.CompanyType] {
	case 1:
		cp = 1
	case -1:
		cp = 0
	}
	sc.Company = round1(cp * w.Company)

	total := sc.Stack + sc.Salary + sc.Remote + sc.Country + sc.Company
	sum := w.Stack + w.Salary + w.Remote + w.Country + w.Company
	if sum > 0 {
		total = total / sum * 100
	}
	if cfg.HolidayMode && (a.JobType == "temporary" || a.JobType == "gig" || a.JobType == "part_time") {
		bonus := 5.0
		if a.StartImmediate {
			bonus = 10
		}
		total += bonus
		notes = append(notes, "Modo férias: prioridade a trabalhos curtos")
	}
	sc.Total = math.Round(math.Min(100, total))

	// --- tags
	if a.RemoteModel != "" {
		tags = append(tags, store.Tag{Level: "info", Text: map[string]string{"remote": "Remoto", "hybrid": "Híbrido", "onsite": "Presencial"}[a.RemoteModel]})
	}
	if a.RemoteRestriction != "" {
		tags = append(tags, store.Tag{Level: "warn", Text: "Restrição: " + a.RemoteRestriction})
	}
	if a.VisaSponsorship == "yes" {
		tags = append(tags, store.Tag{Level: "ok", Text: "Patrocina visto"})
	}
	if auth == "" && j.Country != "" && a.WorkAuthRequired != "" {
		tags = append(tags, store.Tag{Level: "warn", Text: "Autorização de trabalho em " + store.CountryName(j.Country) + ": defina em Preferências"})
	}
	for _, rf := range a.RedFlags {
		tags = append(tags, store.Tag{Level: "bad", Text: "Alerta: " + rf})
	}
	tags = append(tags, FiscalTags(in.Fiscal, a)...)
	sc.Net = NetEstimate(in.Fiscal, a, annual, haveSalary)
	sc.Notes = notes
	j.Score = sc
	j.Tags = tags
	j.Filtered = len(reasons) > 0
	j.FilterReasons = reasons
}

func levelName(r int) string {
	names := []string{"nenhum", "A1", "A2", "B1", "B2", "C1", "C2", "nativo"}
	if r >= 0 && r < len(names) {
		return names[r]
	}
	return "?"
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
