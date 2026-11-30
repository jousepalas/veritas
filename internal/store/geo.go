package store

import "strings"

// GroupFor returns the group key for a country code ("" = unknown/remote worldwide).
func (c ProfileConfig) GroupFor(country string) string {
	country = strings.ToUpper(country)
	global := ""
	for _, g := range c.Groups {
		for _, cc := range g.Countries {
			if cc == "*" {
				global = g.Key
				continue
			}
			if cc == country && country != "" {
				return g.Key
			}
		}
	}
	return global
}

// GroupName returns the display name of a group.
func (c ProfileConfig) GroupName(key string) string {
	for _, g := range c.Groups {
		if g.Key == key {
			return g.Name
		}
	}
	return key
}

// GroupRank returns 0 for the highest priority group.
func (c ProfileConfig) GroupRank(key string) int {
	for i, k := range c.CountryOrder {
		if k == key {
			return i
		}
	}
	return len(c.CountryOrder)
}

// RegionOf maps a country to a CV convention region.
func RegionOf(cc string) string {
	switch strings.ToUpper(cc) {
	case "US", "CA":
		return "us"
	case "AE", "SA", "QA", "KW", "BH", "OM":
		return "gulf"
	case "BR", "MX", "AR", "CL", "CO", "PE":
		return "latam"
	case "AO", "MZ", "ZA", "NG", "KE", "CV", "GH", "EG", "MA":
		return "africa"
	case "SG", "JP", "IN", "CN", "HK", "KR", "MY", "TH", "VN", "ID", "PH":
		return "asia"
	case "":
		return "other"
	}
	return "eu"
}

// CountryNames maps ISO-2 to Portuguese names for the UI.
var CountryNames = map[string]string{
	"NL": "Holanda", "AO": "Angola", "PT": "Portugal", "BR": "Brasil", "BE": "Bélgica", "LU": "Luxemburgo", "DE": "Alemanha",
	"GB": "Reino Unido", "US": "EUA", "AE": "Emirados", "SA": "Arábia Saudita", "QA": "Catar", "KW": "Kuwait", "BH": "Bahrein",
	"OM": "Omã", "FR": "França", "ES": "Espanha", "IT": "Itália", "IE": "Irlanda", "CH": "Suíça", "AT": "Áustria", "PL": "Polónia",
	"SE": "Suécia", "DK": "Dinamarca", "NO": "Noruega", "FI": "Finlândia", "CA": "Canadá", "MX": "México", "SG": "Singapura",
	"JP": "Japão", "IN": "Índia", "AU": "Austrália", "ZA": "África do Sul", "MZ": "Moçambique", "CV": "Cabo Verde", "CZ": "Chéquia",
	"RO": "Roménia", "GR": "Grécia", "HU": "Hungria", "EE": "Estónia", "LT": "Lituânia", "LV": "Letónia", "HK": "Hong Kong", "CN": "China",
	"MY": "Malásia", "AR": "Argentina", "CL": "Chile", "CO": "Colômbia", "NG": "Nigéria", "KE": "Quénia", "EG": "Egito", "MA": "Marrocos",
}

// CountryName returns a display name.
func CountryName(cc string) string {
	if n, ok := CountryNames[strings.ToUpper(cc)]; ok {
		return n
	}
	if cc == "" {
		return "Remoto / indefinido"
	}
	return cc
}
