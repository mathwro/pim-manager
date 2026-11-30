package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mathwro/pim-manager/internal/activation"
	"github.com/mathwro/pim-manager/internal/arm"
	"github.com/mathwro/pim-manager/internal/azureauth"
	"github.com/mathwro/pim-manager/internal/graph"
	"github.com/mathwro/pim-manager/internal/pim"
)

type Screen string

const (
	ScreenTenants      Screen = "tenants"
	ScreenGraphConnect Screen = "graph_connect"
	ScreenHome         Screen = "home"
	ScreenAssignments  Screen = "assignments"
	ScreenScope        Screen = "scope"
	ScreenDetails      Screen = "details"
	ScreenActivation   Screen = "activation"
	ScreenConfirmation Screen = "confirmation"
	ScreenProgress     Screen = "progress"
	ScreenSummary      Screen = "summary"
)

type Section string

const (
	SectionEntra          Section = "Entra Roles"
	SectionAzureResources Section = "Azure Resources"
	SectionGroups         Section = "Groups"
)

type Runtime struct {
	Entra          AssignmentProvider
	AzureResources AssignmentProvider
	Groups         AssignmentProvider
	Tenants        TenantProvider
	StepUpCommand  func(string, bool, string) (*exec.Cmd, error)
	// CLIRefreshCommand builds the interactive `az login` that replaces cached Azure CLI tokens after activation.
	CLIRefreshCommand   func(tenantID, scope string) (*exec.Cmd, error)
	ARMAuthentication   func(context.Context, bool, string) (azureauth.ARMAuthentication, error)
	CheckUpdate         func(context.Context) (string, error)
	CheckAccount        func(context.Context) (azureauth.AccountHealth, error)
	GraphConnect        func(context.Context) error
	GraphConnected      func(context.Context) bool
	GraphAuthentication func(context.Context, bool, string) (azureauth.ARMAuthentication, error)
	ResetGraph          func()
	// ResetARMTokens drops cached read-only ARM tokens (refresh, account or principal change).
	ResetARMTokens func()
}

type AssignmentProvider interface {
	Discover(context.Context) ([]pim.EligibleAssignment, error)
	Activate(context.Context, pim.ActivationRequest) (pim.ActivationResult, error)
}

type assignmentPreparer interface {
	Prepare(context.Context, []pim.EligibleAssignment) ([]pim.EligibleAssignment, error)
}

type TenantProvider interface {
	Tenants(context.Context) ([]azureauth.Tenant, error)
}

type Model struct {
	runtime                Runtime
	screen                 Screen
	selectedSection        Section
	activeSection          Section
	sections               []Section
	sectionIndex           int
	query                  string
	searchMode             bool
	listCursor             int
	assignmentList         assignmentList
	form                   activationForm
	formField              activationFormField
	justification          textarea.Model
	duration               textinput.Model
	durationIndex          int
	spinner                spinner.Model
	summaryViewport        viewport.Model
	detailsViewport        viewport.Model
	summary                summary
	activityEntries        []activityEntry
	operationStarted       map[string]time.Time
	batchJustification     string
	batchDurations         map[string]string
	activationTotal        int
	activationDone         int
	activationCurrent      string
	activationGeneration   int
	activationAccountErr   error
	activationContext      context.Context
	activationCancel       context.CancelFunc
	loading                bool
	checkingAuthentication bool
	authenticationCheck    int
	checkingTenants        bool
	tenantCheck            int
	tenantCheckCtx         context.Context
	tenantCancel           context.CancelFunc
	tenants                []azureauth.Tenant
	tenantIndex            int
	selectedTenant         azureauth.Tenant
	tenantErr              error
	accountCheckedAt       time.Time
	accountHealth          azureauth.AccountHealth
	accountErr             error
	accountPrincipalID     string
	checkingAccount        bool
	accountCheck           int
	accountCancel          context.CancelFunc
	accountRecoverySection Section
	refreshingTenants      bool
	availableUpdate        string
	updateContext          context.Context
	updateCancel           context.CancelFunc
	discoveryCheck         int
	discoveryCancel        context.CancelFunc
	graphConnecting        bool
	graphConnectCheck      int
	graphCancel            context.CancelFunc
	authenticationCancel   context.CancelFunc
	discoveryCancelKey     discoveryKey
	discoveryCache         map[discoveryKey]discoveryEntry
	policiesReady          bool
	preparingPolicies      bool
	waitingForPolicies     bool
	// policyTargets maps assignment IDs to the scopes of the in-flight Azure policy load.
	policyTargets map[string]string
	// policyPrefetch marks that in-flight load as a background prefetch nobody waits on.
	policyPrefetch  bool
	scopePicker     scopePickerState
	cliRefreshCheck int
	cliRefreshErr   error
	err             error
	helpVisible     bool
	width           int
	height          int
}

type activationFormField int

const (
	formFieldJustification activationFormField = iota
	formFieldDuration
)

type discoveryKey struct {
	tenantID string
	section  Section
}

type discoveryEntry struct {
	assignments  []pim.EligibleAssignment
	basePolicies map[string]pim.EligibleAssignment
	// scopeIndexes holds complete descendant hierarchies by root scope key.
	scopeIndexes  map[string][]pim.Scope
	policiesReady bool
	generation    int
}

type assignmentsDiscoveredMsg struct {
	assignments []pim.EligibleAssignment
	tenantID    string
	checkID     int
	section     Section
	err         error
}

type assignmentsPreparedMsg struct {
	assignments []pim.EligibleAssignment
	key         discoveryKey
	generation  int
	err         error
}

type activationCompletedMsg struct {
	results    []pim.ActivationResult
	accountErr error
	tenantID   string
	generation int
}

type activationItemStartedMsg struct {
	assignment pim.EligibleAssignment
	tenantID   string
	generation int
	index      int
	activate   tea.Cmd
}

type activationItemResultMsg struct {
	result     pim.ActivationResult
	accountErr error
	tenantID   string
	generation int
	index      int
	next       tea.Cmd
}

type stepUpCompletedMsg struct {
	selected    []pim.EligibleAssignment
	origin      Screen
	principalID string
	tenantID    string
	checkID     int
	err         error
}

type authenticationCheckedMsg struct {
	selected              []pim.EligibleAssignment
	authentication        azureauth.ARMAuthentication
	mfaRequired           bool
	authenticationContext string
	afterStepUp           bool
	expectedPrincipalID   string
	checkID               int
	origin                Screen
	err                   error
}

type tenantsCheckedMsg struct {
	tenants []azureauth.Tenant
	checkID int
	err     error
}

type updateCheckedMsg struct {
	version string
	err     error
}

func NewModel(runtime Runtime) Model {
	justification := textarea.New()
	justification.Prompt = ""
	justification.FocusedStyle.CursorLine = justification.FocusedStyle.Base
	justification.FocusedStyle.Placeholder = mutedStyle
	justification.BlurredStyle.Placeholder = mutedStyle
	justification.Placeholder = "Why is this access needed?"
	justification.CharLimit = 500
	justification.ShowLineNumbers = false
	justification.SetHeight(3)

	duration := textinput.New()
	duration.Prompt = ""
	duration.CharLimit = 20

	activity := spinner.New()
	activity.Spinner = spinner.Line
	activity.Style = spinnerStyle

	model := Model{
		runtime:         runtime,
		screen:          ScreenHome,
		selectedSection: SectionAzureResources,
		sections:        []Section{SectionAzureResources, SectionEntra, SectionGroups},
		assignmentList:  newAssignmentList(nil),
		discoveryCache:  make(map[discoveryKey]discoveryEntry),
		policiesReady:   true,
		form:            activationForm{durations: map[string]string{}},
		formField:       formFieldJustification,
		justification:   justification,
		duration:        duration,
		spinner:         activity,
		summaryViewport: viewport.New(0, 0),
		detailsViewport: viewport.New(0, 0),
		width:           96,
		height:          30,
	}
	if runtime.Tenants != nil {
		model.screen = ScreenTenants
		model.checkingTenants = true
		model.tenantCheck = 1
		model.tenantCheckCtx, model.tenantCancel = context.WithTimeout(context.Background(), 30*time.Second)
		model.beginOperation("tenants")
		model.recordActivity("Loading tenants", false)
	}
	if runtime.CheckUpdate != nil {
		model.updateContext, model.updateCancel = context.WithTimeout(context.Background(), 10*time.Second)
	}
	model.resizeComponents()
	return model
}

func (m Model) Init() tea.Cmd {
	var commands []tea.Cmd
	if m.runtime.Tenants != nil {
		commands = append(commands, m.checkTenants(m.tenantCheck), m.spinner.Tick)
	}
	if m.runtime.CheckUpdate != nil {
		commands = append(commands, m.checkUpdate())
	}
	if len(commands) == 0 {
		return nil
	}
	return tea.Batch(commands...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch typed := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = typed.Width
		m.height = typed.Height
		m.resizeComponents()
		return m, nil
	case spinner.TickMsg:
		if !m.loading && !m.checkingAuthentication && !m.checkingTenants && !m.checkingAccount && !m.preparingPolicies && !m.waitingForPolicies && !m.graphConnecting && !m.scopePicker.loading && !m.scopePicker.preparing && !m.scopePicker.descLoading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(typed)
		m.syncSummaryViewportSize()
		return m, cmd
	case updateCheckedMsg:
		m.cancelUpdateCheck()
		if typed.err == nil {
			m.availableUpdate = strings.TrimSpace(typed.version)
		}
		return m, nil
	case accountCheckedMsg:
		return m.accountChecked(typed)
	case graphConnectedMsg:
		return m.graphConnected(typed)
	case childScopesDiscoveredMsg:
		return m.handleChildScopesDiscovered(typed)
	case descendantScopesDiscoveredMsg:
		return m.handleDescendantScopesDiscovered(typed)
	case scopedAssignmentPreparedMsg:
		return m.handleScopedAssignmentPrepared(typed)
	case cliRefreshCompletedMsg:
		return m.cliRefreshCompleted(typed)
	case assignmentsDiscoveredMsg:
		key := discoveryKey{tenantID: typed.tenantID, section: typed.section}
		if typed.checkID != m.discoveryCheck || typed.tenantID != m.selectedTenant.ID || typed.section != m.activeSection {
			return m, nil
		}
		m.cancelDiscovery(false)
		m.endOperation("discovery")
		m.loading = false
		m.err = typed.err
		if typed.err != nil {
			m.recordActivity("Assignment discovery failed", true)
			delete(m.discoveryCache, key)
			m.assignmentList = newAssignmentList(nil)
			if accountUnavailableError(typed.err) {
				m.markAccountUnavailable(typed.err)
			}
			return m, nil
		}
		m.recordActivity(fmt.Sprintf("Assignments ready: %d", len(typed.assignments)), false)
		entry := discoveryEntry{assignments: typed.assignments, policiesReady: true, generation: typed.checkID}
		if typed.section == SectionAzureResources {
			m.syncBaseAssignments(typed.assignments)
			entry.basePolicies = m.scopePicker.basePolicies
		} else {
			m.scopePicker.basePolicies = nil
		}
		m.assignmentList = newAssignmentList(typed.assignments)
		m.listCursor = 0
		m.policiesReady = true
		m.preparingPolicies = false
		if preparer, ok := m.providerForSection(typed.section).(assignmentPreparer); ok && typed.section != SectionAzureResources {
			entry.policiesReady = false
			m.policiesReady = false
			m.preparingPolicies = true
			m.beginOperation("policies")
			m.recordActivity("Loading activation requirements", false)
			m.discoveryCache[key] = entry
			ctx, cancel := context.WithCancel(azureauth.WithTenant(context.Background(), typed.tenantID))
			m.discoveryCancel = cancel
			m.discoveryCancelKey = key
			var accountCheck tea.Cmd
			if len(typed.assignments) == 0 {
				accountCheck = m.startAccountCheck(false)
			}
			return m, tea.Batch(m.prepareAssignments(ctx, preparer, key, typed.checkID, typed.assignments), accountCheck, m.spinner.Tick)
		}
		m.discoveryCache[key] = entry
		if len(typed.assignments) == 0 {
			cmd := m.startAccountCheck(false)
			return m, cmd
		}
		if typed.section == SectionAzureResources {
			// Filtered per-role policy requests are small, so load them before the user asks.
			cmd := m.prepareAzureAssignmentsIfNeeded(typed.assignments, false)
			m.policyPrefetch = cmd != nil
			return m, cmd
		}
		return m, nil
	case assignmentsPreparedMsg:
		entry, ok := m.discoveryCache[typed.key]
		if !ok || m.discoveryCancelKey != typed.key || entry.generation != typed.generation || typed.key.tenantID != m.selectedTenant.ID || typed.key.section != m.activeSection {
			return m, nil
		}
		background := m.policyPrefetch
		m.cancelDiscovery(false)
		m.endOperation("policies")
		if typed.err != nil {
			if accountUnavailableError(typed.err) {
				m.recordActivity("Activation requirements failed", true)
				m.markAccountUnavailable(typed.err)
				return m, nil
			}
			m.preparingPolicies = false
			m.waitingForPolicies = false
			if background {
				// Nobody asked yet; the next inspection or selection retries and reports it.
				m.recordActivity("Activation requirements prefetch failed; loading on demand", false)
				return m, nil
			}
			m.recordActivity("Activation requirements failed", true)
			if typed.key.section != SectionAzureResources {
				delete(m.discoveryCache, typed.key)
				m.policiesReady = false
			}
			m.err = typed.err
			return m, nil
		}
		m.recordActivity("Activation requirements ready", false)
		if typed.key.section == SectionAzureResources {
			byID := make(map[string]*pim.EligibleAssignment, len(typed.assignments))
			for i := range typed.assignments {
				prepared := &typed.assignments[i]
				byID[prepared.ID] = prepared
				m.updateBaseAssignmentPolicy(prepared)
			}
			for i := range m.assignmentList.items {
				target := &m.assignmentList.items[i]
				if prepared := byID[target.ID]; prepared != nil && sameAzureScope(target.AzureScope, prepared.AzureScope) {
					target.ActivationPolicy = prepared.ActivationPolicy
				}
			}
			entry.assignments = m.assignmentList.items
			m.discoveryCache[typed.key] = entry
		} else {
			entry.assignments = typed.assignments
			entry.policiesReady = true
			m.discoveryCache[typed.key] = entry
			selected := m.assignmentList.selectedIDs
			m.assignmentList = newAssignmentList(typed.assignments)
			for id, enabled := range selected {
				if enabled {
					m.assignmentList.selectedIDs[id] = true
				}
			}
			m.clampCursor()
		}
		if typed.key.section != SectionAzureResources {
			m.policiesReady = true
		}
		m.preparingPolicies = false
		m.err = nil
		if m.waitingForPolicies {
			m.waitingForPolicies = false
			return m.openActivationForm()
		}
		return m, nil
	case activationItemStartedMsg:
		if m.screen != ScreenProgress || !m.loading || typed.generation != m.activationGeneration || typed.tenantID != m.selectedTenant.ID || typed.index != m.activationDone || m.activationCurrent != "" {
			return m, nil
		}
		m.activationCurrent = sanitizeActivityLabel(typed.assignment.DisplayName)
		if m.activationCurrent == "" {
			m.activationCurrent = "Assignment"
		}
		m.recordActivity("Activating "+m.activationCurrent, false)
		return m, typed.activate
	case activationItemResultMsg:
		if m.screen != ScreenProgress || !m.loading || typed.generation != m.activationGeneration || typed.tenantID != m.selectedTenant.ID || typed.index != m.activationDone || m.activationCurrent == "" {
			return m, nil
		}
		outcome := "Activation completed: "
		if typed.result.PendingApproval() {
			outcome = "Approval pending: "
		} else if typed.result.PendingProvisioning() {
			outcome = "Provisioning pending: "
		} else if typed.result.Failure() {
			outcome = "Activation failed: "
		}
		m.recordActivity(outcome+m.activationCurrent, typed.result.Failure())
		m.activationCurrent = ""
		m.activationDone++
		m.summary.results = append(m.summary.results, typed.result)
		switch {
		case typed.result.Success():
			m.summary.activated = append(m.summary.activated, typed.result)
		case typed.result.PendingApproval():
			m.summary.pendingApproval = append(m.summary.pendingApproval, typed.result)
		case typed.result.PendingProvisioning():
			m.summary.pendingProvisioning = append(m.summary.pendingProvisioning, typed.result)
		case typed.result.Failure():
			m.summary.failed = append(m.summary.failed, typed.result)
		}
		if typed.accountErr != nil {
			m.activationAccountErr = typed.accountErr
		}
		if typed.next != nil {
			return m, typed.next
		}
		completed := activationCompletedMsg{results: m.summary.results, accountErr: m.activationAccountErr, tenantID: m.selectedTenant.ID, generation: m.activationGeneration}
		return m, func() tea.Msg { return completed }
	case activationCompletedMsg:
		if m.screen != ScreenProgress || !m.loading || typed.generation != m.activationGeneration || typed.tenantID != m.selectedTenant.ID || m.activationDone != m.activationTotal {
			return m, nil
		}
		m.cancelActivation()
		done, total := m.activationDone, m.activationTotal
		failed := len(m.summary.failed) > 0
		if typed.accountErr != nil {
			m.markAccountUnavailable(typed.accountErr)
		}
		m.activationDone, m.activationTotal = done, total
		m.activationCurrent = ""
		m.activationAccountErr = nil
		m.endOperation("activation")
		if failed {
			m.recordActivity("Activation batch completed with failures", true)
		} else {
			m.recordActivity("Activation batch completed", false)
		}
		m.loading = false
		m.cancelDiscovery(true)
		delete(m.discoveryCache, discoveryKey{tenantID: m.selectedTenant.ID, section: m.activeSection})
		m.summary = newSummaryWithInputs(typed.results, m.summary.justification, m.summary.durations)
		m.cliRefreshErr = nil
		m.screen = ScreenSummary
		m.syncSummaryViewportSize()
		m.refreshSummaryViewport()
		return m, nil
	case stepUpCompletedMsg:
		if typed.tenantID != m.selectedTenant.ID || typed.checkID != m.authenticationCheck {
			return m, nil
		}
		m.authenticationCheck++
		origin := typed.origin
		if origin == "" {
			origin = ScreenConfirmation
		}
		m.screen = origin
		m.endOperation("authentication")
		if typed.err != nil {
			m.recordActivity("Step-up authentication failed", true)
			if accountUnavailableError(typed.err) {
				m.markAccountUnavailable(typed.err)
				return m, nil
			}
			m.err = fmt.Errorf("step-up authentication failed: %w", typed.err)
			return m, nil
		}
		m.recordActivity("Step-up authentication completed", false)
		authenticationContext, mfaRequired, err := authenticationRequirement(typed.selected)
		if err != nil {
			m.err = err
			return m, nil
		}
		if m.runtime.ARMAuthentication == nil {
			return m.startActivation(typed.selected, azureauth.ARMAuthentication{})
		}
		return m.startAuthenticationCheck(typed.selected, mfaRequired, authenticationContext, true, origin, typed.principalID)
	case authenticationCheckedMsg:
		if !m.checkingAuthentication || typed.checkID != m.authenticationCheck {
			return m, nil
		}
		m.cancelAuthentication()
		m.checkingAuthentication = false
		m.endOperation("authentication")
		m.screen = typed.origin
		if typed.err != nil {
			m.recordActivity("Authentication preflight failed", true)
			if accountUnavailableError(typed.err) {
				m.markAccountUnavailable(typed.err)
				return m, nil
			}
			label := "Azure CLI ARM"
			if isGraphSection(m.activeSection) {
				label = "Microsoft Graph"
			}
			m.err = fmt.Errorf("check %s authentication: %w", label, typed.err)
			return m, nil
		}
		if isGraphSection(m.activeSection) && (typed.authentication.AccessToken == "" || typed.authentication.PrincipalID == "") {
			m.err = errors.New("Microsoft Graph authentication did not return a checked token and principal")
			return m, nil
		}
		if typed.expectedPrincipalID != "" && !strings.EqualFold(typed.expectedPrincipalID, typed.authentication.PrincipalID) {
			m.cancelAccountCheck()
			m.clearAccountWorkflow()
			m.screen = typed.origin
			m.err = fmt.Errorf("Azure CLI principal changed from %s to %s during authentication; sign in as the original account and retry", typed.expectedPrincipalID, typed.authentication.PrincipalID)
			m.recordActivity("Account identity changed during authentication", true)
			return m, nil
		}
		if m.accountPrincipalID != "" && !strings.EqualFold(m.accountPrincipalID, typed.authentication.PrincipalID) {
			previous := m.accountPrincipalID
			m.cancelAccountCheck()
			m.clearAccountWorkflow()
			m.accountHealth = azureauth.AccountHealth{}
			m.accountCheckedAt = time.Time{}
			m.accountPrincipalID = typed.authentication.PrincipalID
			m.err = principalChangedError(previous, typed.authentication.PrincipalID)
			m.recordActivity("Account identity changed; assignments cleared", true)
			return m, nil
		}
		if m.accountPrincipalID == "" && typed.authentication.PrincipalID != "" {
			m.cancelAccountCheck()
			m.accountPrincipalID = typed.authentication.PrincipalID
		}
		if typed.authentication.Satisfied {
			m.recordActivity("Authentication preflight completed", false)
			return m.startActivation(typed.selected, typed.authentication)
		}
		if isGraphSection(m.activeSection) {
			m.err = errors.New("Microsoft Graph authentication did not satisfy the activation requirements; reconnect and retry")
			return m, nil
		}
		if typed.afterStepUp {
			m.recordActivity("Authentication requirements not satisfied", true)
			m.err = errors.New("step-up authentication completed but the ARM token does not satisfy the required claims")
			return m, nil
		}
		m.recordActivity("Step-up authentication required", false)
		return m.startStepUp(typed.selected, typed.mfaRequired, typed.authenticationContext, typed.origin, typed.authentication.PrincipalID)
	case tenantsCheckedMsg:
		if typed.checkID != m.tenantCheck {
			return m, nil
		}
		m.cancelTenantCheck()
		m.checkingTenants = false
		m.endOperation("tenants")
		m.tenantErr = typed.err
		if typed.err != nil {
			m.recordActivity("Tenant loading failed", true)
			if !m.refreshingTenants {
				m.screen = ScreenTenants
			}
			m.refreshingTenants = false
			return m, nil
		}
		m.recordActivity("Tenants ready", false)
		m.tenants = typed.tenants
		m.clampTenantCursor()
		if m.refreshingTenants {
			m.refreshingTenants = false
			if index := m.indexOfTenant(m.selectedTenant.ID); index >= 0 {
				m.selectedTenant = m.tenants[index]
				m.tenantIndex = index
				return m, nil
			}
		}
		if len(m.tenants) == 1 {
			m.selectTenant(0)
			cmd := m.startAccountCheck(false)
			return m, cmd
		}
		m.screen = ScreenTenants
		if m.selectedTenant.ID != "" {
			index := m.indexOfTenant(m.selectedTenant.ID)
			if index < 0 {
				m.cancelAccountCheck()
				m.accountHealth = azureauth.AccountHealth{}
				m.accountErr = nil
				m.accountPrincipalID = ""
				m.accountCheckedAt = time.Time{}
				m.clearTenantWorkflow()
				m.selectedTenant = azureauth.Tenant{}
			} else {
				m.selectedTenant = m.tenants[index]
				m.tenantIndex = index
			}
		}
		return m, nil
	}

	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if key.Type == tea.KeyCtrlC {
		m.cancelPendingWork()
		return m, tea.Quit
	}
	if m.helpVisible {
		if key.Type == tea.KeyEsc || key.String() == "?" || key.String() == "q" {
			m.helpVisible = false
		}
		return m, nil
	}
	if !m.acceptingText() {
		switch key.String() {
		case "q":
			m.cancelPendingWork()
			return m, tea.Quit
		case "?":
			m.helpVisible = true
			return m, nil
		}
	}
	if key.String() == "r" && !m.acceptingText() && !m.checkingAuthentication && m.screen != ScreenGraphConnect && m.screen != ScreenTenants && m.screen != ScreenSummary && m.screen != ScreenProgress && m.screen != ScreenScope {
		return m.refreshAccountAndWorkflow()
	}

	switch m.screen {
	case ScreenTenants:
		return m.updateTenants(key)
	case ScreenHome:
		return m.updateHome(key)
	case ScreenGraphConnect:
		return m.updateGraphConnect(key)
	case ScreenAssignments:
		return m.updateAssignments(key)
	case ScreenScope:
		return m.updateScope(key)
	case ScreenDetails:
		return m.updateDetails(key)
	case ScreenActivation:
		return m.updateActivation(key)
	case ScreenConfirmation:
		return m.updateConfirmation(key)
	case ScreenProgress:
		return m, nil
	case ScreenSummary:
		return m.updateSummary(key)
	default:
		return m, nil
	}
}

func (m Model) View() string {
	var content string
	switch m.screen {
	case ScreenTenants:
		content = m.viewTenants()
	case ScreenHome:
		content = m.viewHome()
	case ScreenGraphConnect:
		content = m.viewGraphConnect()
	case ScreenAssignments:
		content = m.viewAssignments()
	case ScreenScope:
		content = m.viewScope()
	case ScreenDetails:
		content = m.viewDetails()
	case ScreenActivation:
		content = m.viewActivation()
	case ScreenConfirmation:
		content = m.viewConfirmation()
	case ScreenProgress:
		content = m.viewProgress()
	case ScreenSummary:
		content = m.viewSummary()
	default:
		content = "pim-manager"
	}
	if m.helpVisible {
		content = m.viewHelp()
	}
	if m.accountUnavailable() {
		content = warningStyle.Width(m.contentWidth()-4).Render(fmt.Sprintf("Account unavailable\nRun az login --tenant %s, then press r to reload.\n%s", m.selectedTenant.ID, m.accountErr)) + "\n\n" + content
	}
	return appFrameStyle.Width(m.frameWidth()).Render(m.withActivity(content))
}

func (m Model) updateTenants(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.checkingTenants {
		return m, nil
	}
	switch key.Type {
	case tea.KeyUp:
		m.moveTenant(-1)
	case tea.KeyDown:
		m.moveTenant(1)
	case tea.KeyEsc:
		if m.tenantErr != nil && m.selectedTenant.ID != "" {
			m.screen = ScreenHome
		}
	case tea.KeyEnter:
		if m.tenantErr == nil && len(m.tenants) > 0 {
			m.selectTenant(m.tenantIndex)
			cmd := m.startAccountCheck(false)
			return m, cmd
		}
	case tea.KeyRunes:
		switch string(key.Runes) {
		case "j":
			m.moveTenant(1)
		case "k":
			m.moveTenant(-1)
		case "r":
			m.cancelAccountCheck()
			m.accountCheckedAt = time.Time{}
			m.cancelTenantCheck()
			m.tenantCheck++
			m.checkingTenants = true
			m.tenantErr = nil
			m.beginOperation("tenants")
			m.recordActivity("Retrying tenant loading", false)
			return m, tea.Batch(m.startTenantCheck(m.tenantCheck), m.spinner.Tick)
		}
	}
	return m, nil
}

func (m Model) updateHome(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.Type {
	case tea.KeyEsc:
		if len(m.tenants) > 1 || m.tenantErr != nil {
			m.screen = ScreenTenants
		}
	case tea.KeyUp:
		m.moveSection(-1)
	case tea.KeyDown:
		m.moveSection(1)
	case tea.KeyEnter:
		return m.beginDiscovery(m.selectedSection, false)
	case tea.KeyRunes:
		switch string(key.Runes) {
		case "k":
			m.moveSection(-1)
		case "j":
			m.moveSection(1)
		}
	}
	return m, nil
}

func (m Model) updateAssignments(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.waitingForPolicies {
		if key.Type == tea.KeyEsc {
			m.waitingForPolicies = false
			if m.activeSection == SectionAzureResources {
				m.cancelDiscovery(false)
				m.preparingPolicies = false
			}
		}
		return m, nil
	}

	if m.searchMode {
		switch key.Type {
		case tea.KeyEsc, tea.KeyEnter:
			m.searchMode = false
		case tea.KeyBackspace, tea.KeyCtrlH:
			m.query = trimLastRune(m.query)
			m.clampCursor()
		case tea.KeyCtrlU:
			m.query = ""
			m.clampCursor()
		case tea.KeyRunes, tea.KeySpace:
			m.query += key.String()
			m.clampCursor()
		}
		return m, nil
	}

	if m.loading {
		if key.Type == tea.KeyEsc {
			m.screen = ScreenHome
		}
		return m, nil
	}

	switch key.Type {
	case tea.KeyEsc:
		m.screen = ScreenHome
		m.err = nil
		return m, nil
	case tea.KeyUp:
		m.moveAssignment(-1)
	case tea.KeyDown:
		m.moveAssignment(1)
	case tea.KeySpace:
		m.toggleFocusedAssignment()
	case tea.KeyEnter:
		selected := m.assignmentList.selected()
		if len(selected) == 0 {
			m.err = fmt.Errorf("select at least one assignment to continue")
			return m, nil
		}
		if !m.policiesReady {
			if m.preparingPolicies {
				m.waitingForPolicies = true
				m.err = nil
				return m, m.spinner.Tick
			}
			m.err = errors.New("activation requirements are unavailable; press r to retry discovery")
			return m, nil
		}
		if cmd := m.prepareAzureAssignmentsIfNeeded(selected, true); cmd != nil {
			return m, cmd
		}
		return m.openActivationForm()
	case tea.KeyRunes:
		switch string(key.Runes) {
		case " ":
			m.toggleFocusedAssignment()
		case "/":
			m.searchMode = true
			m.err = nil
		case "j":
			m.moveAssignment(1)
		case "k":
			m.moveAssignment(-1)
		case "i":
			if focused, ok := m.focusedAssignment(); ok {
				m.screen = ScreenDetails
				m.detailsViewport.GotoTop()
				if cmd := m.prepareAzureAssignmentsIfNeeded([]pim.EligibleAssignment{focused}, false); cmd != nil {
					return m, cmd
				}
			}
		case "a":
			m.toggleAllFiltered()
		case "s":
			return m.openScopePicker()
		}
	}
	return m, nil
}

func (m Model) updateDetails(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.Type == tea.KeyEsc || key.Type == tea.KeyEnter || key.String() == "b" {
		m.screen = ScreenAssignments
		return m, nil
	}
	m.syncDetailsViewport()
	var cmd tea.Cmd
	m.detailsViewport, cmd = m.detailsViewport.Update(key)
	return m, cmd
}

func (m Model) updateActivation(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.Type {
	case tea.KeyEsc:
		m.syncForm()
		m.justification.Blur()
		m.duration.Blur()
		m.screen = ScreenAssignments
		m.err = nil
		return m, nil
	case tea.KeyTab:
		return m.moveFormFocus(1)
	case tea.KeyShiftTab:
		return m.moveFormFocus(-1)
	case tea.KeyEnter:
		selected := m.assignmentList.selected()
		if m.formField == formFieldJustification {
			return m.focusDuration(0)
		}
		m.syncForm()
		if m.durationIndex < len(selected)-1 {
			return m.focusDuration(m.durationIndex + 1)
		}
		if err := m.form.validate(selected); err != nil {
			m.err = err
			return m, nil
		}
		m.err = nil
		m.duration.Blur()
		m.screen = ScreenConfirmation
		return m, nil
	}

	if key.Type == tea.KeySpace {
		key = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}}
	}

	var cmd tea.Cmd
	if m.formField == formFieldJustification {
		m.justification, cmd = m.justification.Update(key)
	} else {
		m.duration, cmd = m.duration.Update(key)
	}
	m.syncForm()
	m.err = nil
	return m, cmd
}

func (m Model) updateConfirmation(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.checkingAuthentication {
		if key.Type != tea.KeyEsc {
			return m, nil
		}
		m.checkingAuthentication = false
		m.cancelAuthentication()
		m.authenticationCheck++
		m.endOperation("authentication")
		m.recordActivity("Authentication check canceled", false)
		m.screen = ScreenActivation
		return m.focusDuration(m.durationIndex)
	}
	switch key.Type {
	case tea.KeyEsc:
		m.screen = ScreenActivation
		return m.focusDuration(m.durationIndex)
	case tea.KeyUp:
		m.durationIndex = max(0, m.durationIndex-1)
	case tea.KeyDown:
		m.durationIndex = min(max(0, len(m.assignmentList.selected())-1), m.durationIndex+1)
	case tea.KeyEnter:
		selected := m.assignmentList.selected()
		if len(selected) == 0 {
			m.screen = ScreenAssignments
			m.err = fmt.Errorf("select at least one assignment to continue")
			return m, nil
		}
		m.snapshotBatchInputs(selected, m.form.justification, m.form.durations)
		return m.beginAuthentication(selected)
	case tea.KeyRunes:
		switch string(key.Runes) {
		case "k":
			m.durationIndex = max(0, m.durationIndex-1)
		case "j":
			m.durationIndex = min(max(0, len(m.assignmentList.selected())-1), m.durationIndex+1)
		case "e":
			m.screen = ScreenActivation
			return m.focusJustification()
		}
	}
	return m, nil
}

func (m Model) beginAuthentication(selected []pim.EligibleAssignment) (tea.Model, tea.Cmd) {
	if m.accountUnavailable() {
		return m, nil
	}
	authenticationContext, mfaRequired, err := authenticationRequirement(selected)
	if err != nil {
		m.err = err
		m.recordActivity("Authentication requirements could not be combined", true)
		return m, nil
	}
	if isGraphSection(m.activeSection) {
		if m.runtime.GraphAuthentication == nil {
			m.err = errors.New("Microsoft Graph authentication is unavailable")
			return m, nil
		}
		return m.startAuthenticationCheck(selected, mfaRequired, authenticationContext, false, m.screen, "")
	}
	if m.runtime.ARMAuthentication != nil && m.activeSection == SectionAzureResources {
		return m.startAuthenticationCheck(selected, mfaRequired, authenticationContext, false, m.screen, "")
	}
	if !mfaRequired && authenticationContext == "" {
		return m.startActivation(selected, azureauth.ARMAuthentication{})
	}
	if m.runtime.ARMAuthentication != nil {
		return m.startAuthenticationCheck(selected, mfaRequired, authenticationContext, false, m.screen, "")
	}
	return m.startStepUp(selected, mfaRequired, authenticationContext, m.screen, "")
}

func (m Model) startStepUp(selected []pim.EligibleAssignment, mfaRequired bool, authenticationContext string, origin Screen, principalID string) (tea.Model, tea.Cmd) {
	if m.runtime.StepUpCommand == nil {
		m.err = errors.New("step-up authentication is unavailable")
		m.recordActivity("Step-up authentication unavailable", true)
		return m, nil
	}
	command, err := m.runtime.StepUpCommand(m.selectedTenant.ID, mfaRequired, authenticationContext)
	if err != nil {
		m.err = err
		m.recordActivity("Step-up authentication could not start", true)
		return m, nil
	}
	m.err = nil
	m.authenticationCheck++
	tenantID, checkID := m.selectedTenant.ID, m.authenticationCheck
	m.beginOperation("authentication")
	m.recordActivity("Starting step-up authentication", false)
	return m, tea.Exec(azureauth.PreserveDefaultSubscription(command, tenantID), func(err error) tea.Msg {
		return stepUpCompletedMsg{selected: selected, origin: origin, principalID: principalID, tenantID: tenantID, checkID: checkID, err: err}
	})
}

func (m Model) startAuthenticationCheck(selected []pim.EligibleAssignment, mfaRequired bool, authenticationContext string, afterStepUp bool, origin Screen, expectedPrincipalID string) (tea.Model, tea.Cmd) {
	m.cancelAuthentication()
	ctx, cancel := context.WithCancel(m.tenantContext())
	m.authenticationCancel = cancel
	m.authenticationCheck++
	m.checkingAuthentication = true
	m.err = nil
	m.beginOperation("authentication")
	m.recordActivity("Checking authentication requirements", false)
	return m, tea.Batch(m.checkAuthentication(ctx, selected, mfaRequired, authenticationContext, afterStepUp, m.authenticationCheck, origin, expectedPrincipalID), m.spinner.Tick)
}

func (m Model) checkAuthentication(ctx context.Context, selected []pim.EligibleAssignment, mfaRequired bool, authenticationContext string, afterStepUp bool, checkID int, origin Screen, expectedPrincipalID string) tea.Cmd {
	check := m.runtime.ARMAuthentication
	if isGraphSection(m.activeSection) {
		check = m.runtime.GraphAuthentication
	}
	return func() tea.Msg {
		authentication, err := check(ctx, mfaRequired, authenticationContext)
		return authenticationCheckedMsg{
			selected: selected, authentication: authentication,
			mfaRequired: mfaRequired, authenticationContext: authenticationContext,
			afterStepUp: afterStepUp, checkID: checkID, origin: origin,
			expectedPrincipalID: expectedPrincipalID, err: err,
		}
	}
}

func authenticationRequirement(assignments []pim.EligibleAssignment) (string, bool, error) {
	authenticationContext := ""
	mfaRequired := false
	for _, assignment := range assignments {
		policy := assignment.ActivationPolicy
		mfaRequired = mfaRequired || policy.MFARequired
		candidate := strings.TrimSpace(policy.AuthenticationContext)
		if candidate == "" {
			continue
		}
		if authenticationContext != "" && authenticationContext != candidate {
			return "", false, fmt.Errorf("selected assignments require different authentication contexts %q and %q; activate them in separate batches", authenticationContext, candidate)
		}
		authenticationContext = candidate
	}
	return authenticationContext, mfaRequired, nil
}

func (m Model) startActivation(selected []pim.EligibleAssignment, authentication azureauth.ARMAuthentication) (tea.Model, tea.Cmd) {
	if m.accountUnavailable() {
		return m, nil
	}
	m.cancelAccountCheck()
	m.cancelActivation()
	m.activationContext, m.activationCancel = context.WithCancel(m.tenantContext())
	m.screen = ScreenProgress
	m.loading = true
	m.err = nil
	m.activationGeneration++
	m.activationTotal = len(selected)
	m.activationDone = 0
	m.activationCurrent = ""
	m.activationAccountErr = nil
	m.summary = newSummaryWithInputs(nil, m.batchJustification, m.batchDurations)
	m.beginOperation("activation")
	m.recordActivity(fmt.Sprintf("Starting activation batch: %d", len(selected)), false)
	return m, tea.Batch(m.activateSelected(selected, authentication), m.spinner.Tick)
}

func (m Model) updateSummary(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.checkingAuthentication {
		if key.Type == tea.KeyEsc {
			m.checkingAuthentication = false
			m.cancelAuthentication()
			m.authenticationCheck++
			m.endOperation("authentication")
			m.recordActivity("Authentication check canceled", false)
			return m.beginDiscovery(m.activeSection, true)
		}
		return m, nil
	}
	switch key.Type {
	case tea.KeyEsc:
		return m.beginDiscovery(m.activeSection, true)
	case tea.KeyRunes:
		switch string(key.Runes) {
		case "l":
			if m.canRefreshCLI() {
				return m.startCLIRefresh(cliRefreshScopes(m.activeSection))
			}
			return m, nil
		case "h":
			m.screen = ScreenHome
			return m, nil
		case "r":
			if m.accountUnavailable() {
				return m.refreshAccountAndWorkflow()
			}
			retryable := m.summary.retryableFailures()
			if len(retryable) == 0 {
				return m, nil
			}
			assignments := make([]pim.EligibleAssignment, 0, len(retryable))
			for _, result := range retryable {
				assignments = append(assignments, result.Assignment)
			}
			m.snapshotBatchInputs(assignments, m.summary.justification, m.summary.durations)
			m.recordActivity(fmt.Sprintf("Retrying failed activations: %d", len(assignments)), false)
			return m.beginAuthentication(assignments)
		}
	}
	var cmd tea.Cmd
	m.summaryViewport, cmd = m.summaryViewport.Update(key)
	return m, cmd
}

func (m Model) beginDiscovery(section Section, refresh bool) (tea.Model, tea.Cmd) {
	m.activeSection = section
	if m.needsGraphConnection(section) {
		// Fence any pending discovery or policy load so its late result cannot replace this screen.
		m.cancelDiscovery(true)
		m.discoveryCheck++
		m.loading = false
		m.preparingPolicies = false
		m.waitingForPolicies = false
		m.endOperation("discovery")
		m.endOperation("policies")
		m.screen = ScreenGraphConnect
		m.err = nil
		m.detailsViewport.GotoTop()
		return m, nil
	}
	m.screen = ScreenAssignments
	accountCheck := m.startAccountCheck(false)
	key := discoveryKey{tenantID: m.selectedTenant.ID, section: section}
	if refresh {
		m.cancelDiscovery(true)
	}
	if refresh {
		delete(m.discoveryCache, key)
	}
	if entry, ok := m.discoveryCache[key]; ok {
		if m.discoveryCancelKey != key {
			m.cancelDiscovery(true)
			m.discoveryCheck++
		}
		m.loading = false
		m.err = nil
		m.scopePicker.basePolicies = entry.basePolicies
		m.assignmentList = newAssignmentList(entry.assignments)
		m.policiesReady = entry.policiesReady
		m.preparingPolicies = !entry.policiesReady || m.discoveryCancelKey == key
		m.waitingForPolicies = false
		m.recordActivity(fmt.Sprintf("Cached assignments ready: %d", len(entry.assignments)), false)
		return m, accountCheck
	}
	m.cancelDiscovery(true)
	m.loading = true
	m.policiesReady = false
	m.preparingPolicies = false
	m.waitingForPolicies = false
	m.err = nil
	m.query = ""
	m.searchMode = false
	m.assignmentList = newAssignmentList(nil)
	m.listCursor = 0
	m.discoveryCheck++
	m.beginOperation("discovery")
	m.recordActivity("Discovering assignments", false)
	ctx, cancel := context.WithCancel(azureauth.WithTenant(context.Background(), m.selectedTenant.ID))
	m.discoveryCancel = cancel
	m.discoveryCancelKey = key
	return m, tea.Batch(m.discoverAssignments(ctx, m.discoveryCheck, m.selectedTenant.ID, section), accountCheck, m.spinner.Tick)
}

func (m Model) openActivationForm() (tea.Model, tea.Cmd) {
	if err := m.prepareActivationForm(); err != nil {
		m.err = err
		return m, nil
	}
	m.formField = formFieldJustification
	m.screen = ScreenActivation
	m.err = nil
	return m.focusJustification()
}

func (m *Model) prepareActivationForm() error {
	selected := m.assignmentList.selected()
	durations := make(map[string]string, len(selected))
	for _, assignment := range selected {
		if m.activeSection == SectionAzureResources && strings.TrimSpace(assignment.ActivationPolicy.MaximumDurationISO) == "" {
			return fmt.Errorf("activation requirements are unavailable for %s; press r to retry discovery", displayName(assignment))
		}
		value := strings.TrimSpace(m.form.durations[assignment.ID])
		if value == "" {
			value = assignment.ActivationPolicy.MaximumDurationISO
		}
		durations[assignment.ID] = value
	}
	m.form.durations = durations
	if m.durationIndex >= len(selected) {
		m.durationIndex = max(0, len(selected)-1)
	}
	return nil
}

func (m Model) focusJustification() (tea.Model, tea.Cmd) {
	m.syncForm()
	m.formField = formFieldJustification
	m.duration.Blur()
	return m, m.justification.Focus()
}

func (m Model) focusDuration(index int) (tea.Model, tea.Cmd) {
	selected := m.assignmentList.selected()
	if len(selected) == 0 {
		return m.focusJustification()
	}
	m.syncForm()
	m.durationIndex = min(max(index, 0), len(selected)-1)
	m.formField = formFieldDuration
	m.justification.Blur()
	m.duration.SetValue(m.form.durations[selected[m.durationIndex].ID])
	return m, m.duration.Focus()
}

func (m Model) moveFormFocus(delta int) (tea.Model, tea.Cmd) {
	selected := m.assignmentList.selected()
	position := 0
	if m.formField == formFieldDuration {
		position = m.durationIndex + 1
	}
	position = (position + delta + len(selected) + 1) % (len(selected) + 1)
	if position == 0 {
		return m.focusJustification()
	}
	return m.focusDuration(position - 1)
}

func (m *Model) syncForm() {
	m.form.justification = m.justification.Value()
	if m.formField != formFieldDuration {
		return
	}
	selected := m.assignmentList.selected()
	if m.durationIndex < len(selected) {
		m.form.durations[selected[m.durationIndex].ID] = m.duration.Value()
	}
}

func (m Model) acceptingText() bool {
	return m.searchMode || m.scopePicker.searchMode || m.screen == ScreenActivation
}

func (m *Model) selectTenant(index int) {
	if index < 0 || index >= len(m.tenants) {
		return
	}
	next := m.tenants[index]
	if m.selectedTenant.ID != next.ID {
		m.cancelAccountCheck()
		for key := range m.discoveryCache {
			if key.tenantID == m.selectedTenant.ID {
				delete(m.discoveryCache, key)
			}
		}
		m.accountHealth = azureauth.AccountHealth{}
		m.accountErr = nil
		m.accountPrincipalID = ""
		m.accountCheckedAt = time.Time{}
		m.accountRecoverySection = ""
		m.clearTenantWorkflow()
	}
	m.selectedTenant = next
	m.tenantIndex = index
	m.screen = ScreenHome
	m.tenantErr = nil
}

// resetARMTokens drops cached read-only ARM tokens so the next lookup asks
// Azure CLI again; activation always fetches its own checked token.
func (m *Model) resetARMTokens() {
	if m.runtime.ResetARMTokens != nil {
		m.runtime.ResetARMTokens()
	}
}

func (m *Model) clearTenantWorkflow() {
	m.cancelGraphConnection(true)
	m.resetARMTokens()
	m.cancelScopePicker()
	m.scopePicker = scopePickerState{checkID: m.scopePicker.checkID, descCheckID: m.scopePicker.descCheckID}
	m.cancelAuthentication()
	m.cancelActivation()
	m.cancelDiscovery(true)
	m.discoveryCheck++
	m.authenticationCheck++
	m.activationGeneration++
	m.cliRefreshCheck++
	m.activationTotal = 0
	m.activationDone = 0
	m.activationCurrent = ""
	m.activationAccountErr = nil
	m.activityEntries = nil
	m.operationStarted = nil
	m.checkingAuthentication = false
	m.loading = false
	m.policiesReady = false
	m.preparingPolicies = false
	m.waitingForPolicies = false
	m.activeSection = ""
	m.query = ""
	m.searchMode = false
	m.assignmentList = newAssignmentList(nil)
	m.detailsViewport.SetContent("")
	m.detailsViewport.GotoTop()
	m.form = activationForm{durations: map[string]string{}}
	m.batchJustification = ""
	m.batchDurations = nil
	m.justification.SetValue("")
	m.duration.SetValue("")
	m.durationIndex = 0
	m.summary = summary{}
	m.cliRefreshErr = nil
	m.err = nil
}

func (m Model) tenantContext() context.Context {
	return azureauth.WithTenant(context.Background(), m.selectedTenant.ID)
}

func (m *Model) moveTenant(delta int) {
	m.tenantIndex += delta
	m.clampTenantCursor()
}

func (m *Model) clampTenantCursor() {
	if len(m.tenants) == 0 {
		m.tenantIndex = 0
		return
	}
	m.tenantIndex = min(max(m.tenantIndex, 0), len(m.tenants)-1)
}

func (m Model) indexOfTenant(tenantID string) int {
	for index, tenant := range m.tenants {
		if strings.EqualFold(tenant.ID, tenantID) {
			return index
		}
	}
	return -1
}

func (m *Model) moveSection(delta int) {
	m.sectionIndex += delta
	if m.sectionIndex < 0 {
		m.sectionIndex = 0
	}
	if m.sectionIndex >= len(m.sections) {
		m.sectionIndex = len(m.sections) - 1
	}
	m.selectedSection = m.sections[m.sectionIndex]
}

func (m *Model) moveAssignment(delta int) {
	filtered := m.assignmentList.filtered(m.query)
	if len(filtered) == 0 {
		m.listCursor = 0
		return
	}
	m.listCursor += delta
	if m.listCursor < 0 {
		m.listCursor = 0
	}
	if m.listCursor >= len(filtered) {
		m.listCursor = len(filtered) - 1
	}
}

func (m *Model) toggleFocusedAssignment() {
	filtered := m.assignmentList.filtered(m.query)
	if len(filtered) == 0 || m.listCursor >= len(filtered) {
		return
	}
	m.assignmentList.toggle(filtered[m.listCursor].ID)
	m.err = nil
}

func (m *Model) toggleAllFiltered() {
	filtered := m.assignmentList.filtered(m.query)
	allSelected := true
	selectable := 0
	for _, assignment := range filtered {
		if assignment.Active {
			delete(m.assignmentList.selectedIDs, assignment.ID)
			continue
		}
		selectable++
		if !m.assignmentList.selectedIDs[assignment.ID] {
			allSelected = false
		}
	}
	if selectable == 0 {
		return
	}
	for _, assignment := range filtered {
		if !assignment.Active {
			m.assignmentList.selectedIDs[assignment.ID] = !allSelected
		}
	}
	m.err = nil
}

func (m Model) focusedAssignment() (pim.EligibleAssignment, bool) {
	filtered := m.assignmentList.filtered(m.query)
	if len(filtered) == 0 || m.listCursor >= len(filtered) {
		return pim.EligibleAssignment{}, false
	}
	return filtered[m.listCursor], true
}

func (m Model) providerForSection(section Section) AssignmentProvider {
	switch section {
	case SectionEntra:
		return m.runtime.Entra
	case SectionAzureResources:
		return m.runtime.AzureResources
	case SectionGroups:
		return m.runtime.Groups
	default:
		return nil
	}
}

func (m Model) discoverAssignments(ctx context.Context, checkID int, tenantID string, section Section) tea.Cmd {
	provider := m.providerForSection(section)
	if provider == nil {
		return func() tea.Msg {
			return assignmentsDiscoveredMsg{tenantID: tenantID, checkID: checkID, section: section, err: fmt.Errorf("provider for %s is unavailable", section)}
		}
	}
	return func() tea.Msg {
		assignments, err := provider.Discover(ctx)
		return assignmentsDiscoveredMsg{assignments: assignments, tenantID: tenantID, checkID: checkID, section: section, err: err}
	}
}

func (m *Model) cancelDiscovery(deletePending bool) {
	if m.discoveryCancel != nil {
		m.discoveryCancel()
		m.discoveryCancel = nil
	}
	if deletePending && !m.discoveryCache[m.discoveryCancelKey].policiesReady {
		delete(m.discoveryCache, m.discoveryCancelKey)
	}
	m.endOperation("discovery")
	m.endOperation("policies")
	m.discoveryCancelKey = discoveryKey{}
	m.policyTargets = nil
	m.policyPrefetch = false
}

func (m Model) prepareAssignments(ctx context.Context, preparer assignmentPreparer, key discoveryKey, generation int, assignments []pim.EligibleAssignment) tea.Cmd {
	return func() tea.Msg {
		prepared, err := preparer.Prepare(ctx, assignments)
		return assignmentsPreparedMsg{assignments: prepared, key: key, generation: generation, err: err}
	}
}

func sameAzureScope(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}

func (m *Model) prepareAzureAssignmentsIfNeeded(targets []pim.EligibleAssignment, wait bool) tea.Cmd {
	if m.activeSection != SectionAzureResources {
		return nil
	}
	preparer, ok := m.providerForSection(m.activeSection).(assignmentPreparer)
	if !ok {
		return nil
	}
	var missing []pim.EligibleAssignment
	for _, item := range targets {
		if strings.TrimSpace(item.ActivationPolicy.MaximumDurationISO) == "" {
			missing = append(missing, item)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	key := discoveryKey{tenantID: m.selectedTenant.ID, section: m.activeSection}
	if m.preparingPolicies && m.discoveryCancelKey == key && m.coversPolicyTargets(missing) {
		// Join the in-flight load instead of restarting it; the caller now owns its outcome.
		m.policyPrefetch = false
		m.waitingForPolicies = m.waitingForPolicies || wait
		m.err = nil
		return m.spinner.Tick
	}
	entry, ok := m.discoveryCache[key]
	if !ok {
		entry = discoveryEntry{assignments: m.assignmentList.items, basePolicies: m.scopePicker.basePolicies, policiesReady: true}
	}
	m.cancelDiscovery(false)
	m.discoveryCheck++
	entry.generation = m.discoveryCheck
	m.discoveryCache[key] = entry
	m.preparingPolicies = true
	m.waitingForPolicies = wait
	m.err = nil
	m.beginOperation("policies")
	m.recordActivity("Loading activation requirements", false)
	ctx, cancel := context.WithCancel(azureauth.WithTenant(context.Background(), m.selectedTenant.ID))
	m.discoveryCancel = cancel
	m.discoveryCancelKey = key
	m.policyTargets = make(map[string]string, len(missing))
	for _, item := range missing {
		m.policyTargets[item.ID] = scopeIDKey(item.AzureScope)
	}
	return tea.Batch(m.prepareAssignments(ctx, preparer, key, entry.generation, missing), m.spinner.Tick)
}

func (m Model) coversPolicyTargets(items []pim.EligibleAssignment) bool {
	for _, item := range items {
		if scope, ok := m.policyTargets[item.ID]; !ok || scope != scopeIDKey(item.AzureScope) {
			return false
		}
	}
	return true
}

func (m *Model) snapshotBatchInputs(selected []pim.EligibleAssignment, justification string, durations map[string]string) {
	m.batchJustification = strings.TrimSpace(justification)
	m.batchDurations = make(map[string]string, len(selected))
	for _, assignment := range selected {
		duration := strings.TrimSpace(durations[assignment.ID])
		if duration == "" {
			duration = strings.TrimSpace(assignment.ActivationPolicy.MaximumDurationISO)
		}
		m.batchDurations[assignment.ID] = duration
	}
}

func (m Model) activateSelected(selected []pim.EligibleAssignment, authentication azureauth.ARMAuthentication) tea.Cmd {
	provider := m.providerForSection(m.activeSection)
	justification := strings.TrimSpace(m.summary.justification)
	durations := make(map[string]string, len(selected))
	for _, assignment := range selected {
		duration := strings.TrimSpace(m.summary.durations[assignment.ID])
		if duration == "" {
			duration = strings.TrimSpace(m.form.durations[assignment.ID])
		}
		if duration == "" {
			duration = strings.TrimSpace(assignment.ActivationPolicy.MaximumDurationISO)
		}
		durations[assignment.ID] = duration
	}
	if justification == "" && len(m.summary.durations) == 0 {
		justification = strings.TrimSpace(m.form.justification)
	}
	ctx := m.tenantContext()
	if m.activationContext != nil {
		ctx = m.activationContext
	}
	if isGraphSection(m.activeSection) {
		ctx = graph.WithAccessToken(ctx, authentication.AccessToken)
	} else {
		ctx = arm.WithAccessToken(ctx, authentication.AccessToken)
	}
	tenantID, generation := m.selectedTenant.ID, m.activationGeneration
	if len(selected) == 0 {
		return func() tea.Msg { return activationCompletedMsg{tenantID: tenantID, generation: generation} }
	}
	var start func(int) tea.Cmd
	start = func(index int) tea.Cmd {
		assignment := selected[index]
		return func() tea.Msg {
			return activationItemStartedMsg{
				assignment: assignment, tenantID: tenantID, generation: generation, index: index,
				activate: func() tea.Msg {
					requestAssignment := assignment
					if authentication.PrincipalID != "" {
						requestAssignment.PrincipalID = authentication.PrincipalID
					}
					var result pim.ActivationResult
					var err error
					if ctx.Err() != nil {
						err = ctx.Err()
					} else if provider == nil {
						err = fmt.Errorf("provider for %s is unavailable", m.activeSection)
					} else {
						result, err = provider.Activate(ctx, pim.ActivationRequest{
							Assignment:    requestAssignment,
							Justification: justification,
							DurationISO:   durations[assignment.ID],
						})
					}
					msg := activationItemResultMsg{tenantID: tenantID, generation: generation, index: index}
					if err != nil {
						result = pim.ActivationResult{Assignment: assignment, Status: pim.ActivationStatusFailed, Message: err.Error(), Retryable: activation.IsRetryable(err)}
						if accountUnavailableError(err) {
							msg.accountErr = err
						}
					} else if result.Assignment.ID == "" {
						result.Assignment = assignment
					}
					msg.result = result
					if index+1 < len(selected) {
						msg.next = start(index + 1)
					}
					return msg
				},
			}
		}
	}
	return start(0)
}

func (m *Model) cancelTenantCheck() {
	if m.tenantCancel != nil {
		m.tenantCancel()
		m.tenantCancel = nil
	}
	m.tenantCheckCtx = nil
}

func (m *Model) cancelUpdateCheck() {
	if m.updateCancel != nil {
		m.updateCancel()
		m.updateCancel = nil
	}
	m.updateContext = nil
}

func (m *Model) startTenantCheck(checkID int) tea.Cmd {
	if m.runtime.Tenants == nil {
		return nil
	}
	m.cancelTenantCheck()
	m.tenantCheckCtx, m.tenantCancel = context.WithTimeout(context.Background(), 30*time.Second)
	return m.checkTenants(checkID)
}

func (m Model) checkTenants(checkID int) tea.Cmd {
	provider := m.runtime.Tenants
	if provider == nil {
		return nil
	}
	ctx := m.tenantCheckCtx
	return func() tea.Msg {
		callCtx := ctx
		var cancel context.CancelFunc
		if callCtx == nil {
			callCtx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
		}
		tenants, err := provider.Tenants(callCtx)
		return tenantsCheckedMsg{tenants: tenants, checkID: checkID, err: err}
	}
}

func (m Model) checkUpdate() tea.Cmd {
	check := m.runtime.CheckUpdate
	if check == nil {
		return nil
	}
	ctx := m.updateContext
	return func() tea.Msg {
		callCtx := ctx
		var cancel context.CancelFunc
		if callCtx == nil {
			callCtx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
		}
		version, err := check(callCtx)
		return updateCheckedMsg{version: version, err: err}
	}
}

func (m *Model) clampCursor() {
	filtered := m.assignmentList.filtered(m.query)
	if len(filtered) == 0 {
		m.listCursor = 0
		return
	}
	if m.listCursor >= len(filtered) {
		m.listCursor = len(filtered) - 1
	}
}

func trimLastRune(value string) string {
	runes := []rune(value)
	if len(runes) == 0 {
		return ""
	}
	return string(runes[:len(runes)-1])
}
