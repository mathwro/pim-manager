package azureauth

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// guardLogin returns a login command that runs nothing and exits 0 (or 1).
func guardLogin(t *testing.T, fail bool) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pattern := "^$"
	if fail {
		pattern = "^TestDefaultSubscriptionGuardFailingLogin$"
	}
	command := exec.Command(executable, "-test.run="+pattern)
	command.Env = append(os.Environ(), "PIM_TEST_GUARD_LOGIN_FAIL=1")
	return command
}

func TestDefaultSubscriptionGuardFailingLogin(t *testing.T) {
	if os.Getenv("PIM_TEST_GUARD_LOGIN_FAIL") == "1" {
		os.Exit(1)
	}
}

func TestDefaultSubscriptionGuardRestoresChangedDefault(t *testing.T) {
	for _, tc := range []struct {
		name      string
		tenantID  string
		defaults  []string // `az account show --query [id,tenantId]` TSV results in call order; "!" fails
		loginFail bool
		wantShows int
		wantSet   bool
	}{
		{name: "login switched default to another tenant", tenantID: "tenant-b", defaults: []string{"sub-a\ttenant-a", "sub-c\ttenant-b"}, wantShows: 2, wantSet: true},
		{name: "default already in target tenant skips post-login show", tenantID: "tenant-a", defaults: []string{"sub-a\tTENANT-A"}, wantShows: 1},
		{name: "tenant-level placeholder default in target tenant skips restore", tenantID: "tenant-a", defaults: []string{"tenant-a\ttenant-a"}, wantShows: 1},
		{name: "default kept when target tenant unknown", defaults: []string{"sub-a\ttenant-a", "SUB-A\ttenant-a"}, wantShows: 2},
		{name: "no default before login", tenantID: "tenant-a", defaults: []string{"!"}, wantShows: 1},
		{name: "failed login in another tenant still restores", tenantID: "tenant-b", defaults: []string{"sub-a\ttenant-a", "sub-c\ttenant-b"}, loginFail: true, wantShows: 2, wantSet: true},
		{name: "failed login in same tenant checks post-login default", tenantID: "tenant-a", defaults: []string{"sub-a\ttenant-a", "sub-c\ttenant-a"}, loginFail: true, wantShows: 2, wantSet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls [][]string
			shows := 0
			guard := PreserveDefaultSubscription(guardLogin(t, tc.loginFail), tc.tenantID)
			guard.run = func(_ context.Context, name string, args ...string) ([]byte, error) {
				calls = append(calls, append([]string{name}, args...))
				if args[1] == "set" {
					return nil, nil
				}
				shows++
				if len(tc.defaults) == 0 {
					t.Fatalf("unexpected extra az account show call: %v", calls)
				}
				next := tc.defaults[0]
				tc.defaults = tc.defaults[1:]
				if next == "!" {
					return []byte("ERROR: Please run 'az login' to setup account."), errors.New("exit status 1")
				}
				return []byte(next + "\n"), nil
			}
			err := guard.Run()
			if (err != nil) != tc.loginFail {
				t.Fatalf("Run() error = %v, want login failure %v", err, tc.loginFail)
			}
			if shows != tc.wantShows {
				t.Fatalf("az account show calls = %d, want %d (%v)", shows, tc.wantShows, calls)
			}
			set := []string{"az", "account", "set", "--subscription", "sub-a"}
			gotSet := len(calls) > 0 && reflect.DeepEqual(calls[len(calls)-1], set)
			if gotSet != tc.wantSet {
				t.Fatalf("calls = %v, want restore %v", calls, tc.wantSet)
			}
		})
	}
}

func TestDefaultSubscriptionGuardReportsRestoreFailure(t *testing.T) {
	defaults := []string{"sub-a\ttenant-a", "sub-c\ttenant-b"}
	guard := PreserveDefaultSubscription(guardLogin(t, false), "tenant-b")
	guard.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "set" {
			return []byte("ERROR: subscription not found"), errors.New("exit status 1")
		}
		next := defaults[0]
		defaults = defaults[1:]
		return []byte(next), nil
	}
	err := guard.Run()
	if err == nil || !strings.Contains(err.Error(), "restore Azure CLI default subscription sub-a") || !strings.Contains(err.Error(), "subscription not found") {
		t.Fatalf("expected actionable restore failure, got %v", err)
	}
}
