// Package testutil provides a deterministic fake LLM for tests.
package testutil

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"veritas/internal/llm"
)

// FakeLLM returns canned answers per agent and records prompts.
type FakeLLM struct {
	mu      sync.Mutex
	Prompts map[string][]string
}

// Complete implements llm.Client.
func (f *FakeLLM) Complete(ctx context.Context, req llm.Request) (string, error) {
	f.mu.Lock()
	if f.Prompts == nil {
		f.Prompts = map[string][]string{}
	}
	all := req.System
	for _, m := range req.Messages {
		all += "\n" + m.Content
	}
	f.Prompts[req.Agent] = append(f.Prompts[req.Agent], all)
	f.mu.Unlock()
	user := req.Messages[len(req.Messages)-1].Content
	switch req.Agent {
	case "extract":
		return `{"source_language":"en","profile":{
 "headlines":[{"text":"Senior Backend Engineer"}],
 "summary":[{"text":"Backend Developer with over 10 years of experience delivering scalable solutions using PHP (Laravel) and Node.js"},{"text":"Proven ability to lead technical teams"}],
 "experiences":[
  {"id":"E1","title":"Laravel Developer","company":"Elovate","city":"Rijswijk","country":"Netherlands","start":"2025-10","end":"","type":"full-time","bullets":[{"text":"Built asynchronous processing systems using RabbitMQ for scalable task execution"},{"text":"Integrated AI services (LLMs and image generation) to expand platform capabilities"},{"text":"Identified and resolved critical system bottlenecks, improving backend stability"}]},
  {"id":"E2","title":"Software Developer","company":"Bubty","city":"The Hague","country":"Netherlands","start":"2023-11","end":"2024-11","type":"full-time","bullets":[{"text":"Integrated TextKernel to standardize 2,000+ job titles and groups"},{"text":"Optimized database queries, reducing response time and memory usage"}]},
  {"id":"E3","title":"Medior Software Developer","company":"Success Factory B.V.","city":"Amsterdam","country":"Netherlands","start":"2020-09","end":"2022-12","type":"full-time","bullets":[{"text":"Maintained four concurrent production projects"}]}],
 "projects":[{"name":"AgentsLand","url":"https://agentsland.vercel.app/","description":"Intelligent agents that automate business workflows","stack":["Next.js"],"facts":[]}],
 "skills":[{"name":"Laravel","category":"Backend","evidence":["E1","E2"]},{"name":"RabbitMQ","category":"Messaging","evidence":["E1"]},{"name":"PHP","category":"Backend","evidence":["E1"]},{"name":"MySQL","category":"Databases","evidence":[]}],
 "education":[{"degree":"Bachelor in Information Systems","institution":"Universidade Estácio de Sá","year":"2016","status":"completed"}],
 "languages":[{"name":"Portuguese","level":"Native"},{"name":"English","level":"C1"},{"name":"Dutch","level":"A1"}]}}`, nil
	case "interview":
		if strings.Contains(req.System, "convert interview answers") {
			return `{"ops":[{"op":"replace_summary","target":"S1","text":"Backend Developer with 6+ years of experience delivering scalable solutions using PHP (Laravel) and Node.js","original":"não tenho experiência antes de 2018"},{"op":"mark_no_evidence","target":"S2"}]}`, nil
		}
		return `{"questions":[{"topic":"Escala","question":"Quantos pedidos por dia processa o sistema RabbitMQ?","context":"E1.B1"}]}`, nil
	case "analyze":
		return `{"summary":"Backend role on a Laravel platform.","country_code":"NL","city":"Amsterdam","remote_model":"hybrid","remote_restriction":"","job_type":"permanent","contract_type":"employment","seniority":"senior","must_have":["Laravel","PHP","RabbitMQ"],"nice_to_have":["Kubernetes"],"languages":[{"language":"English","level":"C1","required":true}],"visa_sponsorship":"unknown","work_auth_required":"","salary":{"min":60000,"max":75000,"currency":"EUR","period":"year"},"company_type":"scaleup","apply_email":"jobs@example.com","cover_letter_requested":true,"red_flags":[],"false_freelance_signals":[],"stack_score":85,"matched":["Laravel","PHP","RabbitMQ"],"missing":["Kubernetes"],"match_notes":"Strong match.","keywords":["Laravel","PHP","RabbitMQ","Kubernetes","REST"]}`, nil
	case "write":
		return `{"headline_id":"H1","summary":[{"text":"Backend developer with 6+ years building scalable Laravel and Node.js systems.","refs":["S1","COMPUTED.YEARS"]}],"highlights":[],
"experiences":[{"id":"E1","bullets":[{"text":"Built RabbitMQ-based asynchronous processing for scalable task execution","refs":["E1.B1"]},{"text":"Cut API latency by 40% by resolving critical bottlenecks","refs":["E1.B3"]},{"text":"Expert in Kubernetes orchestration","refs":["E1.B2"]}]},{"id":"E2","bullets":[{"text":"Standardised 2,000+ job titles by integrating TextKernel","refs":["E2.B1"]}]}],
"projects":[{"id":"P1","lines":[{"text":"Agent platform automating business workflows","refs":["P1"]}]}],"skills":["Laravel","RabbitMQ","Kubernetes","PHP"],"rationale":"Emphasised messaging."}`, nil
	case "letter":
		return `{"subject":"Application: Senior Backend Engineer","greeting":"Dear Hiring Team,","paragraphs":[{"text":"I am applying for the Senior Backend Engineer role at Acme.","refs":["JOB"]},{"text":"At Elovate I built RabbitMQ-based asynchronous processing.","refs":["E1.B1"]},{"text":"I led a team of 12 engineers.","refs":["E1"]}],"closing":"Kind regards,"}`, nil
	case "verify":
		// unsupported when the claim says "Expert" or a leadership claim
		var out []string
		for i := 1; i <= 60; i++ {
			key := fmt.Sprintf("\"c%d\"", i)
			if !strings.Contains(user, key) {
				continue
			}
			idx := strings.Index(user, key)
			seg := user[idx:]
			if j := strings.Index(seg[4:], "\"key\""); j > 0 {
				seg = seg[:j+4]
			}
			sup := !strings.Contains(seg, "Expert")
			out = append(out, fmt.Sprintf(`{"key":"c%d","supported":%v,"issue":"%s"}`, i, sup, map[bool]string{true: "", false: "adds expertise not in facts"}[sup]))
		}
		return `{"results":[` + strings.Join(out, ",") + `]}`, nil
	case "fiscal":
		return "**Ficha de enquadramento — Perfil \"Test\"**\n- Residência fiscal: Países Baixos\n- ⚠️ Informação de orientação, não aconselhamento fiscal.", nil
	case "business":
		if strings.Contains(req.System, "portfolio analyst") {
			return `{"summary":"Agent orchestration platform.","stack":["Go"],"facts":[{"text":"Implements a PM → Designer → Developer → Reviewer agent pipeline"}]}`, nil
		}
		if strings.Contains(req.System, "case study") {
			return `{"title":"Agent orchestration platform","problem":[{"text":"Teams needed to automate multi-step work.","refs":[]}],"solution":[{"text":"Implemented a PM → Designer → Developer → Reviewer agent pipeline.","refs":["A-x.F1"]}],"result":[{"text":"Delivered a working pipeline.","refs":[]}],"stack":["Go"]}`, nil
		}
		if strings.Contains(req.System, "qualify") {
			return `{"score":72,"notes":"- Bom encaixe"}`, nil
		}
		if strings.Contains(req.System, "strategist") {
			return `{"text":"## Posicionamento\n- IA para plataformas Laravel","offers":[{"name":"Diagnóstico de IA","type":"audit","description":"2 semanas","price_eur":2500,"duration":"2 semanas"}]}`, nil
		}
		return "ok", nil
	case "proposal":
		return `{"title":"AI workflow integration","context":[{"text":"Acme needs to automate support triage.","refs":["LEAD"]}],"approach":[{"text":"Start with a two-week diagnostic.","refs":[]}],"proof":[{"text":"Built RabbitMQ-based asynchronous processing at Elovate.","refs":["E1.B1"]}],"deliverables":["Audit report"],"timeline":"6 weeks","options":[{"name":"Essential","price_eur":2500,"billing":"fixed price","scope":"Audit"},{"name":"Recommended","price_eur":9000,"billing":"fixed price","scope":"Audit + build"},{"name":"Complete","price_eur":4000,"billing":"per month","scope":"Retainer"}],"risks":["Data access"],"next_steps":"Call next week"}`, nil
	}
	return `{}`, nil
}
