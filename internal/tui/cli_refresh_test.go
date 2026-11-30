package tui

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mathwro/pim-manager/internal/azureauth"
	"github.com/mathwro/pim-manager/internal/pim"
)

type cliRefreshCall struct{ tenantID, scope string }

func cliRefreshSummaryModel(section Section, status pim.ActivationStatus, calls *[]cliRefreshCall) Model {
	model := NewModel(Runtime{
		CLIRefreshCommand: func(tenantID, scope string) (*exec.Cmd, error) {
			*calls = append(*calls, cliRefreshCall{tenantID, scope})
			return exec.Command("az"), nil
		},
		CheckAccount: func(context.Context) (azureauth.AccountHealth, error) {
			return azureauth.AccountHealth{TenantID: "tenant-1", PrincipalID: "user-2"}, nil
		},
	})
	model.selectedTenant = azureauth.Tenant{ID: "tenant-1"}
	model.accountPrincipalID = "user-1"
	model.activeSection = section
	model.screen = ScreenSummary
	model.summary = newSummary([]pim.ActivationResult{{Assignment: pim.EligibleAssignment{ID: "a", DisplayName: "Role"}, Status: status}})
	model.syncSummaryViewportSize()
	model.refreshSummaryViewport()
	return model
}

func pressSummaryKey(model Model, key string) (Model, tea.Cmd) {
	next, cmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return next.(Model), cmd
}

func TestSummaryCLIRefreshRunsSectionLoginsThenDetectsPrincipalDrift(t *testing.T) {
	for _, tc := range []struct {
		section Section
		scopes  []string
	}{
		{SectionAzureResources, []string{""}},
		{SectionEntra, []string{azureauth.GraphLoginScope}},
		{SectionGroups, []string{"", azureauth.GraphLoginScope}},
	} {
		t.Run(string(tc.section), func(t *testing.T) {
			var calls []cliRefreshCall
			resets := 0
			model := cliRefreshSummaryModel(tc.section, pim.ActivationStatusActivated, &calls)
			model.runtime.ResetARMTokens = func() { resets++ }
			for _, scope := range tc.scopes {
				want := "az login --tenant tenant-1"
				if scope != "" {
					want += " --scope " + scope
				}
				if !strings.Contains(model.View(), want) {
					t.Fatalf("summary should show %q:\n%s", want, model.View())
				}
			}

			model, cmd := pressSummaryKey(model, "l")
			for index := range tc.scopes {
				if cmd == nil || len(calls) != index+1 {
					t.Fatalf("expected az login %d to run, calls=%#v", index+1, calls)
				}
				next, follow := model.Update(cliRefreshCompletedMsg{tenantID: "tenant-1", checkID: model.cliRefreshCheck, remaining: tc.scopes[index+1:]})
				model, cmd = next.(Model), follow
			}
			wantCalls := make([]cliRefreshCall, 0, len(tc.scopes))
			for _, scope := range tc.scopes {
				wantCalls = append(wantCalls, cliRefreshCall{"tenant-1", scope})
			}
			if !reflect.DeepEqual(calls, wantCalls) || resets == 0 {
				t.Fatalf("calls = %#v, want %#v; ARM token resets = %d", calls, wantCalls, resets)
			}

			// The follow-up account check catches a sign-in as a different user.
			model, _ = advanceActivityCommand(t, model, cmd)
			if model.err == nil || !strings.Contains(model.err.Error(), "principal changed from user-1 to user-2") || len(model.summary.results) != 0 {
				t.Fatalf("expected principal drift to clear the workflow, err=%v summary=%#v", model.err, model.summary.results)
			}
		})
	}
}

func TestSummaryCLIRefreshFailureStopsRemainingLogins(t *testing.T) {
	var calls []cliRefreshCall
	model := cliRefreshSummaryModel(SectionGroups, pim.ActivationStatusActivated, &calls)
	model, _ = pressSummaryKey(model, "l")

	stale := cliRefreshCompletedMsg{tenantID: "tenant-1", checkID: model.cliRefreshCheck - 1, remaining: []string{azureauth.GraphLoginScope}}
	next, cmd := model.Update(stale)
	model = next.(Model)
	if cmd != nil || len(calls) != 1 {
		t.Fatalf("stale refresh result must be ignored, calls=%#v", calls)
	}

	next, cmd = model.Update(cliRefreshCompletedMsg{tenantID: "tenant-1", checkID: model.cliRefreshCheck, remaining: []string{azureauth.GraphLoginScope}, err: errors.New("exit status 1")})
	model = next.(Model)
	if len(calls) != 1 || cmd == nil {
		t.Fatalf("failed login must skip the Graph login and recheck the account, calls=%#v", calls)
	}
	if view := model.View(); !strings.Contains(view, "Azure CLI sign-in refresh failed: exit status 1") {
		t.Fatalf("summary should report the failed refresh:\n%s", view)
	}
}

func TestSummaryCLIRefreshRequiresActivatedResult(t *testing.T) {
	var calls []cliRefreshCall
	model := cliRefreshSummaryModel(SectionAzureResources, pim.ActivationStatusPendingApproval, &calls)
	model, cmd := pressSummaryKey(model, "l")
	if cmd != nil || len(calls) != 0 || strings.Contains(model.View(), "az login --tenant") {
		t.Fatalf("pending approval grants no access yet; refresh must not be offered, calls=%#v", calls)
	}
}
