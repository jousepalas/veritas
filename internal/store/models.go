package store

import (
	"time"

	"veritas/internal/profile"
)

// ---------- Global ----------

// Provider describes an LLM endpoint. API keys live in the encrypted secrets file.
type Provider struct {
	Key           string `json:"key"`
	Label         string `json:"label"`
	Kind          string `json:"kind"` // openai | anthropic
	BaseURL       string `json:"base_url"`
	Model         string `json:"model"`
	MinIntervalMs int    `json:"min_interval_ms"`
	Enabled       bool   `json:"enabled"`
	NeedsKey      bool   `json:"needs_key"`
}

// GlobalConfig is shared by all profiles.
type GlobalConfig struct {
	Providers   []Provider         `json:"providers"`
	AgentRoutes map[string]string  `json:"agent_routes"` // agent -> provider key ("" = automatic)
	DailyTime   string             `json:"daily_time"`   // HH:MM local
	Scheduler   bool               `json:"scheduler"`
	SearchAPI   string             `json:"search_api"` // "" | brave | tavily
	RatesToEUR  map[string]float64 `json:"rates_to_eur"`
	RatesNote   string             `json:"rates_note"`
}

func (c *GlobalConfig) applyDefaults() {
	if len(c.Providers) == 0 {
		c.Providers = []Provider{
			{Key: "gemini", Label: "Google Gemini", Kind: "openai", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Model: "gemini-flash-latest", MinIntervalMs: 4500, Enabled: true, NeedsKey: true},
			{Key: "openrouter", Label: "OpenRouter", Kind: "openai", BaseURL: "https://openrouter.ai/api/v1", Model: "meta-llama/llama-3.3-70b-instruct:free", MinIntervalMs: 3500, Enabled: true, NeedsKey: true},
			{Key: "mistral", Label: "Mistral", Kind: "openai", BaseURL: "https://api.mistral.ai/v1", Model: "mistral-small-latest", MinIntervalMs: 1500, Enabled: true, NeedsKey: true},
			{Key: "anthropic", Label: "Anthropic Claude", Kind: "anthropic", BaseURL: "https://api.anthropic.com", Model: "claude-haiku-5-5", MinIntervalMs: 500, Enabled: true, NeedsKey: true},
			{Key: "ollama", Label: "Ollama (local)", Kind: "openai", BaseURL: "http://localhost:11434/v1", Model: "qwen2.5:7b", MinIntervalMs: 0, Enabled: false, NeedsKey: false},
		}
	}
	if c.AgentRoutes == nil {
		c.AgentRoutes = map[string]string{}
	}
	if c.DailyTime == "" {
		c.DailyTime = "06:30"
	}
	if c.RatesToEUR == nil {
		// Approximate reference rates; editable in Settings.
		c.RatesToEUR = map[string]float64{"EUR": 1, "USD": 0.92, "GBP": 1.17, "BRL": 0.17, "AOA": 0.001, "AED": 0.25, "SAR": 0.245, "QAR": 0.25, "CHF": 1.05, "PLN": 0.23, "SGD": 0.69, "INR": 0.011, "JPY": 0.0062, "CAD": 0.67, "AUD": 0.60, "SEK": 0.087, "DKK": 0.134, "NOK": 0.086, "KWD": 3.0, "OMR": 2.4, "BHD": 2.45}
		c.RatesNote = "Taxas aproximadas de referência — atualize em Configurações."
	}
}

// AgentNames lists the agents that can be routed to providers.
var AgentNames = []string{"extract", "interview", "analyze", "write", "verify", "letter", "alerts", "fiscal", "business", "proposal", "coach", "research"}

// AgentLabels gives Portuguese labels.
var AgentLabels = map[string]string{
	"extract": "Extrator de perfil", "interview": "Entrevistador", "analyze": "Analista de vagas", "write": "Redator de CV",
	"verify": "Verificador de verdade", "letter": "Carta / proposta curta", "alerts": "Leitor de alertas por email",
	"fiscal": "Enquadramento fiscal", "business": "Estrategista / portfólio", "proposal": "Redator de propostas",
	"coach": "Coach de vendas", "research": "Analista de mercado",
}

// ---------- Profile config ----------

// Group is a country tab in the discovery panel.
type Group struct {
	Key       string   `json:"key"`
	Name      string   `json:"name"`
	Countries []string `json:"countries"` // ISO-2; "*" = everything else / remote worldwide
	Enabled   bool     `json:"enabled"`
}

// Weights for the 0-100 score.
type Weights struct {
	Stack   float64 `json:"stack"`
	Salary  float64 `json:"salary"`
	Remote  float64 `json:"remote"`
	Country float64 `json:"country"`
	Company float64 `json:"company"`
}

// SourcesConfig toggles collectors.
type SourcesConfig struct {
	Remotive    bool     `json:"remotive"`
	Arbeitnow   bool     `json:"arbeitnow"`
	RemoteOK    bool     `json:"remoteok"`
	Himalayas   bool     `json:"himalayas"`
	WWR         bool     `json:"wwr"`
	Adzuna      bool     `json:"adzuna"`
	Jooble      bool     `json:"jooble"`
	Gupy        bool     `json:"gupy"`
	Greenhouse  []string `json:"greenhouse"`
	Lever       []string `json:"lever"`
	Ashby       []string `json:"ashby"`
	Recruitee   []string `json:"recruitee"`
	RSS         []string `json:"rss"`
	GmailAlerts bool     `json:"gmail_alerts"`
	GmailLabel  string   `json:"gmail_label"`
}

// GenDefaults are the user's standing generation preferences.
type GenDefaults struct {
	Mode           string          `json:"mode"`          // auto | mixed | guided
	Template       string          `json:"template"`      // "" = automatic
	ToneCV         string          `json:"tone_cv"`       // "" = automatic | technical | strategic | leadership
	LetterTone     string          `json:"letter_tone"`   // direct | warm
	LetterLength   string          `json:"letter_length"` // short | medium | long
	LetterPolicy   string          `json:"letter_policy"` // when_needed | always | never
	Pages          int             `json:"pages"`
	ShowAge        map[string]bool `json:"show_age"`   // region -> show
	ShowPhoto      map[string]bool `json:"show_photo"` // region -> show
	NeverSidebarUS bool            `json:"never_sidebar_us"`
}

// ProfileConfig is per-profile.
type ProfileConfig struct {
	Keywords      []string           `json:"keywords"`
	Groups        []Group            `json:"groups"`
	PerGroup      int                `json:"per_group"`
	MinScore      int                `json:"min_score"`
	Weights       Weights            `json:"weights"`
	RemotePref    map[string]float64 `json:"remote_pref"`
	CompanyPrefs  map[string]int     `json:"company_prefs"`  // 1 like, 0 neutral, -1 avoid
	MinSalaryEUR  map[string]float64 `json:"min_salary_eur"` // group -> annual gross EUR
	MinHourlyEUR  float64            `json:"min_hourly_eur"`
	JobTypes      map[string]bool    `json:"job_types"` // permanent contract temporary part_time gig
	HolidayMode   bool               `json:"holiday_mode"`
	WorkAuth      map[string]string  `json:"work_auth"` // ISO-2 -> allowed | sponsorship | unknown
	CountryOrder  []string           `json:"country_order"`
	Sources       SourcesConfig      `json:"sources"`
	Gen           GenDefaults        `json:"gen"`
	AgentRoutes   map[string]string  `json:"agent_routes"`
	RetentionDays int                `json:"retention_days"`
	FollowUpDays  int                `json:"follow_up_days"`
	MaxEmailsDay  int                `json:"max_emails_day"`
	AnalyzePerRun int                `json:"analyze_per_run"`
}

// DefaultGroups are the tabs agreed in the design.
func DefaultGroups() []Group {
	return []Group{
		{Key: "nl", Name: "🇳🇱 Holanda", Countries: []string{"NL"}, Enabled: true},
		{Key: "ao", Name: "🇦🇴 Angola", Countries: []string{"AO"}, Enabled: true},
		{Key: "pt", Name: "🇵🇹 Portugal", Countries: []string{"PT"}, Enabled: true},
		{Key: "br", Name: "🇧🇷 Brasil", Countries: []string{"BR"}, Enabled: true},
		{Key: "weu", Name: "🇧🇪🇱🇺🇩🇪🇬🇧🇺🇸 Benelux · DE · UK · EUA", Countries: []string{"BE", "LU", "DE", "GB", "US"}, Enabled: true},
		{Key: "gulf", Name: "🇦🇪 Emirados & Golfo", Countries: []string{"AE", "SA", "QA", "KW", "BH", "OM"}, Enabled: true},
		{Key: "global", Name: "🌍 Global / Remoto", Countries: []string{"*"}, Enabled: true},
	}
}

// ApplyDefaults fills zero values.
func (c *ProfileConfig) ApplyDefaults() {
	if len(c.Groups) == 0 {
		c.Groups = DefaultGroups()
	}
	if c.PerGroup == 0 {
		c.PerGroup = 10
	}
	if c.MinScore == 0 {
		c.MinScore = 55
	}
	if c.Weights == (Weights{}) {
		c.Weights = Weights{Stack: 35, Salary: 20, Remote: 20, Country: 15, Company: 10}
	}
	if c.RemotePref == nil {
		c.RemotePref = map[string]float64{"remote": 1, "hybrid": 0.6, "onsite": 0.3}
	}
	if c.CompanyPrefs == nil {
		c.CompanyPrefs = map[string]int{"startup": 0, "scaleup": 0, "enterprise": 0, "consultancy": 0, "agency": 0, "public": 0}
	}
	if c.MinSalaryEUR == nil {
		c.MinSalaryEUR = map[string]float64{}
	}
	if c.JobTypes == nil {
		c.JobTypes = map[string]bool{"permanent": true, "contract": true, "temporary": false, "part_time": false, "gig": false}
	}
	if c.WorkAuth == nil {
		c.WorkAuth = map[string]string{}
	}
	if len(c.CountryOrder) == 0 {
		c.CountryOrder = []string{"nl", "ao", "pt", "br", "weu", "gulf", "global"}
	}
	if !c.Sources.Remotive && !c.Sources.Arbeitnow && !c.Sources.RemoteOK && !c.Sources.Himalayas && !c.Sources.Adzuna && !c.Sources.Jooble && c.Sources.GmailLabel == "" {
		c.Sources.Remotive, c.Sources.Arbeitnow, c.Sources.RemoteOK, c.Sources.Himalayas, c.Sources.WWR, c.Sources.Gupy = true, true, true, true, true, true
		c.Sources.Adzuna, c.Sources.Jooble = true, true
		c.Sources.GmailLabel = "job-alerts"
	}
	if c.Gen.Mode == "" {
		c.Gen.Mode = "mixed"
	}
	if c.Gen.LetterTone == "" {
		c.Gen.LetterTone = "direct"
	}
	if c.Gen.LetterLength == "" {
		c.Gen.LetterLength = "short"
	}
	if c.Gen.LetterPolicy == "" {
		c.Gen.LetterPolicy = "when_needed"
	}
	if c.Gen.Pages == 0 {
		c.Gen.Pages = 2
	}
	if c.Gen.ShowAge == nil {
		c.Gen.ShowAge = map[string]bool{"us": false, "eu": false, "gulf": true, "latam": false, "africa": true, "asia": true, "other": false}
	}
	if c.Gen.ShowPhoto == nil {
		c.Gen.ShowPhoto = map[string]bool{"us": false, "eu": true, "gulf": true, "latam": true, "africa": true, "asia": true, "other": false}
	}
	if c.AgentRoutes == nil {
		c.AgentRoutes = map[string]string{}
	}
	if c.RetentionDays == 0 {
		c.RetentionDays = 30
	}
	if c.FollowUpDays == 0 {
		c.FollowUpDays = 7
	}
	if c.MaxEmailsDay == 0 {
		c.MaxEmailsDay = 15
	}
	if c.AnalyzePerRun == 0 {
		c.AnalyzePerRun = 60
	}
}

// ---------- Master profile ----------

// MasterDoc wraps the profile with status.
type MasterDoc struct {
	Profile    profile.Profile `json:"profile"`
	Confirmed  bool            `json:"confirmed"`
	UpdatedAt  time.Time       `json:"updated_at"`
	Note       string          `json:"note,omitempty"`
	SourceLang string          `json:"source_lang,omitempty"`
}

// ---------- Jobs ----------

// Job statuses.
const (
	JobNew      = "new"
	JobApproved = "approved"
	JobRejected = "rejected"
	JobSaved    = "saved"
	JobApplied  = "applied"
)

// Salary is a normalized salary range.
type Salary struct {
	Min      float64 `json:"min"`
	Max      float64 `json:"max"`
	Currency string  `json:"currency"`
	Period   string  `json:"period"` // year | month | day | hour
}

// LangReq is a language requirement.
type LangReq struct {
	Language string `json:"language"`
	Level    string `json:"level"`
	Required bool   `json:"required"`
}

// JobAnalysis is produced by the analyst agent.
type JobAnalysis struct {
	Summary              string    `json:"summary"`
	CountryCode          string    `json:"country_code"`
	City                 string    `json:"city"`
	RemoteModel          string    `json:"remote_model"` // remote | hybrid | onsite
	RemoteRestriction    string    `json:"remote_restriction"`
	JobType              string    `json:"job_type"`      // permanent | contract | temporary | part_time | gig
	ContractType         string    `json:"contract_type"` // employment | eor | b2b_contractor | platform | agency | unknown
	Seniority            string    `json:"seniority"`
	MustHave             []string  `json:"must_have"`
	NiceToHave           []string  `json:"nice_to_have"`
	Languages            []LangReq `json:"languages"`
	VisaSponsorship      string    `json:"visa_sponsorship"` // yes | no | unknown
	WorkAuthRequired     string    `json:"work_auth_required"`
	Salary               Salary    `json:"salary"`
	CompanyType          string    `json:"company_type"`
	ApplyEmail           string    `json:"apply_email"`
	CoverLetterRequested bool      `json:"cover_letter_requested"`
	DurationWeeks        int       `json:"duration_weeks"`
	HoursPerWeek         int       `json:"hours_per_week"`
	StartImmediate       bool      `json:"start_immediate"`
	RedFlags             []string  `json:"red_flags"`
	FalseFreelance       []string  `json:"false_freelance_signals"`
	StackScore           float64   `json:"stack_score"` // 0..100
	Matched              []string  `json:"matched"`
	Missing              []string  `json:"missing"`
	MatchNotes           string    `json:"match_notes"`
	Keywords             []string  `json:"keywords"`
}

// Tag is a compatibility/warning label on a job card.
type Tag struct {
	Level string `json:"level"` // ok | warn | bad | info
	Text  string `json:"text"`
}

// Score is the explained 0-100 score.
type Score struct {
	Total   float64  `json:"total"`
	Stack   float64  `json:"stack"`
	Salary  float64  `json:"salary"`
	Remote  float64  `json:"remote"`
	Country float64  `json:"country"`
	Company float64  `json:"company"`
	Notes   []string `json:"notes"`
	Net     string   `json:"net"`
}

// Job is a discovered vacancy or project opportunity.
type Job struct {
	ID            string       `json:"id"`
	Kind          string       `json:"kind"` // job | project
	Source        string       `json:"source"`
	URL           string       `json:"url"`
	Title         string       `json:"title"`
	Company       string       `json:"company"`
	Location      string       `json:"location"`
	Country       string       `json:"country"`
	Group         string       `json:"group"`
	Remote        bool         `json:"remote"`
	JobType       string       `json:"job_type"`
	Description   string       `json:"description"`
	SalaryText    string       `json:"salary_text"`
	Salary        Salary       `json:"salary"`
	PostedAt      time.Time    `json:"posted_at"`
	FetchedAt     time.Time    `json:"fetched_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
	Hash          string       `json:"hash"`
	Status        string       `json:"status"`
	RejectReason  string       `json:"reject_reason"`
	PreScore      float64      `json:"pre_score"`
	Analysis      *JobAnalysis `json:"analysis,omitempty"`
	Score         *Score       `json:"score,omitempty"`
	Filtered      bool         `json:"filtered"`
	FilterReasons []string     `json:"filter_reasons"`
	Tags          []Tag        `json:"tags"`
	Seen          bool         `json:"seen"`
	AltSources    []string     `json:"alt_sources"`
}

// JobsDoc stores all jobs of a profile.
type JobsDoc struct {
	Jobs        map[string]*Job `json:"jobs"`
	LastRun     time.Time       `json:"last_run"`
	LastRunLog  []string        `json:"last_run_log"`
	LastVisit   time.Time       `json:"last_visit"`
	RejectStats map[string]int  `json:"reject_stats"`
	SeenEmails  map[string]bool `json:"seen_emails"`
	LastDaily   string          `json:"last_daily"`
	LastWeekly  string          `json:"last_weekly"`
}

// ---------- Applications ----------

// Application statuses.
const (
	AppDraft     = "draft"
	AppReady     = "ready"
	AppSent      = "sent"
	AppInterview = "interview"
	AppOffer     = "offer"
	AppRejected  = "rejected"
	AppWithdrawn = "withdrawn"
	AppNoReply   = "no_reply"
)

// AppStatusLabels in Portuguese.
var AppStatusLabels = map[string]string{
	AppDraft: "Rascunho", AppReady: "Pronta para enviar", AppSent: "Enviada", AppInterview: "Entrevista",
	AppOffer: "Oferta", AppRejected: "Recusada", AppWithdrawn: "Desistiu", AppNoReply: "Sem resposta",
}

// Claim is a generated sentence with references to facts.
type Claim struct {
	Text   string   `json:"text"`
	Refs   []string `json:"refs"`
	Status string   `json:"status,omitempty"` // ok | fixed | flagged | edited | removed
	Note   string   `json:"note,omitempty"`
}

// CVExp is a selected experience with tailored bullets.
type CVExp struct {
	ID      string  `json:"id"`
	Bullets []Claim `json:"bullets"`
}

// CVProj is a selected project.
type CVProj struct {
	ID    string  `json:"id"`
	Lines []Claim `json:"lines"`
}

// CVDoc is the tailored CV content.
type CVDoc struct {
	HeadlineID  string   `json:"headline_id"`
	Headline    string   `json:"headline"`
	Summary     []Claim  `json:"summary"`
	Highlights  []Claim  `json:"highlights"`
	Experiences []CVExp  `json:"experiences"`
	Projects    []CVProj `json:"projects"`
	Skills      []string `json:"skills"`
	Rationale   string   `json:"rationale"`
}

// LetterDoc is a cover letter or short proposal.
type LetterDoc struct {
	Kind       string  `json:"kind"` // letter | gig_proposal
	Subject    string  `json:"subject"`
	Greeting   string  `json:"greeting"`
	Paragraphs []Claim `json:"paragraphs"`
	Closing    string  `json:"closing"`
}

// GenConfig is the chosen configuration for one application.
type GenConfig struct {
	Mode         string   `json:"mode"`
	Template     string   `json:"template"` // minimal | sidebar | impact
	Variant      string   `json:"variant"`  // us | intl
	ToneCV       string   `json:"tone_cv"`
	Pages        int      `json:"pages"`
	WithLetter   bool     `json:"with_letter"`
	LetterTone   string   `json:"letter_tone"`
	LetterLength string   `json:"letter_length"`
	Format       string   `json:"format"` // cv | gig
	Emphasis     []string `json:"emphasis"`
	ShowAge      bool     `json:"show_age"`
	ShowPhoto    bool     `json:"show_photo"`
	Region       string   `json:"region"`
	Channel      string   `json:"channel"` // email | portal
	Rationale    []string `json:"rationale"`
}

// ATSReport is the deterministic ATS check.
type ATSReport struct {
	Coverage float64  `json:"coverage"`
	Found    []string `json:"found"`
	Missing  []string `json:"missing"`
	Words    int      `json:"words"`
	Warnings []string `json:"warnings"`
}

// Event is a tracker history entry.
type Event struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Application is a tailored CV+letter for one job.
type Application struct {
	ID           string            `json:"id"`
	JobID        string            `json:"job_id"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Status       string            `json:"status"`
	Config       GenConfig         `json:"config"`
	CV           *CVDoc            `json:"cv,omitempty"`
	Letter       *LetterDoc        `json:"letter,omitempty"`
	ATS          ATSReport         `json:"ats"`
	Files        map[string]string `json:"files"`
	EmailTo      string            `json:"email_to"`
	EmailFromJob bool              `json:"email_from_job"`
	Subject      string            `json:"subject"`
	SentAt       *time.Time        `json:"sent_at,omitempty"`
	FollowUpAt   *time.Time        `json:"follow_up_at,omitempty"`
	Notes        string            `json:"notes"`
	History      []Event           `json:"history"`
	Unverified   []string          `json:"unverified"` // edited text not backed by facts
}

// AppsDoc stores applications.
type AppsDoc struct {
	Apps    []*Application `json:"apps"`
	SentLog []time.Time    `json:"sent_log"`
}

// ---------- Interview ----------

// Question asked by the interviewer agent.
type Question struct {
	ID        string    `json:"id"`
	Topic     string    `json:"topic"`
	Question  string    `json:"question"`
	Context   string    `json:"context"`
	Answer    string    `json:"answer"`
	Status    string    `json:"status"` // open | answered | skipped | applied
	CreatedAt time.Time `json:"created_at"`
}

// InterviewDoc holds the profile interview.
type InterviewDoc struct {
	Questions []Question `json:"questions"`
}

// ---------- Business mode ----------

// Asset is a site, code base or text describing the user's work.
type Asset struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"` // url | code | text
	Name           string         `json:"name"`
	Ref            string         `json:"ref"`
	Confidential   bool           `json:"confidential"`
	UserSummary    string         `json:"user_summary"`
	Outcomes       string         `json:"outcomes"`
	Facts          []profile.Fact `json:"facts"`
	Stack          []string       `json:"stack"`
	FilesScanned   int            `json:"files_scanned"`
	SecretsRemoved int            `json:"secrets_removed"`
	Status         string         `json:"status"`
	CreatedAt      time.Time      `json:"created_at"`
}

// CaseStudy built from assets.
type CaseStudy struct {
	ID        string    `json:"id"`
	AssetID   string    `json:"asset_id"`
	Title     string    `json:"title"`
	Problem   []Claim   `json:"problem"`
	Solution  []Claim   `json:"solution"`
	Result    []Claim   `json:"result"`
	Stack     []string  `json:"stack"`
	CreatedAt time.Time `json:"created_at"`
}

// Offer is a service package.
type Offer struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Type        string  `json:"type"` // audit | sprint | retainer | hourly
	Description string  `json:"description"`
	PriceEUR    float64 `json:"price_eur"`
	Duration    string  `json:"duration"`
}

// Goal is the revenue target.
type Goal struct {
	AmountEUR     float64 `json:"amount_eur"`
	PeriodMonths  int     `json:"period_months"`
	Start         string  `json:"start"` // YYYY-MM
	MonthlyCapEUR float64 `json:"monthly_cap_eur"`
	HourlyRateEUR float64 `json:"hourly_rate_eur"`
	WinRate       float64 `json:"win_rate"` // 0..1
	HoursPerWeek  float64 `json:"hours_per_week"`
}

// Lead stages.
var LeadStages = []string{"lead", "contacted", "call", "proposal", "negotiation", "won", "lost"}

// LeadStageLabels in Portuguese.
var LeadStageLabels = map[string]string{"lead": "Lead", "contacted": "Contactado", "call": "Call", "proposal": "Proposta", "negotiation": "Negociação", "won": "Ganho", "lost": "Perdido"}

// Lead is a CRM entry.
type Lead struct {
	ID            string    `json:"id"`
	Company       string    `json:"company"`
	Person        string    `json:"person"`
	Source        string    `json:"source"`
	URL           string    `json:"url"`
	Need          string    `json:"need"`
	Notes         string    `json:"notes"`
	Stage         string    `json:"stage"`
	MonthlyEUR    float64   `json:"monthly_eur"`
	Months        int       `json:"months"`
	Probability   float64   `json:"probability"`
	NextAction    string    `json:"next_action"`
	NextActionAt  string    `json:"next_action_at"`
	JobID         string    `json:"job_id"`
	Brief         string    `json:"brief"`
	LostReason    string    `json:"lost_reason"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	Qualification string    `json:"qualification"`
	QualScore     float64   `json:"qual_score"`
}

// PriceOption is one of the three proposal tiers.
type PriceOption struct {
	Name     string  `json:"name"`
	PriceEUR float64 `json:"price_eur"`
	Billing  string  `json:"billing"`
	Scope    string  `json:"scope"`
}

// Proposal for a lead.
type Proposal struct {
	ID           string        `json:"id"`
	LeadID       string        `json:"lead_id"`
	CreatedAt    time.Time     `json:"created_at"`
	Title        string        `json:"title"`
	Context      []Claim       `json:"context"`
	Approach     []Claim       `json:"approach"`
	Proof        []Claim       `json:"proof"`
	Deliverables []string      `json:"deliverables"`
	Timeline     string        `json:"timeline"`
	Options      []PriceOption `json:"options"`
	Risks        []string      `json:"risks"`
	NextSteps    string        `json:"next_steps"`
}

// Msg is a roleplay message.
type Msg struct {
	Role string `json:"role"` // user | client | coach
	Text string `json:"text"`
}

// Roleplay is a practice session.
type Roleplay struct {
	ID        string    `json:"id"`
	LeadID    string    `json:"lead_id"`
	Scenario  string    `json:"scenario"`
	Messages  []Msg     `json:"messages"`
	Feedback  string    `json:"feedback"`
	CreatedAt time.Time `json:"created_at"`
}

// Note is a dated text produced by an agent (review, research, strategy).
type Note struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	Sources   []string  `json:"sources"`
	CreatedAt time.Time `json:"created_at"`
}

// BusinessDoc is the Business mode data.
type BusinessDoc struct {
	Enabled     bool            `json:"enabled"`
	Assets      []Asset         `json:"assets"`
	CaseStudies []CaseStudy     `json:"case_studies"`
	Strategy    Note            `json:"strategy"`
	Offers      []Offer         `json:"offers"`
	Goal        Goal            `json:"goal"`
	Leads       []Lead          `json:"leads"`
	Proposals   []Proposal      `json:"proposals"`
	Roleplays   []Roleplay      `json:"roleplays"`
	Reviews     []Note          `json:"reviews"`
	Research    []Note          `json:"research"`
	Checklist   map[string]bool `json:"checklist"`
}

// ---------- Fiscal ----------

// FiscalSettings is the declared situation (no ID numbers — those go to the vault).
type FiscalSettings struct {
	Residence      string             `json:"residence"`     // ISO-2
	Statuses       []string           `json:"statuses"`      // employee | self_employed
	Registrations  []string           `json:"registrations"` // nl_zzp | pt_independente | br_mei | br_me | ao_conta_propria | other
	Restrictions   []string           `json:"restrictions"`  // side_work_clause | non_solicitation | non_compete | permit_conditions
	Notes          string             `json:"notes"`
	EffectiveRates map[string]float64 `json:"effective_rates"` // employee | self_employed -> 0..1
	BillableHours  float64            `json:"billable_hours"`
	ExtrasPct      float64            `json:"extras_pct"`
	CostsYearEUR   float64            `json:"costs_year_eur"`
}

// Ficha is a versioned fiscal brief.
type Ficha struct {
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	VerifiedYear int       `json:"verified_year"`
	Text         string    `json:"text"`
	Confirmed    bool      `json:"confirmed"`
}

// FiscalDoc stores the fiscal layer data.
type FiscalDoc struct {
	Settings FiscalSettings `json:"settings"`
	Fichas   []Ficha        `json:"fichas"`
}
