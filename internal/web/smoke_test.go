package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"veritas/internal/app"
	"veritas/internal/store"
	"veritas/internal/tasks"
	"veritas/internal/testutil"
	"veritas/internal/vault"
)

func wait(t *testing.T, tm *tasks.Manager, id string) {
	for {
		tk, _ := tm.Get(id)
		if tk.Status == "error" {
			t.Fatalf("%s: %s", tk.Title, tk.Error)
		}
		if tk.Status == "done" {
			return
		}
	}
}

// TestSmoke builds a full profile through the app layer and requests every page.
func TestSmoke(t *testing.T) {
	cv, err := os.ReadFile("../testdata/cv.html")
	if err != nil {
		t.Skip("fixture missing")
	}
	a, err := app.New(t.TempDir(), "http://localhost:8080")
	if err != nil {
		t.Fatal(err)
	}
	a.LLM.Override = &testutil.FakeLLM{}
	m, _ := a.Root.Create("Josemar")
	pid := m.ID
	_ = a.SavePersonal(pid, func(p *vault.Personal) { p.Name, p.Email, p.City = "Josemar Pereira", "jobs@example.com", "Rotterdam" })
	run := func(fn func(ctx context.Context, r tasks.Reporter) error) {
		wait(t, a.Tasks, a.Tasks.Start(pid, "x", "", fn))
	}
	run(func(ctx context.Context, r tasks.Reporter) error {
		return a.IngestCV(ctx, pid, []app.Upload{{Name: "cv.html", Data: cv}}, "", r)
	})
	ps, _ := a.Root.Profile(pid)
	if err := a.Confirm(pid); err != nil {
		t.Fatal(err)
	}
	jid, err := a.AddManualJob(context.Background(), pid, "", "Senior Backend Engineer", "Acme", "Amsterdam", "Laravel RabbitMQ role", "job")
	if err != nil {
		t.Fatal(err)
	}
	j, _ := app.Job(ps, jid)
	run(func(ctx context.Context, r tasks.Reporter) error {
		return a.Generate(ctx, pid, jid, store.GenConfig{Template: "sidebar", Variant: "intl", ToneCV: "technical", Pages: 2, WithLetter: true, LetterTone: "warm", LetterLength: "short", Format: "cv", Channel: "email"}, r)
	})
	ap, _ := app.AppForJob(ps, jid)
	_ = ps.Fiscal.Update(func(d *store.FiscalDoc) error {
		d.Settings.Residence = "NL"
		d.Settings.Statuses = []string{"self_employed"}
		return nil
	})
	run(func(ctx context.Context, r tasks.Reporter) error { return a.Ficha(ctx, pid, r) })
	_ = ps.Business.Update(func(d *store.BusinessDoc) error {
		d.Enabled = true
		d.Goal = store.Goal{AmountEUR: 30000, PeriodMonths: 12, Start: "2026-11", MonthlyCapEUR: 5000, HourlyRateEUR: 90, WinRate: .2, HoursPerWeek: 12}
		return nil
	})
	run(func(ctx context.Context, r tasks.Reporter) error {
		return a.AddAsset(ctx, pid, store.Asset{Kind: "text", Name: "AgentsLand", UserSummary: "Multi-agent platform"}, nil, r)
	})
	run(func(ctx context.Context, r tasks.Reporter) error { return a.RunStrategy(ctx, pid, r) })
	lid, _ := a.LeadFromJob(ps, jid)
	run(func(ctx context.Context, r tasks.Reporter) error { return a.Proposal(ctx, pid, lid, r) })
	b := ps.Business.Get()
	assetID := b.Assets[0].ID
	run(func(ctx context.Context, r tasks.Reporter) error { return a.CaseStudy(ctx, pid, assetID, r) })
	rp := store.Roleplay{ID: "rp1", LeadID: lid, Scenario: "Discovery", Messages: []store.Msg{{Role: "client", Text: "Hi"}, {Role: "user", Text: "Hello"}}}
	_ = ps.Business.Update(func(d *store.BusinessDoc) error {
		d.Roleplays = append(d.Roleplays, rp)
		d.Reviews = []store.Note{{Title: "Review", Text: "## Ok\n- item"}}
		d.Research = []store.Note{{Title: "Q", Text: "text [1]", Sources: []string{"https://example.com"}}}
		return nil
	})
	propID := ps.Business.Get().Proposals[0].ID

	srv := New(a)
	ts := httptest.NewServer(srv)
	defer ts.Close()
	tid := a.Tasks.Start(pid, "demo", "/", func(ctx context.Context, r tasks.Reporter) error { return nil })
	pages := []string{"/", "/new", "/settings", "/help", "/t/" + tid,
		"/p/" + pid, "/p/" + pid + "/onboarding", "/p/" + pid + "/me", "/p/" + pid + "/onboarding/interview", "/p/" + pid + "/profile",
		"/p/" + pid + "/profile/diff", "/p/" + pid + "/prefs", "/p/" + pid + "/jobs", "/p/" + pid + "/jobs?view=all&g=*", "/p/" + pid + "/jobs?view=filtered",
		"/p/" + pid + "/jobs/add", "/p/" + pid + "/jobs/" + j.ID, "/p/" + pid + "/jobs/" + j.ID + "/generate?edit=1", "/p/" + pid + "/jobs/" + j.ID + "/generate?mode=guided&edit=1",
		"/p/" + pid + "/apps", "/p/" + pid + "/apps/" + ap.ID, "/p/" + pid + "/apps/" + ap.ID + "/file/cv_html",
		"/p/" + pid + "/fiscal", "/p/" + pid + "/fiscal?gross=60000&rules=nl",
		"/p/" + pid + "/biz", "/p/" + pid + "/biz/portfolio", "/p/" + pid + "/biz/strategy", "/p/" + pid + "/biz/leads", "/p/" + pid + "/biz/leads/" + lid,
		"/p/" + pid + "/biz/proposals/" + propID, "/p/" + pid + "/biz/proposals/" + propID + "?print=1", "/p/" + pid + "/biz/roleplay/rp1",
		"/p/" + pid + "/biz/research", "/p/" + pid + "/biz/reviews", "/p/" + pid + "/unlock"}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, p := range pages {
		resp, err := client.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("%s → %d %s", p, resp.StatusCode, resp.Header.Get("Location"))
			continue
		}
		if strings.Contains(string(body), "erro de template") {
			t.Errorf("%s template error: %s", p, string(body)[strings.Index(string(body), "erro de template"):][:300])
		}
	}
	// POST without Origin must be refused (CSRF), with Origin accepted
	resp, _ := client.PostForm(ts.URL+"/p/"+pid+"/prefs/quick", url.Values{"dismiss": {"x"}})
	if resp.StatusCode != 403 {
		t.Errorf("POST without origin not blocked: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("POST", ts.URL+"/p/"+pid+"/prefs", strings.NewReader("keywords=Laravel%0APHP&per_group=10&min_score=50&gen_mode=mixed&gen_pages=2"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", ts.URL)
	resp, err = client.Do(req)
	if err != nil || resp.StatusCode != 303 {
		t.Fatalf("save prefs: %v %d", err, resp.StatusCode)
	}
	if kw := ps.Config.Get().Keywords; len(kw) != 2 {
		t.Errorf("prefs not saved: %v", kw)
	}
	// profile editor round trip keeps facts and IDs
	before := ps.Master.Get().Profile
	resp, _ = client.Get(ts.URL + "/p/" + pid + "/profile")
	body, _ := io.ReadAll(resp.Body)
	form := extractForm(string(body), `action="/p/`+pid+`/profile"`)
	req, _ = http.NewRequest("POST", ts.URL+"/p/"+pid+"/profile", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", ts.URL)
	resp, _ = client.Do(req)
	if resp.StatusCode != 303 {
		t.Fatalf("save profile: %d", resp.StatusCode)
	}
	after := ps.Master.Get().Profile
	if len(after.Experiences) != len(before.Experiences) || len(after.Skills) != len(before.Skills) || len(after.Languages) != len(before.Languages) {
		t.Fatalf("profile round trip changed data: before %d/%d/%d after %d/%d/%d", len(before.Experiences), len(before.Skills), len(before.Languages), len(after.Experiences), len(after.Skills), len(after.Languages))
	}
	for i := range before.Experiences {
		if len(after.Experiences[i].Bullets) != len(before.Experiences[i].Bullets) || after.Experiences[i].Bullets[0].ID != before.Experiences[i].Bullets[0].ID {
			t.Fatalf("bullets changed in %s", before.Experiences[i].ID)
		}
	}
	if os.Getenv("VERITAS_SERVE") != "" {
		l, _ := net.Listen("tcp", "127.0.0.1:8099")
		os.WriteFile(os.Getenv("VERITAS_SERVE"), []byte(pid+" "+jid+" "+ap.ID+" "+lid), 0o644)
		go http.Serve(l, srv)
		time.Sleep(150 * time.Second)
	}
	// host header check
	req, _ = http.NewRequest("GET", ts.URL+"/", nil)
	req.Host = "evil.example.com"
	resp, _ = client.Do(req)
	if resp.StatusCode != 403 {
		t.Errorf("foreign Host not blocked: %d", resp.StatusCode)
	}
}

// extractForm collects input/textarea/select values (first option or selected) of one form, like a browser would.
func extractForm(html, marker string) url.Values {
	i := strings.Index(html, marker)
	end := strings.Index(html[i:], "</form>")
	f := html[i : i+end]
	v := url.Values{}
	attr := func(tag, name string) (string, bool) {
		k := strings.Index(tag, name+`="`)
		if k < 0 {
			return "", false
		}
		rest := tag[k+len(name)+2:]
		return unescape(rest[:strings.Index(rest, `"`)]), true
	}
	for _, chunk := range strings.Split(f, "<")[1:] {
		switch {
		case strings.HasPrefix(chunk, "input"):
			tag := chunk[:strings.Index(chunk, ">")]
			name, ok := attr(tag, "name")
			if !ok {
				continue
			}
			if strings.Contains(tag, `type="checkbox"`) {
				if strings.Contains(tag, " checked") {
					v.Add(name, "on")
				}
				continue
			}
			val, _ := attr(tag, "value")
			v.Add(name, val)
		case strings.HasPrefix(chunk, "textarea"):
			tag := chunk[:strings.Index(chunk, ">")]
			name, _ := attr(tag, "name")
			v.Add(name, unescape(chunk[strings.Index(chunk, ">")+1:]))
		case strings.HasPrefix(chunk, "select"):
			tag := chunk[:strings.Index(chunk, ">")]
			name, _ := attr(tag, "name")
			v.Add(name, "")
		}
	}
	// textareas inside <template> are added rows; the browser does not submit them
	return v
}

func unescape(s string) string {
	r := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&#34;", `"`, "&#39;", "'", "&quot;", `"`)
	return r.Replace(s)
}
