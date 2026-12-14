package media

import "strings"

// Languages are normalised to ISO 639-2/T three-letter codes ("deu", not
// "ger"), which is what Jellyfin mostly reports. Track metadata in the wild is
// messy ("en", "eng", "English", "ger", "German"), so everything goes through
// NormalizeLang before comparing.

type langInfo struct {
	code  string
	name  string
	alias []string
}

var languages = []langInfo{
	{"eng", "English", []string{"en", "english"}},
	{"deu", "German", []string{"de", "ger", "german", "deutsch"}},
	{"fra", "French", []string{"fr", "fre", "french", "francais", "français"}},
	{"spa", "Spanish", []string{"es", "spanish", "espanol", "español", "castellano"}},
	{"ita", "Italian", []string{"it", "italian", "italiano"}},
	{"hun", "Hungarian", []string{"hu", "hungarian", "magyar"}},
	{"jpn", "Japanese", []string{"ja", "jp", "japanese"}},
	{"kor", "Korean", []string{"ko", "korean"}},
	{"zho", "Chinese", []string{"zh", "chi", "chinese", "cmn", "mandarin"}},
	{"yue", "Cantonese", []string{"cantonese"}},
	{"rus", "Russian", []string{"ru", "russian"}},
	{"por", "Portuguese", []string{"pt", "portuguese", "pob", "pt-br"}},
	{"nld", "Dutch", []string{"nl", "dut", "dutch", "flemish"}},
	{"swe", "Swedish", []string{"sv", "swedish"}},
	{"nor", "Norwegian", []string{"no", "nb", "nob", "nn", "nno", "norwegian"}},
	{"dan", "Danish", []string{"da", "danish"}},
	{"fin", "Finnish", []string{"fi", "finnish"}},
	{"isl", "Icelandic", []string{"is", "ice", "icelandic"}},
	{"pol", "Polish", []string{"pl", "polish"}},
	{"ces", "Czech", []string{"cs", "cze", "czech"}},
	{"slk", "Slovak", []string{"sk", "slo", "slovak"}},
	{"slv", "Slovenian", []string{"sl", "slovenian", "slovene"}},
	{"hrv", "Croatian", []string{"hr", "croatian"}},
	{"srp", "Serbian", []string{"sr", "serbian"}},
	{"bos", "Bosnian", []string{"bs", "bosnian"}},
	{"bul", "Bulgarian", []string{"bg", "bulgarian"}},
	{"ron", "Romanian", []string{"ro", "rum", "romanian"}},
	{"ukr", "Ukrainian", []string{"uk", "ukrainian"}},
	{"ell", "Greek", []string{"el", "gre", "greek"}},
	{"tur", "Turkish", []string{"tr", "turkish"}},
	{"ara", "Arabic", []string{"ar", "arabic"}},
	{"heb", "Hebrew", []string{"he", "iw", "hebrew"}},
	{"fas", "Persian", []string{"fa", "per", "persian", "farsi"}},
	{"hin", "Hindi", []string{"hi", "hindi"}},
	{"tam", "Tamil", []string{"ta", "tamil"}},
	{"tel", "Telugu", []string{"te", "telugu"}},
	{"tha", "Thai", []string{"th", "thai"}},
	{"vie", "Vietnamese", []string{"vi", "vietnamese"}},
	{"ind", "Indonesian", []string{"id", "indonesian"}},
	{"msa", "Malay", []string{"ms", "may", "malay"}},
	{"fil", "Filipino", []string{"tl", "tgl", "tagalog", "filipino"}},
	{"est", "Estonian", []string{"et", "estonian"}},
	{"lav", "Latvian", []string{"lv", "latvian"}},
	{"lit", "Lithuanian", []string{"lt", "lithuanian"}},
	{"cat", "Catalan", []string{"ca", "catalan"}},
	{"eus", "Basque", []string{"eu", "baq", "basque"}},
	{"glg", "Galician", []string{"gl", "galician"}},
	{"gle", "Irish", []string{"ga", "irish"}},
	{"cym", "Welsh", []string{"cy", "wel", "welsh"}},
	{"afr", "Afrikaans", []string{"af", "afrikaans"}},
	{"zul", "Zulu", []string{"zu", "zulu"}},
	{"swa", "Swahili", []string{"sw", "swahili"}},
	{"lat", "Latin", []string{"la", "latin"}},
}

var langIndex = func() map[string]*langInfo {
	m := map[string]*langInfo{}
	for i := range languages {
		l := &languages[i]
		m[l.code] = l
		m[strings.ToLower(l.name)] = l
		for _, a := range l.alias {
			m[a] = l
		}
	}
	return m
}()

// NormalizeLang converts any common language label to a canonical ISO 639-2/T
// code. Unknown or undetermined values return "" (except unknown 3-letter
// codes, which are kept as-is so they still group correctly).
func NormalizeLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "und" || s == "unk" || s == "mis" || s == "zxx" || s == "mul" {
		return ""
	}
	if l, ok := langIndex[s]; ok {
		return l.code
	}
	// Region-qualified tags such as "en-US", "pt-BR", "es-419".
	if base, _, ok := strings.Cut(s, "-"); ok {
		if l, ok := langIndex[base]; ok {
			return l.code
		}
	}
	if len(s) == 3 {
		return s
	}
	return ""
}

// LangName returns a human readable name for a canonical code.
func LangName(code string) string {
	if code == "" {
		return "Unknown"
	}
	if l, ok := langIndex[code]; ok {
		return l.name
	}
	return strings.ToUpper(code)
}

// countryLang maps production countries (as Jellyfin/TMDB spell them) to the
// most likely original language. This is a heuristic: a US/UK co-production
// shot in English is by far the common case for "first country listed".
var countryLang = map[string]string{
	"united states of america": "eng", "united states": "eng", "usa": "eng", "us": "eng",
	"united kingdom": "eng", "uk": "eng", "great britain": "eng", "england": "eng", "scotland": "eng",
	"ireland": "eng", "canada": "eng", "australia": "eng", "new zealand": "eng",
	"germany": "deu", "west germany": "deu", "east germany": "deu", "austria": "deu",
	"france": "fra", "belgium": "fra", "luxembourg": "fra",
	"switzerland": "deu",
	"spain":       "spa", "mexico": "spa", "argentina": "spa", "chile": "spa", "colombia": "spa", "peru": "spa", "cuba": "spa", "uruguay": "spa", "venezuela": "spa",
	"italy":       "ita",
	"hungary":     "hun",
	"japan":       "jpn",
	"south korea": "kor", "korea, republic of": "kor", "korea": "kor", "republic of korea": "kor",
	"china": "zho", "taiwan": "zho", "people's republic of china": "zho",
	"hong kong": "yue", "hong kong sar china": "yue",
	"russia": "rus", "russian federation": "rus", "soviet union": "rus",
	"brazil": "por", "portugal": "por",
	"netherlands": "nld",
	"sweden":      "swe", "norway": "nor", "denmark": "dan", "finland": "fin", "iceland": "isl",
	"poland": "pol", "czech republic": "ces", "czechia": "ces", "czechoslovakia": "ces", "slovakia": "slk",
	"slovenia": "slv", "croatia": "hrv", "serbia": "srp", "bosnia and herzegovina": "bos",
	"bulgaria": "bul", "romania": "ron", "ukraine": "ukr", "greece": "ell", "turkey": "tur", "türkiye": "tur",
	"israel": "heb", "iran": "fas", "india": "hin", "thailand": "tha", "vietnam": "vie", "indonesia": "ind",
	"egypt": "ara", "saudi arabia": "ara", "lebanon": "ara", "morocco": "ara",
	"estonia": "est", "latvia": "lav", "lithuania": "lit", "philippines": "fil", "malaysia": "msa",
	"south africa": "eng",
}

// CountryLang returns the likely original language for a production country.
func CountryLang(country string) string {
	return countryLang[strings.ToLower(strings.TrimSpace(country))]
}
