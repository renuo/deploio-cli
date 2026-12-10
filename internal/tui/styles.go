package tui

import "github.com/charmbracelet/lipgloss"

var (
	cAccent = lipgloss.AdaptiveColor{Light: "#4F46E5", Dark: "#8E86FF"}
	cMuted  = lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#8A8FA3"}
	cFaint  = lipgloss.AdaptiveColor{Light: "#C9CDD6", Dark: "#454A5C"}
	cGood   = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"}
	cBad    = lipgloss.AdaptiveColor{Light: "#DC2626", Dark: "#F87171"}
	cWarn   = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	cInfo   = lipgloss.AdaptiveColor{Light: "#0369A1", Dark: "#38BDF8"}
	cOnFill = lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#14161F"}

	sAccent = lipgloss.NewStyle().Foreground(cAccent)
	sMuted  = lipgloss.NewStyle().Foreground(cMuted)
	sFaint  = lipgloss.NewStyle().Foreground(cFaint)
	sGood   = lipgloss.NewStyle().Foreground(cGood)
	sBad    = lipgloss.NewStyle().Foreground(cBad)
	sWarn   = lipgloss.NewStyle().Foreground(cWarn)
	sInfo   = lipgloss.NewStyle().Foreground(cInfo)
	sBold   = lipgloss.NewStyle().Bold(true)
	sTitle  = lipgloss.NewStyle().Bold(true).Foreground(cAccent)

	sBrand    = lipgloss.NewStyle().Bold(true).Foreground(cOnFill).Background(cAccent).Padding(0, 1)
	sSelected = lipgloss.NewStyle().Bold(true).Foreground(cOnFill).Background(cAccent)
	sTabOn    = lipgloss.NewStyle().Bold(true).Foreground(cOnFill).Background(cAccent).Padding(0, 1)
	sTabOff   = lipgloss.NewStyle().Foreground(cMuted).Padding(0, 1)
	sKey      = lipgloss.NewStyle().Bold(true).Foreground(cAccent)
)

// stateStyle picks the color for a status word from the API.
func stateStyle(state string) lipgloss.Style {
	switch state {
	case "ready", "available", "success", "succeeded", "True", "verified", "Issued", "on":
		return sGood
	case "error", "failed", "failure", "not ready", "False", "crashed", "unverified":
		return sBad
	case "building", "running", "pending", "progressing", "replaced", "partially verified", "deploying":
		return sWarn
	case "paused", "superseded", "off", "-", "":
		return sMuted
	}
	return sInfo
}
