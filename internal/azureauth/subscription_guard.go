package azureauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

const defaultSubscriptionTimeout = 30 * time.Second

// DefaultSubscriptionGuard runs an interactive `az login` and then restores
// Azure CLI's default subscription if the login changed it. `az login --tenant`
// keeps the previous default only when it belongs to that tenant; otherwise it
// picks one of the tenant's subscriptions. It satisfies Bubble Tea's ExecCommand.
type DefaultSubscriptionGuard struct {
	login    *exec.Cmd
	tenantID string
	run      func(context.Context, string, ...string) ([]byte, error)
}

func PreserveDefaultSubscription(login *exec.Cmd, tenantID string) *DefaultSubscriptionGuard {
	return &DefaultSubscriptionGuard{login: login, tenantID: strings.TrimSpace(tenantID), run: execCommand}
}

func (g *DefaultSubscriptionGuard) SetStdin(r io.Reader)  { g.login.Stdin = r }
func (g *DefaultSubscriptionGuard) SetStdout(w io.Writer) { g.login.Stdout = w }
func (g *DefaultSubscriptionGuard) SetStderr(w io.Writer) { g.login.Stderr = w }

// Run returns the login error joined with any restore failure. Without a
// readable default before the login (no subscriptions, signed out), nothing is restored.
func (g *DefaultSubscriptionGuard) Run() error {
	previousID, previousTenantID, readErr := g.defaultSubscription()
	err := g.login.Run()
	if readErr != nil || previousID == "" {
		return err
	}
	// A successful login in the same tenant keeps an existing real subscription
	// default (and replaces a tenant-level placeholder when a real subscription
	// was just activated), so skip the extra `az account show` startup.
	if err == nil && g.tenantID != "" && strings.EqualFold(previousTenantID, g.tenantID) {
		return nil
	}
	if restoreErr := g.restore(previousID); restoreErr != nil {
		return errors.Join(err, fmt.Errorf("restore Azure CLI default subscription %s: %w", previousID, restoreErr))
	}
	return err
}

func (g *DefaultSubscriptionGuard) defaultSubscription() (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultSubscriptionTimeout)
	defer cancel()
	out, err := g.run(ctx, "az", "account", "show", "--query", "[id,tenantId]", "--output", "tsv")
	if err != nil {
		return "", "", azureCLIError(out, err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", "", nil
	}
	var tenantID string
	if len(fields) > 1 {
		tenantID = fields[1]
	}
	return fields[0], tenantID, nil
}

func (g *DefaultSubscriptionGuard) restore(previous string) error {
	if current, _, err := g.defaultSubscription(); err == nil && strings.EqualFold(current, previous) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultSubscriptionTimeout)
	defer cancel()
	if out, err := g.run(ctx, "az", "account", "set", "--subscription", previous); err != nil {
		return azureCLIError(out, err)
	}
	return nil
}
