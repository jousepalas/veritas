package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"veritas/internal/render"
	"veritas/internal/store"
	"veritas/internal/vault"
)

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /{$}", s.index)
	m.HandleFunc("GET /new", s.newProfileForm)
	m.HandleFunc("POST /new", s.newProfile)
	m.HandleFunc("GET /settings", s.settings)
	m.HandleFunc("POST /settings", s.saveSettings)
	m.HandleFunc("POST /settings/test/{prov}", s.testProvider)
	m.HandleFunc("GET /help", func(w http.ResponseWriter, r *http.Request) { s.render(w, r, "help", nil) })
	m.HandleFunc("GET /t/{id}", s.taskPage)
	m.HandleFunc("GET /t/{id}/json", s.taskJSON)
	m.HandleFunc("POST /t/{id}/cancel", s.taskCancel)
	m.HandleFunc("GET /oauth/callback", s.oauthCallback)

	m.HandleFunc("GET /p/{pid}", s.dashboard)
	m.HandleFunc("GET /p/{pid}/unlock", s.unlockForm)
	m.HandleFunc("POST /p/{pid}/unlock", s.unlock)
	m.HandleFunc("POST /p/{pid}/lock", s.lock)
	m.HandleFunc("POST /p/{pid}/delete", s.deleteProfile)

	// onboarding & profile
	m.HandleFunc("GET /p/{pid}/onboarding", s.onboarding)
	m.HandleFunc("POST /p/{pid}/me", s.saveMe)
	m.HandleFunc("GET /p/{pid}/me", s.me)
	m.HandleFunc("POST /p/{pid}/upload", s.upload)
	m.HandleFunc("GET /p/{pid}/onboarding/interview", s.interview)
	m.HandleFunc("POST /p/{pid}/onboarding/interview", s.saveInterview)
	m.HandleFunc("GET /p/{pid}/profile", s.profilePage)
	m.HandleFunc("POST /p/{pid}/profile", s.saveProfile)
	m.HandleFunc("POST /p/{pid}/profile/json", s.saveProfileJSON)
	m.HandleFunc("POST /p/{pid}/profile/confirm", s.confirmProfile)
	m.HandleFunc("POST /p/{pid}/profile/restore", s.restoreVersion)
	m.HandleFunc("GET /p/{pid}/profile/diff", s.diffPage)
	m.HandleFunc("POST /p/{pid}/profile/diff", s.applyDiff)
	m.HandleFunc("POST /p/{pid}/photo", s.photo)
	m.HandleFunc("GET /p/{pid}/photo", s.photoGet)
	m.HandleFunc("POST /p/{pid}/pin", s.setPIN)
	m.HandleFunc("GET /p/{pid}/gmail/connect", s.gmailConnect)
	m.HandleFunc("POST /p/{pid}/gmail/disconnect", s.gmailDisconnect)

	// preferences & jobs
	m.HandleFunc("GET /p/{pid}/prefs", s.prefs)
	m.HandleFunc("POST /p/{pid}/prefs", s.savePrefs)
	m.HandleFunc("POST /p/{pid}/prefs/quick", s.quickPref)
	m.HandleFunc("GET /p/{pid}/jobs", s.jobs)
	m.HandleFunc("POST /p/{pid}/jobs/discover", s.discover)
	m.HandleFunc("GET /p/{pid}/jobs/add", s.addJobForm)
	m.HandleFunc("POST /p/{pid}/jobs/add", s.addJob)
	m.HandleFunc("GET /p/{pid}/jobs/{jid}", s.jobDetail)
	m.HandleFunc("POST /p/{pid}/jobs/{jid}/status", s.jobStatus)
	m.HandleFunc("POST /p/{pid}/jobs/{jid}/analyze", s.jobAnalyze)
	m.HandleFunc("POST /p/{pid}/jobs/{jid}/lead", s.jobToLead)
	m.HandleFunc("GET /p/{pid}/jobs/{jid}/generate", s.generateForm)
	m.HandleFunc("POST /p/{pid}/jobs/{jid}/generate", s.generate)

	// applications
	m.HandleFunc("GET /p/{pid}/apps", s.apps)
	m.HandleFunc("GET /p/{pid}/apps/{aid}", s.appPage)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/edit", s.appEdit)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/regen", s.appRegen)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/send", s.appSend)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/applied", s.appApplied)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/status", s.appStatus)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/addfact", s.appAddFact)
	m.HandleFunc("POST /p/{pid}/apps/{aid}/render", s.appRender)
	m.HandleFunc("GET /p/{pid}/apps/{aid}/file/{key}", s.appFile)

	// fiscal
	m.HandleFunc("GET /p/{pid}/fiscal", s.fiscal)
	m.HandleFunc("POST /p/{pid}/fiscal", s.saveFiscal)
	m.HandleFunc("POST /p/{pid}/fiscal/ficha", s.ficha)
	m.HandleFunc("POST /p/{pid}/fiscal/ficha/confirm", s.fichaConfirm)
	m.HandleFunc("POST /p/{pid}/fiscal/rules/{cc}", s.saveRules)

	// business
	m.HandleFunc("GET /p/{pid}/biz", s.biz)
	m.HandleFunc("POST /p/{pid}/biz", s.saveBiz)
	m.HandleFunc("GET /p/{pid}/biz/portfolio", s.portfolio)
	m.HandleFunc("POST /p/{pid}/biz/assets", s.addAsset)
	m.HandleFunc("POST /p/{pid}/biz/assets/{id}", s.updateAsset)
	m.HandleFunc("POST /p/{pid}/biz/assets/{id}/case", s.caseStudy)
	m.HandleFunc("POST /p/{pid}/biz/cases/{id}/delete", s.deleteCase)
	m.HandleFunc("GET /p/{pid}/biz/strategy", s.strategy)
	m.HandleFunc("POST /p/{pid}/biz/strategy/run", s.runStrategy)
	m.HandleFunc("POST /p/{pid}/biz/offers", s.saveOffers)
	m.HandleFunc("GET /p/{pid}/biz/leads", s.leads)
	m.HandleFunc("POST /p/{pid}/biz/leads", s.addLead)
	m.HandleFunc("GET /p/{pid}/biz/leads/{lid}", s.leadPage)
	m.HandleFunc("POST /p/{pid}/biz/leads/{lid}", s.saveLead)
	m.HandleFunc("POST /p/{pid}/biz/leads/{lid}/qualify", s.qualify)
	m.HandleFunc("POST /p/{pid}/biz/leads/{lid}/brief", s.brief)
	m.HandleFunc("POST /p/{pid}/biz/leads/{lid}/proposal", s.proposal)
	m.HandleFunc("POST /p/{pid}/biz/leads/{lid}/roleplay", s.newRoleplay)
	m.HandleFunc("GET /p/{pid}/biz/proposals/{id}", s.proposalPage)
	m.HandleFunc("GET /p/{pid}/biz/roleplay/{rid}", s.roleplay)
	m.HandleFunc("POST /p/{pid}/biz/roleplay/{rid}", s.roleplayMsg)
	m.HandleFunc("POST /p/{pid}/biz/roleplay/{rid}/feedback", s.roleplayFeedback)
	m.HandleFunc("GET /p/{pid}/biz/research", s.research)
	m.HandleFunc("POST /p/{pid}/biz/research", s.runResearch)
	m.HandleFunc("GET /p/{pid}/biz/reviews", s.reviews)
	m.HandleFunc("POST /p/{pid}/biz/reviews", s.runReview)
}

// ---------- start screen ----------

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	list := s.A.Root.List()
	if len(list) == 0 {
		redirect(w, r, "/new")
		return
	}
	s.render(w, r, "index", page{"Profiles": list})
}

func (s *Server) newProfileForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "new", page{"First": len(s.A.Root.List()) == 0})
}

func (s *Server) newProfile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		redirect(w, r, withErr("/new", errors.New("indique um nome para o perfil")))
		return
	}
	m, err := s.A.Root.Create(name)
	if err != nil {
		redirect(w, r, withErr("/new", err))
		return
	}
	redirect(w, r, "/p/"+m.ID+"/onboarding")
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("pid")
	if r.FormValue("confirm") != pid {
		redirect(w, r, withErr("/p/"+pid+"/me", errors.New("escreva o id do perfil para confirmar")))
		return
	}
	s.A.Lock(pid)
	if err := s.A.Root.Delete(pid); err != nil {
		redirect(w, r, withErr("/", err))
		return
	}
	redirect(w, r, withMsg("/", "Perfil apagado (pasta removida)."))
}

func (s *Server) unlockForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "unlock", nil)
}

func (s *Server) unlock(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("pid")
	if err := s.A.Unlock(pid, r.FormValue("pin")); err != nil {
		redirect(w, r, withErr("/p/"+pid+"/unlock", err))
		return
	}
	s.A.Root.Touch(pid)
	redirect(w, r, "/p/"+pid)
}

func (s *Server) lock(w http.ResponseWriter, r *http.Request) {
	s.A.Lock(r.PathValue("pid"))
	redirect(w, r, "/")
}

// ---------- global settings ----------

var secretKeys = []string{"google_client_id", "google_client_secret", "adzuna_app_id", "adzuna_app_key", "jooble_key", "brave_key", "tavily_key"}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	g := s.A.Root.Global.Get()
	has := map[string]bool{}
	for _, p := range g.Providers {
		has["llm_"+p.Key] = s.A.Secrets.Has("llm_" + p.Key)
	}
	for _, k := range secretKeys {
		has[k] = s.A.Secrets.Has(k)
	}
	s.render(w, r, "settings", page{"G": g, "Has": has, "Agents": store.AgentNames, "AgentLabels": store.AgentLabels, "Chrome": render.ChromePath(), "Redirect": s.A.BaseURL + "/oauth/callback"})
}

var openRouterKeyRe = regexp.MustCompile(`sk-or-[A-Za-z0-9_-]+`)

// cleanKey drops what is often pasted around an OpenRouter key ("Bearer ",
// quotes, <>, NAME=) and rejects text that holds no such key.
func cleanKey(provider, k string) (string, error) {
	if provider != "openrouter" {
		return k, nil
	}
	if m := openRouterKeyRe.FindString(k); m != "" {
		return m, nil
	}
	return "", errors.New("OpenRouter: isto não é uma chave do OpenRouter (começam por sk-or-). Copie-a de openrouter.ai/keys")
}

// applySettings saves the settings form, including API keys.
func (s *Server) applySettings(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	err := s.A.Root.Global.Update(func(g *store.GlobalConfig) error {
		for i := range g.Providers {
			p := &g.Providers[i]
			p.Enabled = r.FormValue("en_"+p.Key) == "on"
			if v := strings.TrimSpace(r.FormValue("model_" + p.Key)); v != "" {
				p.Model = v
			}
			if v := strings.TrimSpace(r.FormValue("url_" + p.Key)); v != "" {
				p.BaseURL = v
			}
			if v, err := strconv.Atoi(r.FormValue("int_" + p.Key)); err == nil {
				p.MinIntervalMs = v
			}
			if k := strings.TrimSpace(r.FormValue("key_" + p.Key)); k != "" {
				k, err := cleanKey(p.Key, k)
				if err != nil {
					return err
				}
				if err := s.A.Secrets.Set("llm_"+p.Key, k); err != nil {
					return err
				}
			}
			if r.FormValue("del_"+p.Key) == "on" {
				_ = s.A.Secrets.Set("llm_"+p.Key, "")
			}
		}
		// provider order
		if ord := r.FormValue("order"); ord != "" {
			idx := map[string]int{}
			for i, k := range strings.Split(ord, ",") {
				idx[strings.TrimSpace(k)] = i + 1
			}
			ps := g.Providers
			for i := 0; i < len(ps); i++ {
				for j := i + 1; j < len(ps); j++ {
					a, b := idx[ps[i].Key], idx[ps[j].Key]
					if a == 0 {
						a = 99
					}
					if b == 0 {
						b = 99
					}
					if b < a {
						ps[i], ps[j] = ps[j], ps[i]
					}
				}
			}
		}
		for _, a := range store.AgentNames {
			g.AgentRoutes[a] = r.FormValue("route_" + a)
		}
		if t := r.FormValue("daily_time"); len(t) == 5 {
			g.DailyTime = t
		}
		g.Scheduler = r.FormValue("scheduler") == "on"
		g.SearchAPI = r.FormValue("search_api")
		for cur := range g.RatesToEUR {
			if v, err := strconv.ParseFloat(strings.ReplaceAll(r.FormValue("rate_"+cur), ",", "."), 64); err == nil && v > 0 {
				g.RatesToEUR[cur] = v
			}
		}
		return nil
	})
	for _, k := range secretKeys {
		if v := strings.TrimSpace(r.FormValue(k)); v != "" {
			_ = s.A.Secrets.Set(k, v)
		}
		if r.FormValue("del_"+k) == "on" {
			_ = s.A.Secrets.Set(k, "")
		}
	}
	return err
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	if err := s.applySettings(r); err != nil {
		redirect(w, r, withErr("/settings", err))
		return
	}
	redirect(w, r, withMsg(back(r, "/settings"), "Configurações guardadas."))
}

// testProvider saves the form first (the button submits it), so a key that was
// just pasted is the one tested and nothing typed on the page is lost.
func (s *Server) testProvider(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("order") != "" {
		if err := s.applySettings(r); err != nil {
			redirect(w, r, withErr("/settings", err))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	out, err := s.A.LLM.Test(ctx, r.PathValue("prov"))
	if err != nil {
		redirect(w, r, withErr("/settings", err))
		return
	}
	redirect(w, r, withMsg("/settings", "Ligação OK: "+strings.TrimSpace(out)))
}

// ---------- tasks ----------

func (s *Server) taskPage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.A.Tasks.Get(r.PathValue("id"))
	if !ok {
		redirect(w, r, "/")
		return
	}
	p := page{"T": t}
	if t.Profile != "" {
		if m, ok := s.A.Root.Meta(t.Profile); ok {
			p["Meta"], p["PID"] = m, t.Profile
		}
	}
	s.render(w, r, "task", p)
}

func (s *Server) taskJSON(w http.ResponseWriter, r *http.Request) {
	t, ok := s.A.Tasks.Get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(t)
}

func (s *Server) taskCancel(w http.ResponseWriter, r *http.Request) {
	s.A.Tasks.Cancel(r.PathValue("id"))
	redirect(w, r, "/t/"+r.PathValue("id"))
}

// ---------- Gmail OAuth ----------

var (
	oauthMu     sync.Mutex
	oauthStates = map[string]string{}
)

func (s *Server) gmailConnect(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	g, ok := s.A.GmailApp()
	if !ok {
		redirect(w, r, withErr("/settings", errors.New("configure primeiro o cliente OAuth do Google (ID e segredo)")))
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	st := hex.EncodeToString(b)
	oauthMu.Lock()
	oauthStates[st] = pid
	oauthMu.Unlock()
	http.Redirect(w, r, g.AuthURL(s.A.BaseURL+"/oauth/callback", st), http.StatusFound)
}

func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	st := r.URL.Query().Get("state")
	oauthMu.Lock()
	pid, ok := oauthStates[st]
	delete(oauthStates, st)
	oauthMu.Unlock()
	if !ok {
		http.Error(w, "estado OAuth inválido — tente ligar de novo", http.StatusBadRequest)
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		redirect(w, r, withErr("/p/"+pid+"/me", errors.New("Google: "+e)))
		return
	}
	g, _ := s.A.GmailApp()
	tok, err := g.Exchange(r.Context(), r.URL.Query().Get("code"), s.A.BaseURL+"/oauth/callback")
	if err != nil {
		redirect(w, r, withErr("/p/"+pid+"/me", err))
		return
	}
	b, _ := json.Marshal(tok)
	_ = s.A.SavePersonal(pid, func(p *vault.Personal) { p.GmailToken = string(b) })
	if gc, err := s.A.Gmail(pid); err == nil {
		if email, err := gc.Email(r.Context()); err == nil {
			_ = s.A.SavePersonal(pid, func(p *vault.Personal) { p.GmailEmail = email })
		}
	}
	redirect(w, r, withMsg("/p/"+pid+"/me", "Gmail ligado."))
}

func (s *Server) gmailDisconnect(w http.ResponseWriter, r *http.Request) {
	_, pid, ok := s.profile(w, r)
	if !ok {
		return
	}
	_ = s.A.SavePersonal(pid, func(p *vault.Personal) { p.GmailToken, p.GmailEmail = "", "" })
	redirect(w, r, withMsg("/p/"+pid+"/me", "Gmail desligado deste perfil."))
}
