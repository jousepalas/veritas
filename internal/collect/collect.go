// Package collect fetches vacancies from public job APIs, ATS boards and RSS
// feeds. Only legitimate, public endpoints are used: no scraping of portals
// that forbid automation (those come in through email alerts instead).
package collect

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"veritas/internal/store"
	"veritas/internal/textx"
)

// Query is what a collector run looks for.
type Query struct {
	Keywords  []string
	Countries []string // ISO-2 codes from enabled groups
	Secrets   func(string) string
}

// Fetcher fetches jobs.
type Fetcher struct {
	CacheDir string
	TTL      time.Duration
	HTTP     *http.Client
}

// NewFetcher builds a fetcher with an on-disk cache shared by all profiles.
func NewFetcher(cacheDir string) *Fetcher {
	return &Fetcher{CacheDir: cacheDir, TTL: 6 * time.Hour, HTTP: &http.Client{Timeout: 40 * time.Second}}
}

func (f *Fetcher) get(ctx context.Context, method, u string, body []byte, headers map[string]string) ([]byte, error) {
	h := sha1.Sum(append([]byte(method+u), body...))
	key := hex.EncodeToString(h[:])
	cp := filepath.Join(f.CacheDir, key)
	if st, err := os.Stat(cp); err == nil && time.Since(st.ModTime()) < f.TTL {
		return os.ReadFile(cp)
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Veritas personal job search; localhost)")
	req.Header.Set("Accept", "application/json, application/rss+xml, application/xml, text/xml, */*")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	_ = os.WriteFile(cp, data, 0o600)
	return data, nil
}

// Hash is the dedupe key: normalised title + company.
func Hash(title, company string) string {
	n := func(s string) string {
		s = strings.ToLower(s)
		s = regexp.MustCompile(`\(.*?\)|\[.*?\]`).ReplaceAllString(s, "")
		s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "")
		return s
	}
	h := sha1.Sum([]byte(n(title) + "|" + n(company)))
	return hex.EncodeToString(h[:8])
}

func newJob(source, u, title, company, loc, desc string) *store.Job {
	desc = cleanDesc(desc)
	j := &store.Job{
		Kind: "job", Source: source, URL: u, Title: strings.TrimSpace(textx.HTMLToText(title)), Company: strings.TrimSpace(company),
		Location: strings.TrimSpace(loc), Description: textx.Truncate(desc, 20000), FetchedAt: time.Now(), Status: store.JobNew,
	}
	j.Country = DetectCountry(loc)
	low := strings.ToLower(loc + " " + title)
	j.Remote = strings.Contains(low, "remote") || strings.Contains(low, "anywhere") || strings.Contains(low, "worldwide")
	j.Hash = Hash(j.Title, j.Company)
	j.ID = j.Hash
	return j
}

func cleanDesc(s string) string {
	if strings.Contains(s, "<") && strings.Contains(s, ">") {
		return textx.HTMLToText(s)
	}
	if strings.Contains(s, "&lt;") {
		return textx.HTMLToText(htmlUnescape(s))
	}
	return s
}

func htmlUnescape(s string) string {
	r := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`, "&#39;", "'")
	return r.Replace(s)
}

// ---------- tolerant JSON helpers ----------

func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case map[string]any:
			if s := str(v, "display_name", "name", "label", "text"); s != "" {
				return s
			}
		case []any:
			var parts []string
			for _, x := range v {
				switch y := x.(type) {
				case string:
					parts = append(parts, y)
				case map[string]any:
					if s := str(y, "name", "display_name", "label"); s != "" {
						parts = append(parts, s)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, ", ")
			}
		}
	}
	return ""
}

func num(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f
			}
		}
	}
	return 0
}

func boolv(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}

func timeOf(m map[string]any, keys ...string) time.Time {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if v > 1e12 {
				return time.UnixMilli(int64(v))
			}
			if v > 1e9 {
				return time.Unix(int64(v), 0)
			}
		case string:
			for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02", time.RFC1123Z, time.RFC1123} {
				if t, err := time.Parse(l, v); err == nil {
					return t
				}
			}
		}
	}
	return time.Time{}
}

func list(v any) []map[string]any {
	arr, _ := v.([]any)
	var out []map[string]any
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func decode(b []byte) (any, error) {
	var v any
	err := json.Unmarshal(b, &v)
	return v, err
}

func matchesAny(text string, kws []string) bool {
	if len(kws) == 0 {
		return true
	}
	t := strings.ToLower(text)
	for _, k := range kws {
		k = strings.ToLower(strings.TrimSpace(k))
		if k != "" && strings.Contains(t, k) {
			return true
		}
	}
	return false
}

func filterKW(jobs []*store.Job, kws []string) []*store.Job {
	var out []*store.Job
	for _, j := range jobs {
		if matchesAny(j.Title+" "+textx.Truncate(j.Description, 2500), kws) {
			out = append(out, j)
		}
	}
	return out
}

// ---------- Sources ----------

// Remotive public API.
func (f *Fetcher) Remotive(ctx context.Context, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for _, kw := range firstN(q.Keywords, 4) {
		b, err := f.get(ctx, "GET", "https://remotive.com/api/remote-jobs?limit=50&search="+url.QueryEscape(kw), nil, nil)
		if err != nil {
			return out, err
		}
		v, err := decode(b)
		if err != nil {
			return out, err
		}
		m, _ := v.(map[string]any)
		for _, x := range list(m["jobs"]) {
			j := newJob("Remotive", str(x, "url"), str(x, "title"), str(x, "company_name"), str(x, "candidate_required_location"), str(x, "description"))
			j.Remote = true
			j.SalaryText = str(x, "salary")
			j.JobType = mapJobType(str(x, "job_type"))
			j.PostedAt = timeOf(x, "publication_date")
			out = append(out, j)
		}
	}
	return out, nil
}

// Arbeitnow public API (Europe, many in Germany).
func (f *Fetcher) Arbeitnow(ctx context.Context, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for page := 1; page <= 3; page++ {
		b, err := f.get(ctx, "GET", fmt.Sprintf("https://www.arbeitnow.com/api/job-board-api?page=%d", page), nil, nil)
		if err != nil {
			return out, err
		}
		v, err := decode(b)
		if err != nil {
			return out, err
		}
		m, _ := v.(map[string]any)
		for _, x := range list(m["data"]) {
			j := newJob("Arbeitnow", str(x, "url"), str(x, "title"), str(x, "company_name"), str(x, "location"), str(x, "description"))
			j.Remote = j.Remote || boolv(x, "remote")
			j.JobType = mapJobType(str(x, "job_types"))
			j.PostedAt = timeOf(x, "created_at")
			out = append(out, j)
		}
	}
	return filterKW(out, q.Keywords), nil
}

// RemoteOK public API.
func (f *Fetcher) RemoteOK(ctx context.Context, q Query) ([]*store.Job, error) {
	b, err := f.get(ctx, "GET", "https://remoteok.com/api", nil, nil)
	if err != nil {
		return nil, err
	}
	v, err := decode(b)
	if err != nil {
		return nil, err
	}
	var out []*store.Job
	for _, x := range list(v) {
		if str(x, "position") == "" {
			continue // first element is a legal notice
		}
		u := str(x, "url", "apply_url")
		j := newJob("RemoteOK", u, str(x, "position"), str(x, "company"), str(x, "location"), str(x, "description")+" "+str(x, "tags"))
		j.Remote = true
		if mn, mx := num(x, "salary_min"), num(x, "salary_max"); mn > 0 || mx > 0 {
			j.Salary = store.Salary{Min: mn, Max: mx, Currency: "USD", Period: "year"}
			j.SalaryText = fmt.Sprintf("$%.0f–$%.0f", mn, mx)
		}
		j.PostedAt = timeOf(x, "epoch", "date")
		out = append(out, j)
	}
	return filterKW(out, q.Keywords), nil
}

// Himalayas public API.
func (f *Fetcher) Himalayas(ctx context.Context, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for off := 0; off < 100; off += 20 {
		b, err := f.get(ctx, "GET", fmt.Sprintf("https://himalayas.app/jobs/api?limit=20&offset=%d", off), nil, nil)
		if err != nil {
			return out, err
		}
		v, err := decode(b)
		if err != nil {
			return out, err
		}
		m, _ := v.(map[string]any)
		for _, x := range list(m["jobs"]) {
			loc := str(x, "locationRestrictions")
			if loc == "" {
				loc = "Worldwide"
			}
			j := newJob("Himalayas", str(x, "applicationLink", "guid"), str(x, "title"), str(x, "companyName"), loc, str(x, "description", "excerpt"))
			j.Remote = true
			j.JobType = mapJobType(str(x, "employmentType"))
			if mn, mx := num(x, "minSalary"), num(x, "maxSalary"); mn > 0 || mx > 0 {
				cur := str(x, "currency", "salaryCurrency")
				if cur == "" {
					cur = "USD"
				}
				j.Salary = store.Salary{Min: mn, Max: mx, Currency: cur, Period: "year"}
			}
			j.PostedAt = timeOf(x, "pubDate")
			out = append(out, j)
		}
	}
	return filterKW(out, q.Keywords), nil
}

var adzunaCountries = map[string]string{"GB": "GBP", "US": "USD", "DE": "EUR", "NL": "EUR", "BE": "EUR", "BR": "BRL", "AT": "EUR", "AU": "AUD", "CA": "CAD", "CH": "CHF", "ES": "EUR", "FR": "EUR", "IN": "INR", "IT": "EUR", "MX": "MXN", "NZ": "NZD", "PL": "PLN", "SG": "SGD", "ZA": "ZAR"}

// Adzuna API (needs free app_id/app_key).
func (f *Fetcher) Adzuna(ctx context.Context, q Query) ([]*store.Job, error) {
	id, key := q.Secrets("adzuna_app_id"), q.Secrets("adzuna_app_key")
	if id == "" || key == "" {
		return nil, fmt.Errorf("sem chave (Configurações → Fontes)")
	}
	var out []*store.Job
	var errs []string
	for _, cc := range q.Countries {
		cur, ok := adzunaCountries[cc]
		if !ok {
			continue
		}
		for _, kw := range firstN(q.Keywords, 3) {
			u := fmt.Sprintf("https://api.adzuna.com/v1/api/jobs/%s/search/1?app_id=%s&app_key=%s&results_per_page=30&max_days_old=21&what=%s&content-type=application/json",
				strings.ToLower(cc), url.QueryEscape(id), url.QueryEscape(key), url.QueryEscape(kw))
			b, err := f.get(ctx, "GET", u, nil, nil)
			if err != nil {
				errs = append(errs, cc+": "+err.Error())
				break
			}
			v, err := decode(b)
			if err != nil {
				continue
			}
			m, _ := v.(map[string]any)
			for _, x := range list(m["results"]) {
				j := newJob("Adzuna", str(x, "redirect_url"), str(x, "title"), str(x, "company"), str(x, "location"), str(x, "description"))
				if j.Country == "" {
					j.Country = cc
				}
				if mn, mx := num(x, "salary_min"), num(x, "salary_max"); mn > 0 || mx > 0 {
					j.Salary = store.Salary{Min: mn, Max: mx, Currency: cur, Period: "year"}
				}
				if ct := str(x, "contract_type"); ct == "contract" {
					j.JobType = "contract"
				} else if str(x, "contract_time") == "part_time" {
					j.JobType = "part_time"
				}
				j.PostedAt = timeOf(x, "created")
				out = append(out, j)
			}
		}
	}
	if len(errs) > 0 && len(out) == 0 {
		return out, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

var joobleLocations = map[string]string{"AO": "Angola", "PT": "Portugal", "AE": "United Arab Emirates", "SA": "Saudi Arabia", "QA": "Qatar", "KW": "Kuwait", "BH": "Bahrain", "OM": "Oman", "LU": "Luxembourg", "NL": "Netherlands", "BE": "Belgium", "BR": "Brazil", "DE": "Germany", "GB": "United Kingdom", "US": "United States", "MZ": "Mozambique", "CV": "Cape Verde"}

// Jooble API (needs free key). Used mainly for countries Adzuna doesn't cover.
func (f *Fetcher) Jooble(ctx context.Context, q Query) ([]*store.Job, error) {
	key := q.Secrets("jooble_key")
	if key == "" {
		return nil, fmt.Errorf("sem chave (Configurações → Fontes)")
	}
	adz := q.Secrets("adzuna_app_id") != ""
	var out []*store.Job
	for _, cc := range q.Countries {
		loc, ok := joobleLocations[cc]
		if !ok {
			continue
		}
		if _, covered := adzunaCountries[cc]; covered && adz {
			continue
		}
		for _, kw := range firstN(q.Keywords, 2) {
			body, _ := json.Marshal(map[string]any{"keywords": kw, "location": loc, "page": 1})
			b, err := f.get(ctx, "POST", "https://jooble.org/api/"+url.PathEscape(key), body, nil)
			if err != nil {
				return out, err
			}
			v, err := decode(b)
			if err != nil {
				continue
			}
			m, _ := v.(map[string]any)
			for _, x := range list(m["jobs"]) {
				j := newJob("Jooble", str(x, "link"), str(x, "title"), str(x, "company"), str(x, "location"), str(x, "snippet"))
				if j.Country == "" {
					j.Country = cc
				}
				j.SalaryText = str(x, "salary")
				j.JobType = mapJobType(str(x, "type"))
				j.PostedAt = timeOf(x, "updated")
				out = append(out, j)
			}
		}
	}
	return out, nil
}

// Gupy public portal API (Brazil).
func (f *Fetcher) Gupy(ctx context.Context, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for _, kw := range firstN(q.Keywords, 3) {
		b, err := f.get(ctx, "GET", "https://portal.api.gupy.io/api/v1/jobs?limit=30&jobName="+url.QueryEscape(kw), nil, nil)
		if err != nil {
			return out, err
		}
		v, err := decode(b)
		if err != nil {
			continue
		}
		m, _ := v.(map[string]any)
		for _, x := range list(m["data"]) {
			loc := joinNon(", ", str(x, "city"), str(x, "state"), str(x, "country"))
			if loc == "" {
				loc = "Brasil"
			}
			j := newJob("Gupy", str(x, "jobUrl"), str(x, "name"), str(x, "careerPageName"), loc, str(x, "description"))
			if j.Country == "" {
				j.Country = "BR"
			}
			j.Remote = j.Remote || boolv(x, "isRemoteWork")
			j.PostedAt = timeOf(x, "publishedDate")
			out = append(out, j)
		}
	}
	return out, nil
}

// Greenhouse public job boards.
func (f *Fetcher) Greenhouse(ctx context.Context, boards []string, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for _, bd := range boards {
		bd = strings.TrimSpace(bd)
		if bd == "" {
			continue
		}
		b, err := f.get(ctx, "GET", "https://boards-api.greenhouse.io/v1/boards/"+url.PathEscape(bd)+"/jobs?content=true", nil, nil)
		if err != nil {
			continue
		}
		v, _ := decode(b)
		m, _ := v.(map[string]any)
		for _, x := range list(m["jobs"]) {
			j := newJob("Greenhouse:"+bd, str(x, "absolute_url"), str(x, "title"), bd, str(x, "location"), str(x, "content"))
			j.PostedAt = timeOf(x, "updated_at")
			out = append(out, j)
		}
	}
	return filterKW(out, q.Keywords), nil
}

// Lever public postings.
func (f *Fetcher) Lever(ctx context.Context, companies []string, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for _, co := range companies {
		co = strings.TrimSpace(co)
		if co == "" {
			continue
		}
		b, err := f.get(ctx, "GET", "https://api.lever.co/v0/postings/"+url.PathEscape(co)+"?mode=json", nil, nil)
		if err != nil {
			continue
		}
		v, _ := decode(b)
		for _, x := range list(v) {
			cat, _ := x["categories"].(map[string]any)
			loc := ""
			if cat != nil {
				loc = str(cat, "location", "allLocations")
			}
			j := newJob("Lever:"+co, str(x, "hostedUrl"), str(x, "text"), co, loc, str(x, "descriptionPlain", "description")+"\n"+str(x, "additionalPlain"))
			if strings.EqualFold(str(x, "workplaceType"), "remote") {
				j.Remote = true
			}
			j.PostedAt = timeOf(x, "createdAt")
			out = append(out, j)
		}
	}
	return filterKW(out, q.Keywords), nil
}

// Ashby public job boards.
func (f *Fetcher) Ashby(ctx context.Context, boards []string, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for _, bd := range boards {
		bd = strings.TrimSpace(bd)
		if bd == "" {
			continue
		}
		b, err := f.get(ctx, "GET", "https://api.ashbyhq.com/posting-api/job-board/"+url.PathEscape(bd)+"?includeCompensation=true", nil, nil)
		if err != nil {
			continue
		}
		v, _ := decode(b)
		m, _ := v.(map[string]any)
		for _, x := range list(m["jobs"]) {
			j := newJob("Ashby:"+bd, str(x, "jobUrl", "applyUrl"), str(x, "title"), bd, str(x, "location"), str(x, "descriptionPlain", "descriptionHtml"))
			j.Remote = j.Remote || boolv(x, "isRemote")
			j.JobType = mapJobType(str(x, "employmentType"))
			j.PostedAt = timeOf(x, "publishedAt")
			out = append(out, j)
		}
	}
	return filterKW(out, q.Keywords), nil
}

// Recruitee public offers (many Dutch/European companies).
func (f *Fetcher) Recruitee(ctx context.Context, companies []string, q Query) ([]*store.Job, error) {
	var out []*store.Job
	for _, co := range companies {
		co = strings.TrimSpace(co)
		if co == "" {
			continue
		}
		b, err := f.get(ctx, "GET", "https://"+url.PathEscape(co)+".recruitee.com/api/offers/", nil, nil)
		if err != nil {
			continue
		}
		v, _ := decode(b)
		m, _ := v.(map[string]any)
		for _, x := range list(m["offers"]) {
			loc := joinNon(", ", str(x, "location", "city"), str(x, "country"))
			j := newJob("Recruitee:"+co, str(x, "careers_url", "url"), str(x, "title"), str(x, "company_name"), loc, str(x, "description")+"\n"+str(x, "requirements"))
			if j.Company == "" {
				j.Company = co
				j.Hash = Hash(j.Title, co)
				j.ID = j.Hash
			}
			if cc := strings.ToUpper(str(x, "country_code")); len(cc) == 2 {
				j.Country = cc
			}
			j.Remote = j.Remote || boolv(x, "remote")
			j.JobType = mapJobType(str(x, "employment_type_code"))
			j.PostedAt = timeOf(x, "published_at", "created_at")
			out = append(out, j)
		}
	}
	return filterKW(out, q.Keywords), nil
}

// ---------- RSS / Atom ----------

type rss struct {
	Items []struct {
		Title       string `xml:"title"`
		Link        string `xml:"link"`
		Description string `xml:"description"`
		PubDate     string `xml:"pubDate"`
		Region      string `xml:"region"`
	} `xml:"channel>item"`
	Entries []struct {
		Title string `xml:"title"`
		Link  struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
		Summary string `xml:"summary"`
		Content string `xml:"content"`
		Updated string `xml:"updated"`
	} `xml:"entry"`
}

// RSS reads any job RSS/Atom feed.
func (f *Fetcher) RSS(ctx context.Context, name, feed string, q Query) ([]*store.Job, error) {
	b, err := f.get(ctx, "GET", feed, nil, nil)
	if err != nil {
		return nil, err
	}
	var r rss
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	if err := dec.Decode(&r); err != nil {
		return nil, err
	}
	var out []*store.Job
	for _, it := range r.Items {
		title, company := it.Title, ""
		if i := strings.Index(title, ": "); i > 0 && i < 60 {
			company, title = title[:i], title[i+2:]
		}
		loc := it.Region
		if loc == "" {
			loc = locFromText(it.Description)
		}
		j := newJob(name, strings.TrimSpace(it.Link), title, company, loc, it.Description)
		if t, err := time.Parse(time.RFC1123Z, strings.TrimSpace(it.PubDate)); err == nil {
			j.PostedAt = t
		}
		out = append(out, j)
	}
	for _, e := range r.Entries {
		j := newJob(name, e.Link.Href, e.Title, "", locFromText(e.Summary+e.Content), e.Summary+"\n"+e.Content)
		j.PostedAt = timeOf(map[string]any{"u": e.Updated}, "u")
		out = append(out, j)
	}
	return filterKW(out, q.Keywords), nil
}

func locFromText(s string) string {
	if cc := DetectCountry(textx.Truncate(textx.HTMLToText(s), 600)); cc != "" {
		return store.CountryName(cc)
	}
	return ""
}

// ---------- helpers ----------

func mapJobType(s string) string {
	s = strings.ToLower(s)
	switch {
	case strings.Contains(s, "part"):
		return "part_time"
	case strings.Contains(s, "contract"), strings.Contains(s, "freelance"), strings.Contains(s, "contractor"):
		return "contract"
	case strings.Contains(s, "temp"), strings.Contains(s, "intern"):
		return "temporary"
	case strings.Contains(s, "full"), strings.Contains(s, "permanent"), strings.Contains(s, "vacancy_type_effective"):
		return "permanent"
	}
	return ""
}

func firstN(s []string, n int) []string {
	var out []string
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			out = append(out, x)
		}
		if len(out) == n {
			break
		}
	}
	return out
}

func joinNon(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
