package render

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"veritas/internal/profile"
	"veritas/internal/store"
	"veritas/internal/vault"
)

func sample() (profile.Profile, *store.CVDoc, *store.LetterDoc) {
	p := profile.Profile{
		Headlines: []profile.Headline{{ID: "H1", Text: "Senior Backend Engineer"}},
		Experiences: []profile.Experience{
			{ID: "E1", Title: "Laravel Developer", Company: "Elovate", City: "Rijswijk", Country: "Netherlands", Start: "2025-10"},
			{ID: "E2", Title: "Software Developer", Company: "Bubty", City: "The Hague", Country: "Netherlands", Start: "2023-11", End: "2024-11"},
			{ID: "E3", Title: "Application Manager", Company: "Bike Labyrinth", City: "The Hague", Country: "Netherlands", Start: "2023-01", End: "2023-08"},
			{ID: "E4", Title: "Medior Software Developer", Company: "Success Factory B.V.", City: "Amsterdam", Country: "Netherlands", Start: "2020-09", End: "2022-12"},
		},
		Projects: []profile.Project{{ID: "P1", Name: "AgentsLand", URL: "https://agentsland.vercel.app/", Stack: []string{"Next.js", "LLMs"}}, {ID: "P2", Name: "AI Pipeline Platform", URL: "https://meusite-lemon-zeta.vercel.app/", Stack: []string{"Multi-agent"}}},
		Skills: []profile.Skill{{Name: "PHP", Category: "Backend"}, {Name: "Laravel", Category: "Backend"}, {Name: "Node.js", Category: "Backend"}, {Name: "TypeScript", Category: "Backend"},
			{Name: "MySQL", Category: "Databases & Messaging"}, {Name: "PostgreSQL", Category: "Databases & Messaging"}, {Name: "RabbitMQ", Category: "Databases & Messaging"}, {Name: "Redis", Category: "Databases & Messaging"},
			{Name: "OpenAI API", Category: "AI & Integration"}, {Name: "LLMs", Category: "AI & Integration"}, {Name: "Docker", Category: "Cloud & DevOps"}, {Name: "AWS", Category: "Cloud & DevOps"}, {Name: "PHPUnit", Category: "Testing"}},
		Education: []profile.Education{{Degree: "Bachelor in Information Systems", Institution: "Universidade Estácio de Sá, Rio de Janeiro", Year: "2016", Status: "completed"}, {Degree: "MBA in Computer Engineering", Institution: "UFRJ", Year: "2017", Status: "incomplete"}},
		Languages: []profile.Language{{Name: "Portuguese", Level: "Native"}, {Name: "Spanish", Level: "C1"}, {Name: "English", Level: "C1"}, {Name: "Dutch", Level: "A1"}},
	}
	c := func(t string) store.Claim { return store.Claim{Text: t, Status: "ok"} }
	cv := &store.CVDoc{Headline: "Senior Backend Engineer",
		Summary:    []store.Claim{c("Backend developer with 6+ years building scalable PHP (Laravel) and Node.js systems, specialised in database optimisation, asynchronous messaging and AI integrations.")},
		Highlights: []store.Claim{c("Standardised 2,000+ job titles and groups by integrating TextKernel"), c("Built RabbitMQ-based asynchronous processing for scalable task execution"), c("Integrated LLMs and image generation into a production platform"), c("Maintained four concurrent production projects")},
		Experiences: []store.CVExp{
			{ID: "E1", Bullets: []store.Claim{c("Designed and implemented AI-powered workflows automating client operations"), c("Built asynchronous processing systems using RabbitMQ for scalable task execution"), c("Integrated AI services (LLMs and image generation) to expand platform capabilities"), c("Developed flexible configuration systems for dynamic model selection")}},
			{ID: "E2", Bullets: []store.Claim{c("Developed REST APIs, Eloquent models and services in PHP Laravel"), c("Integrated TextKernel to standardise 2,000+ job titles and groups"), c("Used OpenAI for automated job description generation"), c("Optimised database queries, reducing response time and memory usage")}},
			{ID: "E3", Bullets: []store.Claim{c("Developed the “Mijn Bike” platform with Next.js, tRPC and Prisma"), c("Built a custom email system with Node.js and MySQL")}},
			{ID: "E4", Bullets: []store.Claim{c("Developed the TicketFactory sales platform in CakePHP"), c("Maintained four concurrent production projects")}},
		},
		Projects: []store.CVProj{{ID: "P1", Lines: []store.Claim{c("Intelligent agents that automate business workflows and decisions.")}}, {ID: "P2", Lines: []store.Claim{c("Multi-agent PM → Designer → Developer → Reviewer pipeline with user-provided APIs.")}}},
		Skills:   []string{"Laravel", "PHP", "RabbitMQ", "MySQL", "PostgreSQL", "Redis", "Node.js", "TypeScript", "OpenAI API", "LLMs", "Docker", "AWS", "PHPUnit"},
	}
	l := &store.LetterDoc{Kind: "letter", Subject: "Senior Backend Engineer", Greeting: "Dear Hiring Team,", Closing: "Kind regards,",
		Paragraphs: []store.Claim{c("I am applying for the Senior Backend Engineer role at Acme."), c("At Elovate I built RabbitMQ-based asynchronous processing and integrated LLMs into a production platform; at Bubty I standardised 2,000+ job titles with TextKernel."), c("I would welcome the chance to discuss how this experience fits your team.")}}
	return p, cv, l
}

func TestRenderTemplates(t *testing.T) {
	out := os.Getenv("VERITAS_PREVIEW")
	if out == "" {
		out = t.TempDir()
	}
	p, cv, l := sample()
	per := vault.Personal{Name: "Josemar Hugo Fortes Pereira", Email: "jobs@example.com", Phone: "+31 6 0000 0000", LinkedIn: "https://www.linkedin.com/in/example/", GitHub: "https://github.com/example", Website: "https://example.nl", City: "Rotterdam", Country: "Netherlands", Age: 35}
	for _, tpl := range []string{"minimal", "sidebar", "impact"} {
		g := store.GenConfig{Template: tpl, Variant: "intl", Pages: 2, ShowAge: tpl == "impact"}
		v := Build(p, cv, nil, per, g, "", nil)
		html, err := HTML("cv-"+tpl, v)
		if err != nil {
			t.Fatal(err)
		}
		hp := filepath.Join(out, tpl+".html")
		os.WriteFile(hp, html, 0o644)
		if ChromePath() != "" {
			if err := PDF(context.Background(), hp, filepath.Join(out, tpl+".pdf")); err != nil {
				t.Fatal(err)
			}
		}
	}
	v := Build(p, nil, l, per, store.GenConfig{Variant: "intl"}, "", &store.Job{Company: "Acme"})
	html, err := HTML("letter", v)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(out, "letter.html"), html, 0o644)
	if ChromePath() != "" {
		if err := PDF(context.Background(), filepath.Join(out, "letter.html"), filepath.Join(out, "letter.pdf")); err != nil {
			t.Fatal(err)
		}
	}
}
