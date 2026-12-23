package accounts_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/identity"
)

func readOnly(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

func (w *world) configApart(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(w.config), "config")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "config.toml")
	if err := os.Rename(w.config, moved); err != nil {
		t.Fatal(err)
	}
	w.config = moved
	return dir
}

// The lock and tokens directory exist already, so a token can still be written.
func (w *world) stateReadOnly(t *testing.T) {
	t.Helper()
	w.writeToken(t, "work", "test-token-work", 0o600)
	if err := identity.NewFile(w.state).Update(func(*identity.Record) error { return nil }); err != nil {
		t.Fatal(err)
	}
	readOnly(t, w.state)
}

func TestAddingWritesTheRecordBeforeTheConfig(t *testing.T) {
	removed := identity.Entry{ID: sideID, Organization: organization, Label: "Old side", Added: before, Removed: before}
	tests := []struct {
		name    string
		record  []identity.Entry
		fail    func(t *testing.T, w *world)
		wantErr string
	}{
		{name: "the config not saved, a new account", fail: func(t *testing.T, w *world) { readOnly(t, w.configApart(t)) }, wantErr: "write config"},
		{name: "the config not saved, an account this Mac had", record: []identity.Entry{removed}, fail: func(t *testing.T, w *world) { readOnly(t, w.configApart(t)) }, wantErr: "write config"},
		{name: "the record not written", fail: func(t *testing.T, w *world) { w.stateReadOnly(t) }, wantErr: "write the accounts record"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, twoAccounts)
			w.writeRecord(t, tt.record...)
			tt.fail(t, w)

			_, err := w.unasked(t, &user{}).AddChecked(t.Context(), accounts.Adding{Account: config.NewAccount{Label: "Side"}}, tokenOf(t, sideToken),
				accounts.Checked{Organization: organization}, nil, accounts.Answer{})

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("AddChecked() = %v, want an error saying %q", err, tt.wantErr)
			}
			w.checkConfig(t, twoAccounts)
			w.checkNoToken(t, sideID)
			w.checkRecord(t, tt.record...)
		})
	}
}

func TestRemovingWritesTheRecordBeforeTheConfig(t *testing.T) {
	side := identity.Entry{ID: "side", Organization: organization, Added: before}
	tests := []struct {
		name    string
		fail    func(t *testing.T, w *world)
		wantErr string
	}{
		{name: "the config not saved", fail: func(t *testing.T, w *world) { readOnly(t, w.configApart(t)) }, wantErr: "write config"},
		{name: "the record not written", fail: func(t *testing.T, w *world) { w.stateReadOnly(t) }, wantErr: "write the accounts record"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, withSide)
			w.writeRecord(t, side)
			w.writeToken(t, "side", sideToken, 0o600)
			tt.fail(t, w)

			if _, err := w.registry(&user{}, nil).Remove("side"); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Remove() = %v, want an error saying %q", err, tt.wantErr)
			}
			w.checkConfig(t, withSide)
			w.checkToken(t, "side", sideToken)
			w.checkRecord(t, side)
		})
	}
}

func TestAReplacedTokenWhoseOrganizationIsntRecordedSaysSo(t *testing.T) {
	sideAt := twoAccounts + "\n[[account]]\nid    = \"k3f9\"\nlabel = \"Side\"\n"
	w := newWorld(t, sideAt)
	w.writeRecord(t, identity.Entry{ID: "k3f9", Added: now})
	w.writeToken(t, "k3f9", "test-token-stale", 0o600)
	readOnly(t, w.state)

	err := w.unasked(t, &user{}).SetTokenChecked(t.Context(), "k3f9", tokenOf(t, sideToken), accounts.Checked{Organization: organization})

	if err == nil || !strings.Contains(err.Error(), "k3f9's token is saved, but its organization isn't recorded") {
		t.Errorf("SetTokenChecked() = %v, want it saying the token's saved and the record isn't", err)
	}
	w.checkToken(t, "k3f9", sideToken)
	w.checkRecord(t, identity.Entry{ID: "k3f9", Added: now})
}

func TestAReplacedTokenIsHeldToTheRecordUnderItsLock(t *testing.T) {
	sideAt := twoAccounts + "\n[[account]]\nid    = \"k3f9\"\nlabel = \"Side\"\n"
	w := newWorld(t, sideAt)
	w.writeRecord(t, identity.Entry{ID: "k3f9", Organization: organization, Added: now})
	w.writeToken(t, "k3f9", "test-token-stale", 0o600)
	changing, release := make(chan struct{}), make(chan struct{})
	changed := make(chan error, 1)
	go func() {
		changed <- identity.NewFile(w.state).Update(func(r *identity.Record) error {
			close(changing)
			<-release
			r.Accounts[0].Organization = "test-org-other"
			return nil
		})
	}()
	<-changing
	replaced := make(chan error, 1)
	go func() {
		replaced <- w.unasked(t, &user{}).SetTokenChecked(t.Context(), "k3f9", tokenOf(t, sideToken), accounts.Checked{Organization: organization})
	}()
	select {
	case err := <-replaced:
		t.Fatalf("SetTokenChecked() = %v while the record was being changed, want it waiting on the record's lock", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	if _, ok := errors.AsType[*accounts.OtherSubscriptionError](<-replaced); !ok {
		t.Error("SetTokenChecked() saved the token, want it refused as the record has the account's organization now")
	}
	w.checkToken(t, "k3f9", "test-token-stale")
}
