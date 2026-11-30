package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mathwro/pim-manager/internal/azureauth"
)

// cliRefreshCompletedMsg reports one interactive `az login` from the
// post-activation Azure CLI sign-in refresh; remaining scopes run next.
type cliRefreshCompletedMsg struct {
	tenantID  string
	checkID   int
	remaining []string
	err       error
}

// cliRefreshScopes lists the `az login` scopes whose cached Azure CLI tokens
// miss a section's new access: ARM ("" is Azure CLI's default) for Azure
// roles, Graph for directory roles, and both for groups, which can grant either.
func cliRefreshScopes(section Section) []string {
	switch section {
	case SectionAzureResources:
		return []string{""}
	case SectionEntra:
		return []string{azureauth.GraphLoginScope}
	case SectionGroups:
		return []string{"", azureauth.GraphLoginScope}
	}
	return nil
}

func (m Model) canRefreshCLI() bool {
	return m.runtime.CLIRefreshCommand != nil && len(m.summary.activated) > 0 && !m.accountUnavailable() &&
		!m.checkingAuthentication && len(cliRefreshScopes(m.activeSection)) > 0
}

func (m Model) startCLIRefresh(scopes []string) (tea.Model, tea.Cmd) {
	if m.accountPrincipalID == "" {
		for _, auth := range []func(context.Context, bool, string) (azureauth.ARMAuthentication, error){m.runtime.ARMAuthentication, m.runtime.GraphAuthentication} {
			if auth == nil {
				continue
			}
			if checked, err := auth(m.tenantContext(), false, ""); err == nil && strings.TrimSpace(checked.PrincipalID) != "" {
				m.accountPrincipalID = strings.TrimSpace(checked.PrincipalID)
				break
			}
		}
	}
	command, err := m.runtime.CLIRefreshCommand(m.selectedTenant.ID, scopes[0])
	if err != nil {
		m.cliRefreshErr = err
		m.recordActivity("Azure CLI sign-in refresh could not start", true)
		m.updateSummaryViewportContent()
		return m, nil
	}
	m.cliRefreshErr = nil
	m.updateSummaryViewportContent()
	m.cliRefreshCheck++
	tenantID, checkID, remaining := m.selectedTenant.ID, m.cliRefreshCheck, scopes[1:]
	m.recordActivity("Refreshing Azure CLI sign-in", false)
	return m, tea.Exec(azureauth.PreserveDefaultSubscription(command, tenantID), func(err error) tea.Msg {
		return cliRefreshCompletedMsg{tenantID: tenantID, checkID: checkID, remaining: remaining, err: err}
	})
}

func (m Model) cliRefreshCompleted(msg cliRefreshCompletedMsg) (tea.Model, tea.Cmd) {
	if msg.tenantID != m.selectedTenant.ID || msg.checkID != m.cliRefreshCheck {
		return m, nil
	}
	// Azure CLI may now hand out different tokens, even after a partial refresh.
	m.resetARMTokens()
	if msg.err != nil {
		m.cliRefreshErr = msg.err
		m.recordActivity("Azure CLI sign-in refresh failed", true)
	} else if len(msg.remaining) > 0 {
		return m.startCLIRefresh(msg.remaining)
	} else {
		m.recordActivity("Azure CLI sign-in refreshed", false)
	}
	m.updateSummaryViewportContent()
	// The account check reports and clears the workflow if the sign-in switched principals.
	return m, m.startAccountCheck(true)
}

// cliRefreshNote explains stale Azure CLI tokens after activation and the
// commands that replace them.
func (m Model) cliRefreshNote() string {
	scopes := cliRefreshScopes(m.activeSection)
	if len(m.summary.activated) == 0 || len(scopes) == 0 {
		return ""
	}
	commands := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		command := "az login --tenant " + m.selectedTenant.ID + " --allow-no-subscriptions"
		if scope != "" {
			command += " --scope " + scope
		}
		commands = append(commands, "  "+command)
	}
	action := "Sign in again to pick up the new access:"
	if m.canRefreshCLI() {
		action = "Press l to sign in again and pick up the new access, or run:"
	}
	lines := []string{
		"Azure CLI can keep using tokens issued before this activation for up to 28 hours, so az may not show the new access yet.",
		action,
		strings.Join(commands, "\n"),
		"Setting AZURE_IDENTITY_DISABLE_CP1=1 makes az request 60-90 minute tokens instead, at the cost of Continuous Access Evaluation.",
	}
	note := mutedStyle.Render(strings.Join(lines, "\n"))
	if m.cliRefreshErr != nil {
		note += "\n" + dangerStyle.Render(fmt.Sprintf("Azure CLI sign-in refresh failed: %v", m.cliRefreshErr))
	}
	return note
}
