// Package web is the local HTML interface (server-rendered, no JS framework).
package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"veritas/internal/agents"
	"veritas/internal/app"
	"veritas/internal/store"
	"veritas/internal/tasks"
)

//go:embed templates/*.html static/*
var assets embed.FS

// Server is the HTTP server.
type Server struct {
	A    *app.App
	tpl  *template.Template
	mux  *http.ServeMux
	Host []string // allowed Host header values (anti DNS-rebinding)
}

// New builds the server.
func New(a *app.App) *Server {
	s := &Server{A: a, mux: http.NewServeMux()}
	s.tpl = template.Must(template.New("").Funcs(s.funcs()).ParseFS(assets, "templates/*.html"))
	st, _ := fs.Sub(assets, "static")
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(st))))
	s.routes()
	return s
}

// ServeHTTP applies security checks.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !s.allowedHost(host) {
		http.Error(w, "host não permitido", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodPost {
		if !s.sameOrigin(r) {
			http.Error(w, "pedido bloqueado (origem diferente)", http.StatusForbidden)
			return
		}
	}
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) allowedHost(h string) bool {
	switch h {
	case "localhost", "127.0.0.1", "::1", "[::1]", "0.0.0.0":
		return true
	}
	for _, x := range s.Host {
		if x == h {
			return true
		}
	}
	return strings.HasSuffix(h, ".localhost")
}

func (s *Server) sameOrigin(r *http.Request) bool {
	check := func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil {
			return false
		}
		return u.Host == r.Host
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		return check(o)
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		return check(ref)
	}
	return false
}

// ---------- rendering ----------

type page map[string]any

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, p page) {
	if p == nil {
		p = page{}
	}
	p["Msg"] = r.URL.Query().Get("msg")
	p["Err"] = r.URL.Query().Get("err")
	p["HasLLM"] = s.A.HasLLM()
	p["Path"] = r.URL.Path
	if pid := r.PathValue("pid"); pid != "" {
		if m, ok := s.A.Root.Meta(pid); ok {
			p["Meta"] = m
			p["PID"] = pid
			if ps, err := s.A.Root.Profile(pid); err == nil {
				p["BizEnabled"] = ps.Business.Get().Enabled
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tpl.ExecuteTemplate(w, name, p); err != nil {
		log.Printf("template %s: %v", name, err)
		fmt.Fprintf(w, "<pre>erro de template: %s</pre>", html.EscapeString(err.Error()))
	}
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func withMsg(to, msg string) string {
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	return to + sep + "msg=" + url.QueryEscape(msg)
}

func withErr(to string, err error) string {
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	return to + sep + "err=" + url.QueryEscape(err.Error())
}

func back(r *http.Request, fallback string) string {
	if ref := r.Header.Get("Referer"); ref != "" {
		if u, err := url.Parse(ref); err == nil {
			q := u.Query()
			q.Del("msg")
			q.Del("err")
			u.RawQuery = q.Encode()
			return u.RequestURI()
		}
	}
	return fallback
}

// task starts a background task and sends the user to its progress page.
func (s *Server) task(w http.ResponseWriter, r *http.Request, pid, title, done string, fn func(ctx context.Context, rep tasks.Reporter) error) {
	if id, running := s.A.Tasks.Running(pid, title); running {
		redirect(w, r, "/t/"+id)
		return
	}
	id := s.A.Tasks.Start(pid, title, done, fn)
	redirect(w, r, "/t/"+id)
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) (*store.ProfileStore, string, bool) {
	pid := r.PathValue("pid")
	ps, err := s.A.Root.Profile(pid)
	if err != nil {
		http.Redirect(w, r, "/?err="+url.QueryEscape("perfil não encontrado"), http.StatusSeeOther)
		return nil, "", false
	}
	if s.A.Locked(pid) && !strings.HasSuffix(r.URL.Path, "/unlock") {
		redirect(w, r, "/p/"+pid+"/unlock")
		return nil, "", false
	}
	return ps, pid, true
}

// ---------- template funcs ----------

func (s *Server) funcs() template.FuncMap {
	return template.FuncMap{
		"money": func(v float64) string {
			if v == 0 {
				return "—"
			}
			return "€" + thousands(v)
		},
		"num": func(v float64) string { return fmt.Sprintf("%.0f", v) },
		"pct": func(v float64) string { return fmt.Sprintf("%.0f%%", v*100) },
		"date": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Format("02/01/2006")
		},
		"dt": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Format("02/01 15:04")
		},
		"pdate": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02")
		},
		"ago":   ago,
		"join":  strings.Join,
		"lower": strings.ToLower,
		"upper": strings.ToUpper,
		"trunc": func(s string, n int) string {
			r := []rune(s)
			if len(r) > n {
				return string(r[:n]) + "…"
			}
			return s
		},
		"has": func(l []string, v string) bool {
			for _, x := range l {
				if x == v {
					return true
				}
			}
			return false
		},
		"inc": func(i int) int { return i + 1 },
		"seq": func(n int) []int {
			out := make([]int, n)
			for i := range out {
				out[i] = i
			}
			return out
		},
		"country": store.CountryName,
		"appstatus": func(s string) string {
			if l, ok := store.AppStatusLabels[s]; ok {
				return l
			}
			return s
		},
		"stage":    func(s string) string { return store.LeadStageLabels[s] },
		"tplname":  func(s string) string { return agents.TemplateNames[s] },
		"tonename": func(s string) string { return agents.ToneNames[s] },
		"md":       markdown,
		"split":    func(s string) []string { return strings.Split(s, "|") },
		"pctOf": func(a, b float64) float64 {
			if b <= 0 {
				return 0
			}
			v := a / b * 100
			if v > 100 {
				v = 100
			}
			return v
		},
		"mul100": func(v float64) float64 { return v * 100 },
		"json":   func(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) },
		"lines":  func(l []string) string { return strings.Join(l, "\n") },
		"scorecls": func(v float64) string {
			switch {
			case v >= 75:
				return "hi"
			case v >= 55:
				return "mid"
			}
			return "lo"
		},
		"claimcls": func(st string) string { return "c-" + st },
		"claimlabel": func(st string) string {
			return map[string]string{"ok": "verificado", "fixed": "corrigido", "removed": "removido", "flagged": "por rever", "unverified": "sem fato", "edited": "editado", "": "—"}[st]
		},
		"regname":   func(k string) string { return agents.RegistrationLabels[k] },
		"restrname": func(k string) string { return agents.RestrictionLabels[k] },
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m
		},
		"mapget":  func(m map[string]float64, k string) float64 { return m[k] },
		"boolget": func(m map[string]bool, k string) bool { return m[k] },
		"strget":  func(m map[string]string, k string) string { return m[k] },
		"intget":  func(m map[string]int, k string) int { return m[k] },
		"sortedkeys": func(m map[string]int) []string {
			var ks []string
			for k := range m {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			return ks
		},
	}
}

func thousands(v float64) string {
	s := fmt.Sprintf("%.0f", v)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "nunca"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "agora"
	case d < time.Hour:
		return fmt.Sprintf("há %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("há %d h", int(d.Hours()))
	}
	return fmt.Sprintf("há %d dias", int(d.Hours()/24))
}

var (
	mdBold = regexp.MustCompile(`\*\*(.+?)\*\*`)
	mdItal = regexp.MustCompile(`(^|[^*])\*([^*\n]+)\*`)
	mdLink = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
	mdURL  = regexp.MustCompile(`(^|[\s(])(https?://[^\s<)]+)`)
	mdCode = regexp.MustCompile("`([^`]+)`")
)

// markdown is a tiny, safe markdown renderer (headings, lists, bold, links).
func markdown(src string) template.HTML {
	var b strings.Builder
	inList := ""
	closeList := func() {
		if inList != "" {
			b.WriteString("</" + inList + ">")
			inList = ""
		}
	}
	inline := func(s string) string {
		s = html.EscapeString(s)
		s = mdCode.ReplaceAllString(s, "<code>$1</code>")
		s = mdBold.ReplaceAllString(s, "<strong>$1</strong>")
		s = mdItal.ReplaceAllString(s, "$1<em>$2</em>")
		s = mdLink.ReplaceAllString(s, `<a href="$2" target="_blank" rel="noopener">$1</a>`)
		s = mdURL.ReplaceAllString(s, `$1<a href="$2" target="_blank" rel="noopener">$2</a>`)
		return s
	}
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r", ""), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			closeList()
		case strings.HasPrefix(t, "#"):
			closeList()
			lvl := len(t) - len(strings.TrimLeft(t, "#"))
			if lvl > 4 {
				lvl = 4
			}
			fmt.Fprintf(&b, "<h%d>%s</h%d>", lvl+1, inline(strings.TrimSpace(t[lvl:])), lvl+1)
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "• "):
			if inList != "ul" {
				closeList()
				b.WriteString("<ul>")
				inList = "ul"
			}
			b.WriteString("<li>" + inline(strings.TrimSpace(t[2:])) + "</li>")
		case regexp.MustCompile(`^\d+[.)] `).MatchString(t):
			if inList != "ol" {
				closeList()
				b.WriteString("<ol>")
				inList = "ol"
			}
			b.WriteString("<li>" + inline(regexp.MustCompile(`^\d+[.)] `).ReplaceAllString(t, "")) + "</li>")
		case strings.HasPrefix(t, "|"):
			closeList()
			if strings.Trim(t, "|-: ") == "" {
				continue
			}
			cells := strings.Split(strings.Trim(t, "|"), "|")
			b.WriteString(`<div class="mdrow">`)
			for _, c := range cells {
				b.WriteString("<span>" + inline(strings.TrimSpace(c)) + "</span>")
			}
			b.WriteString("</div>")
		default:
			closeList()
			b.WriteString("<p>" + inline(t) + "</p>")
		}
	}
	closeList()
	return template.HTML(b.String())
}
