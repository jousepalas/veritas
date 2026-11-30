package agents

import (
	"context"
	"fmt"
	"strings"
	"time"

	"veritas/internal/llm"
	"veritas/internal/rules"
	"veritas/internal/store"
)

// RegistrationLabels in Portuguese.
var RegistrationLabels = map[string]string{
	"nl_zzp":           "🇳🇱 ZZP inscrito na KVK",
	"nl_bv":            "🇳🇱 B.V. própria",
	"pt_independente":  "🇵🇹 Trabalhador independente (recibos verdes)",
	"pt_empresa":       "🇵🇹 Empresa (Lda./Unipessoal)",
	"br_mei":           "🇧🇷 MEI (CNPJ)",
	"br_me":            "🇧🇷 ME / Simples Nacional (CNPJ)",
	"ao_conta_propria": "🇦🇴 Trabalhador por conta própria",
	"other":            "Outro registo",
}

// RestrictionLabels in Portuguese.
var RestrictionLabels = map[string]string{
	"side_work_clause":  "Contrato atual tem cláusula de trabalho paralelo (nevenwerkzaamheden)",
	"non_solicitation":  "Cláusula de não-angariação de clientes (relatiebeding)",
	"non_compete":       "Cláusula de não-concorrência (concurrentiebeding)",
	"permit_conditions": "Autorização de residência com condições sobre trabalho independente",
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func hasPrefix(list []string, p string) bool {
	for _, x := range list {
		if strings.HasPrefix(x, p) {
			return true
		}
	}
	return false
}

// FiscalTags labels a job's contract compatibility with the user's status.
func FiscalTags(fs store.FiscalSettings, a *store.JobAnalysis) []store.Tag {
	var tags []store.Tag
	self := has(fs.Statuses, "self_employed") || len(fs.Registrations) > 0
	switch a.ContractType {
	case "b2b_contractor", "platform":
		if self {
			tags = append(tags, store.Tag{Level: "ok", Text: "Compatível: pode faturar como autónomo"})
		} else {
			tags = append(tags, store.Tag{Level: "warn", Text: "Exige faturar como empresa/autónomo — este perfil não tem registo"})
		}
		if a.CountryCode == "US" {
			tags = append(tags, store.Tag{Level: "info", Text: "Cliente nos EUA: contractors estrangeiros costumam preencher o formulário W-8BEN"})
		}
		if len(a.FalseFreelance) > 0 {
			tags = append(tags, store.Tag{Level: "warn", Text: "Parece emprego disfarçado de freelance: " + strings.Join(a.FalseFreelance, "; ")})
		}
	case "eor":
		tags = append(tags, store.Tag{Level: "info", Text: "Contratação via EOR (empregado através de entidade local)"})
	case "agency":
		tags = append(tags, store.Tag{Level: "info", Text: "Via agência de trabalho temporário"})
	}
	if has(fs.Restrictions, "side_work_clause") && (a.JobType == "gig" || a.JobType == "part_time" || a.ContractType == "b2b_contractor") {
		tags = append(tags, store.Tag{Level: "warn", Text: "O seu contrato tem cláusula de trabalho paralelo: verificar antes"})
	}
	if has(fs.Restrictions, "non_solicitation") && (a.ContractType == "b2b_contractor" || a.JobType == "gig") {
		tags = append(tags, store.Tag{Level: "warn", Text: "Atenção à cláusula de não-angariação se o cliente for do mesmo setor do empregador"})
	}
	return tags
}

// NetEstimate gives a rough net figure using the user's configured effective rate.
func NetEstimate(fs store.FiscalSettings, a *store.JobAnalysis, annual float64, ok bool) string {
	if !ok || annual <= 0 {
		return ""
	}
	key := "employee"
	if a.ContractType == "b2b_contractor" || a.ContractType == "platform" || a.JobType == "gig" {
		key = "self_employed"
	}
	rate, set := fs.EffectiveRates[key]
	if !set || rate <= 0 {
		return "Líquido: configure a taxa efetiva em Fiscal"
	}
	net := annual * (1 - rate)
	label := map[string]string{"employee": "como empregado", "self_employed": "como autónomo"}[key]
	return fmt.Sprintf("≈ €%.0f/ano líquido %s (estimativa com taxa efetiva %.0f%% — não é aconselhamento fiscal)", net, label, rate*100)
}

// Equivalence returns the hourly rate a self-employed person needs to match
// an employee gross salary, given explicit assumptions.
func Equivalence(fs store.FiscalSettings, employeeGross float64) (hourly float64, explain string) {
	hours := fs.BillableHours
	if hours <= 0 {
		hours = 1400
	}
	extras := fs.ExtrasPct
	if extras <= 0 {
		extras = 0.30
	}
	costs := fs.CostsYearEUR
	need := employeeGross*(1+extras) + costs
	hourly = need / hours
	explain = fmt.Sprintf("(€%.0f bruto × (1 + %.0f%% de férias, reforma, seguros e dias não faturáveis) + €%.0f de custos) ÷ %.0f horas faturáveis/ano", employeeGross, extras*100, costs, hours)
	return
}

const fichaSystem = `You write a short, plain-language "ficha de enquadramento" (fiscal/contractual orientation brief) in European Portuguese for a self-managed job-search tool.
Use ONLY the RULES BASE provided (official-source summaries) and the person's declared situation. If the rules base does not cover something, say "não detalhado na base de regras — confirmar com um contabilista". Never invent rates, thresholds or deadlines. Never give personalised investment or legal advice; this is orientation.
Structure (markdown):
**Ficha de enquadramento — Perfil "<name>"**
*Última verificação: <date>*
- Residência fiscal
- Atua como
- Como empregado (if applicable)
- Como autónomo (if applicable): registo, faturação, IVA/BTW em geral por tipo de cliente (nacional / UE / fora da UE), declaração anual
- Clientes no estrangeiro (tratados de dupla tributação em termos gerais)
- Pontos de atenção (restrictions declared, false self-employment risk, side-work clauses)
- Fontes (links from the rules base)
- ⚠️ Informação de orientação, não aconselhamento fiscal. Confirme com um contabilista.`

// GenerateFicha writes the fiscal brief.
func GenerateFicha(ctx context.Context, c llm.Client, name string, fs store.FiscalSettings) (string, error) {
	var regs, restr []string
	for _, r := range fs.Registrations {
		regs = append(regs, RegistrationLabels[r])
	}
	for _, r := range fs.Restrictions {
		restr = append(restr, RestrictionLabels[r])
	}
	countries := []string{fs.Residence}
	for _, r := range fs.Registrations {
		if len(r) >= 2 {
			countries = append(countries, strings.ToUpper(r[:2]))
		}
	}
	base := rules.ForCountries(countries)
	user := fmt.Sprintf("PROFILE NAME: %s\nDATE: %s\nTAX RESIDENCE: %s\nSTATUSES: %s\nREGISTRATIONS: %s\nRESTRICTIONS: %s\nNOTES: %s\n\nRULES BASE:\n%s",
		name, time.Now().Format("02/01/2006"), store.CountryName(fs.Residence), strings.Join(fs.Statuses, ", "), strings.Join(regs, "; "), strings.Join(restr, "; "), fs.Notes, base)
	return askText(ctx, c, "fiscal", fichaSystem, user)
}
