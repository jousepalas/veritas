package collect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"veritas/internal/store"
)

type rewrite struct{ target *url.URL }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("X-Orig-Host", req.URL.Host)
	req.URL.Scheme, req.URL.Host = r.target.Scheme, r.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

var fixtures = map[string]string{
	"remotive.com":             `{"jobs":[{"id":1,"url":"https://remotive.com/1","title":"Senior Laravel Developer","company_name":"Acme","job_type":"full_time","publication_date":"2026-10-20T10:00:00","candidate_required_location":"Europe","salary":"€60k","description":"<p>Laravel and RabbitMQ</p>"}]}`,
	"www.arbeitnow.com":        `{"data":[{"slug":"x","company_name":"Berlin GmbH","title":"Backend Engineer (PHP)","description":"<p>PHP Laravel</p>","remote":false,"url":"https://arbeitnow.com/x","tags":["php"],"job_types":["full time"],"location":"Berlin","created_at":1761000000},{"slug":"y","company_name":"Other","title":"Nurse","description":"care","remote":false,"url":"https://arbeitnow.com/y","location":"Munich","created_at":1761000000}]}`,
	"remoteok.com":             `[{"legal":"notice"},{"id":"9","epoch":1761000000,"company":"Remote Co","position":"PHP Engineer","tags":["php","laravel"],"description":"Laravel","location":"Worldwide","salary_min":80000,"salary_max":100000,"url":"https://remoteok.com/9"}]`,
	"himalayas.app":            `{"jobs":[{"title":"Laravel Backend Developer","companyName":"Hima","employmentType":"Full Time","minSalary":70000,"maxSalary":90000,"currency":"EUR","locationRestrictions":["Portugal","Spain"],"description":"Laravel","pubDate":1761000000,"applicationLink":"https://himalayas.app/j/1"}]}`,
	"api.adzuna.com":           `{"results":[{"id":"1","title":"PHP Developer","company":{"display_name":"Dutch BV"},"location":{"display_name":"Rotterdam, Zuid-Holland"},"description":"Laravel","redirect_url":"https://adzuna/1","salary_min":50000,"salary_max":65000,"created":"2026-10-21T00:00:00Z","contract_type":"permanent"}]}`,
	"jooble.org":               `{"jobs":[{"title":"Desenvolvedor Laravel","location":"Luanda","snippet":"PHP Laravel","salary":"","source":"x","type":"Full-time","link":"https://jooble/1","company":"Angola Tech","updated":"2026-10-21T00:00:00"}]}`,
	"portal.api.gupy.io":       `{"data":[{"id":1,"name":"Desenvolvedor PHP Laravel","description":"Laravel","careerPageName":"Empresa BR","jobUrl":"https://gupy/1","city":"São Paulo","state":"SP","country":"Brasil","isRemoteWork":true,"publishedDate":"2026-10-21T00:00:00.000Z"}]}`,
	"boards-api.greenhouse.io": `{"jobs":[{"id":1,"title":"Backend Engineer, Laravel","absolute_url":"https://gh/1","location":{"name":"Amsterdam"},"updated_at":"2026-10-21T00:00:00-04:00","content":"&lt;p&gt;Laravel&lt;/p&gt;"}]}`,
	"api.lever.co":             `[{"id":"1","text":"Senior PHP Engineer","hostedUrl":"https://lever/1","categories":{"location":"Dubai, UAE","commitment":"Full-time"},"descriptionPlain":"Laravel","createdAt":1761000000000,"workplaceType":"onsite"}]`,
	"api.ashbyhq.com":          `{"jobs":[{"title":"Laravel Engineer","location":"London","isRemote":true,"jobUrl":"https://ashby/1","descriptionPlain":"Laravel","publishedAt":"2026-10-21T00:00:00Z","employmentType":"FullTime"}]}`,
	"acme.recruitee.com":       `{"offers":[{"id":1,"title":"Laravel Developer","careers_url":"https://acme.recruitee.com/o/1","location":"Utrecht","country_code":"NL","company_name":"Acme NL","remote":false,"description":"<p>Laravel</p>","requirements":"PHP","employment_type_code":"fulltime","published_at":"2026-10-21 00:00:00 UTC"}]}`,
	"weworkremotely.com":       `<?xml version="1.0"?><rss><channel><item><title>WWR Co: Senior Laravel Developer</title><link>https://wwr/1</link><description>&lt;p&gt;Laravel&lt;/p&gt;</description><pubDate>Tue, 21 Oct 2026 10:00:00 +0000</pubDate><region>Anywhere in the World</region></item></channel></rss>`,
}

func TestCollectors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Header.Get("X-Orig-Host")
		if strings.HasPrefix(r.URL.Path, "/v1/api/jobs/") && !strings.Contains(r.URL.Path, "/nl/") {
			w.Write([]byte(`{"results":[]}`))
			return
		}
		if b, ok := fixtures[host]; ok {
			w.Write([]byte(b))
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	u, _ := url.Parse(ts.URL)
	f := NewFetcher(t.TempDir())
	f.HTTP = &http.Client{Transport: rewrite{u}}
	q := Query{Keywords: []string{"Laravel", "PHP"}, Countries: []string{"NL", "AO"}, Secrets: func(k string) string {
		return map[string]string{"adzuna_app_id": "id", "adzuna_app_key": "k", "jooble_key": "j"}[k]
	}}
	ctx := context.Background()
	cases := []struct {
		name    string
		fn      func() (int, string, error)
		n       int
		country string
	}{
		{"remotive", wrap(f.Remotive(ctx, q)), 2, ""}, // 2 keywords → same job twice (deduped later)
		{"arbeitnow", wrap(f.Arbeitnow(ctx, q)), 3, "DE"},
		{"remoteok", wrap(f.RemoteOK(ctx, q)), 1, ""},
		{"himalayas", wrap(f.Himalayas(ctx, q)), 5, "PT"},
		{"adzuna", wrap(f.Adzuna(ctx, q)), 2, "NL"},
		{"jooble", wrap(f.Jooble(ctx, q)), 2, "AO"},
		{"gupy", wrap(f.Gupy(ctx, q)), 2, "BR"},
		{"greenhouse", wrap(f.Greenhouse(ctx, []string{"acme"}, q)), 1, "NL"},
		{"lever", wrap(f.Lever(ctx, []string{"acme"}, q)), 1, "AE"},
		{"ashby", wrap(f.Ashby(ctx, []string{"acme"}, q)), 1, "GB"},
		{"recruitee", wrap(f.Recruitee(ctx, []string{"acme"}, q)), 1, "NL"},
		{"rss", wrap(f.RSS(ctx, "WWR", "https://weworkremotely.com/x.rss", q)), 1, ""},
	}
	for _, c := range cases {
		n, cc, err := c.fn()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if n != c.n || cc != c.country {
			t.Errorf("%s: got %d jobs, country %q; want %d, %q", c.name, n, cc, c.n, c.country)
		}
	}
}

func wrap(jobs []*store.Job, err error) func() (int, string, error) {
	return func() (int, string, error) {
		cc := ""
		if len(jobs) > 0 {
			cc = jobs[0].Country
		}
		return len(jobs), cc, err
	}
}

func TestDetectCountry(t *testing.T) {
	for in, want := range map[string]string{
		"Rotterdam, Netherlands": "NL", "Porto Alegre, Brazil": "BR", "Porto": "PT", "Luanda": "AO", "Remote - US": "US",
		"Dubai, UAE": "AE", "Worldwide": "", "Berlin, DE": "DE", "London, UK": "GB", "São Paulo, SP": "BR", "Den Haag": "NL",
	} {
		if got := DetectCountry(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
