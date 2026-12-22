package apps

import (
	"net"
	"net/url"
	"strings"
	"unicode/utf8"
)

// webPage is the name of a Web item whose address has no site name.
const webPage = "Web page"

// knownSites name sites whose name isn't their main domain name, by host.
var knownSites = map[string]string{
	"outlook.office.com":      "Outlook",
	"outlook.office365.com":   "Outlook",
	"outlook.live.com":        "Outlook",
	"outlook.cloud.microsoft": "Outlook",
	"app.slack.com":           "Slack",
	"mail.google.com":         "Gmail",
	"calendar.google.com":     "Google Calendar",
	"chat.google.com":         "Google Chat",
	"docs.google.com":         "Google Docs",
	"drive.google.com":        "Google Drive",
	"keep.google.com":         "Google Keep",
	"meet.google.com":         "Google Meet",
	"gemini.google.com":       "Gemini",
	"music.youtube.com":       "YouTube Music",
	"teams.microsoft.com":     "Teams",
	"teams.live.com":          "Teams",
	"teams.cloud.microsoft":   "Teams",
	"m365.cloud.microsoft":    "Microsoft 365",
	"onedrive.live.com":       "OneDrive",
	"github.com":              "GitHub",
	"web.whatsapp.com":        "WhatsApp",
	"web.telegram.org":        "Telegram",
	"chat.openai.com":         "ChatGPT",
	"news.ycombinator.com":    "Hacker News",
	"vscode.dev":              "VS Code",
}

// siteNames are the capitalisations of sites' main names that capitalising
// the first letter doesn't give, by lower-case main name.
var siteNames = map[string]string{
	"github":        "GitHub",
	"gitlab":        "GitLab",
	"youtube":       "YouTube",
	"linkedin":      "LinkedIn",
	"chatgpt":       "ChatGPT",
	"openai":        "OpenAI",
	"whatsapp":      "WhatsApp",
	"paypal":        "PayPal",
	"icloud":        "iCloud",
	"duckduckgo":    "DuckDuckGo",
	"stackoverflow": "Stack Overflow",
	"clickup":       "ClickUp",
	"hubspot":       "HubSpot",
	"sharepoint":    "SharePoint",
	"bbc":           "BBC",
	"imdb":          "IMDb",
	"ebay":          "eBay",
}

// genericPrefixes are host labels that come before a site's name without
// naming anything, as in www.example.com or app.slack.com.
var genericPrefixes = map[string]bool{
	"www":    true,
	"www2":   true,
	"app":    true,
	"apps":   true,
	"web":    true,
	"m":      true,
	"mobile": true,
}

// secondLevels are the second-level labels that, under a two-letter country
// domain, make a two-part suffix such as co.uk or com.au.
var secondLevels = map[string]bool{
	"ac":   true,
	"co":   true,
	"com":  true,
	"edu":  true,
	"go":   true,
	"gov":  true,
	"govt": true,
	"ltd":  true,
	"me":   true,
	"ne":   true,
	"net":  true,
	"or":   true,
	"org":  true,
	"plc":  true,
	"sch":  true,
}

// WebName names a Web item from its address: the site's main name,
// capitalised ("https://app.slack.com/client" is "Slack",
// "https://outlook.office.com/mail/" is "Outlook").
//
// Some sites have fixed names ("mail.google.com" is "Gmail"). Otherwise
// generic first labels such as www, app, web, and m are ignored, and the
// main name is the label before the domain suffix, which may have two parts
// ("www.bbc.co.uk" is "BBC", "news.example.co.uk" is "Example"). An address
// without a scheme is read as https. An IP address or a single-label host
// such as localhost is returned as it is, and an address without a host
// gives "Web page".
func WebName(address string) string {
	host := hostOf(parseAddress(address))
	if host == "" {
		return webPage
	}
	if name, ok := knownSites[host]; ok {
		return name
	}
	if net.ParseIP(host) != nil {
		return host
	}
	labels := strings.Split(host, ".")
	if len(labels) == 1 {
		return host
	}
	suffix := suffixLen(labels)
	for len(labels) > suffix+1 && genericPrefixes[labels[0]] {
		labels = labels[1:]
	}
	if name, ok := knownSites[strings.Join(labels, ".")]; ok {
		return name
	}
	main := labels[0]
	if len(labels) > suffix {
		main = labels[len(labels)-suffix-1]
	}
	return siteName(main)
}

// parseAddress parses an address as Bench reads one: without spaces around
// it, and as https if it has no scheme. An empty address, or one that
// doesn't parse, gives an empty URL, which has no host.
func parseAddress(address string) *url.URL {
	address = strings.TrimSpace(address)
	if address != "" && !HasScheme(address) {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return &url.URL{}
	}
	return u
}

// hostOf returns an address's host in lower case, without a port or a final
// dot, or "" if it has none.
func hostOf(u *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// SameWebHost reports whether two web addresses are on the same host,
// ignoring case, a leading "www.", a final dot, and a port that's the
// scheme's default (80 for http, 443 for https). It compares hosts, not
// domains: a web app for mail.google.com isn't one for docs.google.com. An
// address without a scheme is read as https, and an empty address, or one
// that doesn't parse or has no host, is on no host, and so never the same.
func SameWebHost(a, b string) bool {
	ha := webHost(a)
	return ha != "" && ha == webHost(b)
}

// webHost returns an address's host as SameWebHost compares it: in lower
// case, without a leading "www." or a final dot, with its port if that isn't
// the scheme's default, or "" if it has none.
func webHost(address string) string {
	u := parseAddress(address)
	host := hostOf(u)
	if rest, ok := strings.CutPrefix(host, "www."); ok && rest != "" {
		host = rest
	}
	if host == "" {
		return ""
	}
	switch port, scheme := u.Port(), strings.ToLower(u.Scheme); {
	case port == "", port == "80" && scheme == "http", port == "443" && scheme == "https":
		return host
	default:
		return net.JoinHostPort(host, port)
	}
}

// HasScheme reports whether an address starts with a scheme followed by
// "://", such as "https://". An address can hold "://" further on without
// having a scheme, as "github.com/login?return_to=https://github.com" does.
func HasScheme(address string) bool {
	end := strings.Index(address, "://")
	if end <= 0 {
		return false
	}
	for i, r := range address[:end] {
		letter := 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
		other := '0' <= r && r <= '9' || r == '+' || r == '-' || r == '.'
		if !letter && (i == 0 || !other) {
			return false
		}
	}
	return true
}

// suffixLen returns how many labels at the end of a host are its domain
// suffix: 2 for suffixes such as co.uk, otherwise 1.
func suffixLen(labels []string) int {
	n := len(labels)
	if n >= 3 && len(labels[n-1]) == 2 && secondLevels[labels[n-2]] {
		return 2
	}
	return 1
}

// siteName capitalises a site's main name.
func siteName(main string) string {
	if name, ok := siteNames[main]; ok {
		return name
	}
	r, size := utf8.DecodeRuneInString(main)
	if size == 0 {
		return webPage
	}
	return strings.ToUpper(string(r)) + main[size:]
}
