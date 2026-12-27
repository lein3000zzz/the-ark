package auth

import (
	"strings"
	"unicode"
)

const maxAgentLength = 256

// cleanAgent makes a User-Agent header fit to be stored: it is whatever the client wrote.
func cleanAgent(raw string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}

		return r
	}, strings.ToValidUTF8(raw, ""))

	if len(clean) > maxAgentLength {
		clean = strings.ToValidUTF8(clean[:maxAgentLength], "")
	}

	return clean
}

type agentName struct{ token, name string }

// Browsers name others in their header for compatibility, so the order matters.
var (
	agentBrowsers = []agentName{
		{"Edg", "Edge"},
		{"OPR/", "Opera"},
		{"Firefox/", "Firefox"},
		{"FxiOS/", "Firefox"},
		{"Chrome/", "Chrome"},
		{"CriOS/", "Chrome"},
		{"Safari/", "Safari"},
		{"curl/", "curl"},
	}
	agentSystems = []agentName{
		{"iPhone", "iPhone"},
		{"iPad", "iPad"},
		{"Android", "Android"},
		{"Windows", "Windows"},
		{"Mac OS X", "macOS"},
		{"CrOS", "ChromeOS"},
		{"Linux", "Linux"},
	}
)

// DescribeAgent gives a browser a short name, such as Firefox on Linux.
func DescribeAgent(agent string) string {
	browser, system := findAgent(agentBrowsers, agent), findAgent(agentSystems, agent)

	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "":
		return browser
	case system != "":
		return system
	default:
		return "Unknown browser"
	}
}

func findAgent(names []agentName, agent string) string {
	for _, candidate := range names {
		if strings.Contains(agent, candidate.token) {
			return candidate.name
		}
	}

	return ""
}
