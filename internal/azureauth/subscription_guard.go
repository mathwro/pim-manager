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
	login *exec.Cmd
	run   func(context.Context, string, ...string) ([]byte, error)
}

func PreserveDefaultSubscription(login *exec.Cmd) *DefaultSubscriptionGuard {
	return &DefaultSubscriptionGuard{login: login, run: execCommand}
}

func (g *DefaultSubscriptionGuard) SetStdin(r io.Reader)  { g.login.Stdin = r }
func (g *DefaultSubscriptionGuard) SetStdout(w io.Writer) { g.login.Stdout = w }
func (g *DefaultSubscriptionGuard) SetStderr(w io.Writer) { g.login.Stderr = w }

// Run returns the login error joined with any restore failure. Without a
// readable default before the login (no subscriptions, signed out), nothing is restored.
func (g *DefaultSubscriptionGuard) Run() error {
	previous, readErr := g.defaultSubscription()
	err := g.login.Run()
	if readErr != nil || previous == "" {
		return err
	}
	if restoreErr := g.restore(previous); restoreErr != nil {
		return errors.Join(err, fmt.Errorf("restore Azure CLI default subscription %s: %w", previous, restoreErr))
	}
	return err
}

func (g *DefaultSubscriptionGuard) defaultSubscription() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultSubscriptionTimeout)
	defer cancel()
	out, err := g.run(ctx, "az", "account", "show", "--query", "id", "--output", "tsv")
	if err != nil {
		return "", azureCLIError(out, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *DefaultSubscriptionGuard) restore(previous string) error {
	if current, err := g.defaultSubscription(); err == nil && strings.EqualFold(current, previous) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultSubscriptionTimeout)
	defer cancel()
	if out, err := g.run(ctx, "az", "account", "set", "--subscription", previous); err != nil {
		return azureCLIError(out, err)
	}
	return nil
}
