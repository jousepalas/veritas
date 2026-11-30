package collect

import (
	"regexp"
	"strings"
)

type ccPat struct {
	re *regexp.Regexp
	cc string
}

var ccTable = []struct {
	cc    string
	words string
}{
	{"NL", `netherlands|the netherlands|nederland|holland|amsterdam|rotterdam|utrecht|the hague|den haag|'s-gravenhage|eindhoven|rijswijk|delft|leiden|groningen|haarlem|nijmegen|arnhem|breda|tilburg|amersfoort|zwolle|almere|hilversum|schiphol`},
	{"AO", `angola|luanda|benguela|huambo|lobito`},
	{"PT", `portugal|lisboa|lisbon|porto|braga|coimbra|aveiro|faro|funchal|setúbal|setubal`},
	{"BR", `brazil|brasil|são paulo|sao paulo|rio de janeiro|belo horizonte|curitiba|porto alegre|recife|florianópolis|florianopolis|campinas|brasília|brasilia|salvador|fortaleza|goiânia|goiania`},
	{"BE", `belgium|belgië|belgie|belgique|brussels|bruxelles|brussel|antwerp|antwerpen|ghent|gent|leuven|liège|liege|mechelen`},
	{"LU", `luxembourg|luxemburg`},
	{"DE", `germany|deutschland|berlin|munich|münchen|muenchen|hamburg|frankfurt|cologne|köln|koeln|stuttgart|düsseldorf|dusseldorf|leipzig|dresden|nuremberg|nürnberg|bonn|karlsruhe|hannover`},
	{"GB", `united kingdom|\buk\b|england|london|manchester|edinburgh|scotland|bristol|cambridge|birmingham|glasgow|leeds|oxford|wales|belfast`},
	{"US", `united states|\busa\b|\bu\.s\.|new york|san francisco|seattle|austin|boston|chicago|los angeles|denver|atlanta|miami|washington, dc|san diego|dallas|houston|philadelphia|portland, or|silicon valley|bay area|remote - us|remote \(us\)|us remote|us-based`},
	{"AE", `united arab emirates|\buae\b|dubai|abu dhabi|sharjah|ajman`},
	{"SA", `saudi|riyadh|jeddah|dammam|ksa`},
	{"QA", `qatar|doha`},
	{"KW", `kuwait`},
	{"BH", `bahrain|manama`},
	{"OM", `\boman\b|muscat`},
	{"FR", `france|paris|lyon|marseille|toulouse|nantes|lille|bordeaux`},
	{"ES", `spain|españa|madrid|barcelona|valencia|sevilla|málaga|malaga`},
	{"IT", `italy|italia|milan|milano|rome|roma|turin|torino`},
	{"IE", `ireland|dublin|cork|galway`},
	{"CH", `switzerland|schweiz|suisse|zurich|zürich|geneva|genève|basel|lausanne|bern`},
	{"AT", `austria|österreich|vienna|wien|graz|linz`},
	{"PL", `poland|polska|warsaw|warszawa|kraków|krakow|wrocław|wroclaw|gdańsk|gdansk|poznań|poznan`},
	{"SE", `sweden|sverige|stockholm|gothenburg|göteborg|malmö|malmo`},
	{"DK", `denmark|danmark|copenhagen|københavn|aarhus`},
	{"NO", `norway|norge|oslo|bergen`},
	{"FI", `finland|suomi|helsinki|espoo|tampere`},
	{"CZ", `czech|czechia|prague|praha|brno`},
	{"RO", `romania|bucharest|bucurești|cluj`},
	{"EE", `estonia|tallinn`},
	{"LT", `lithuania|vilnius`},
	{"GR", `greece|athens`},
	{"HU", `hungary|budapest`},
	{"CA", `canada|toronto|vancouver|montreal|montréal|ottawa|calgary`},
	{"MX", `mexico|méxico|ciudad de méxico|guadalajara|monterrey`},
	{"SG", `singapore`},
	{"JP", `japan|tokyo|osaka|kyoto`},
	{"IN", `india|bangalore|bengaluru|mumbai|delhi|hyderabad|pune|chennai|gurgaon|noida`},
	{"AU", `australia|sydney|melbourne|brisbane|perth`},
	{"ZA", `south africa|cape town|johannesburg|durban`},
	{"MZ", `mozambique|moçambique|maputo`},
	{"CV", `cape verde|cabo verde|praia`},
	{"HK", `hong kong`},
	{"MY", `malaysia|kuala lumpur`},
	{"AR", `argentina|buenos aires`},
	{"CL", `chile|santiago de chile`},
	{"CO", `colombia|bogotá|bogota|medellín|medellin`},
	{"NG", `nigeria|lagos|abuja`},
	{"KE", `kenya|nairobi`},
	{"EG", `egypt|cairo`},
	{"MA", `morocco|casablanca|rabat`},
}

var ccPats []ccPat

func init() {
	for _, t := range ccTable {
		ccPats = append(ccPats, ccPat{regexp.MustCompile(`(?i)(^|[^a-zà-ÿ])(` + t.words + `)([^a-zà-ÿ]|$)`), t.cc})
	}
}

var worldwideRe = regexp.MustCompile(`(?i)\b(worldwide|anywhere|global|work from anywhere)\b`)

// DetectCountry guesses an ISO-2 code from free location text.
// Returns "" for worldwide/ambiguous remote.
func DetectCountry(loc string) string {
	loc = strings.TrimSpace(loc)
	if loc == "" || worldwideRe.MatchString(loc) {
		return ""
	}
	best := ""
	bestPos, bestLen := 1<<30, 0
	for _, p := range ccPats {
		if m := p.re.FindStringIndex(loc); m != nil {
			l := m[1] - m[0]
			if m[0] < bestPos || (m[0] == bestPos && l > bestLen) {
				best, bestPos, bestLen = p.cc, m[0], l
			}
		}
	}
	if best == "" {
		// two-letter country code at the end, e.g. "Berlin, DE"
		parts := strings.FieldsFunc(loc, func(r rune) bool { return r == ',' || r == '/' || r == '|' || r == '(' || r == ')' })
		if len(parts) > 0 {
			last := strings.ToUpper(strings.TrimSpace(parts[len(parts)-1]))
			if len(last) == 2 && last >= "AA" && last <= "ZZ" {
				return last
			}
		}
	}
	return best
}

// IsEuropeRemote detects "Remote Europe/EMEA/EU".
func IsEuropeRemote(loc string) bool {
	l := strings.ToLower(loc)
	return strings.Contains(l, "europe") || strings.Contains(l, "emea") || strings.Contains(l, " eu") || strings.HasPrefix(l, "eu") || strings.Contains(l, "cet")
}
