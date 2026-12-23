package setup_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/accounts"
	"github.com/leeovery/switchboard/internal/config"
	"github.com/leeovery/switchboard/internal/setup"
)

func TestCheckAddingWritesNothing(t *testing.T) {
	t.Run("a run again", func(t *testing.T) {
		w := frame3(t)
		got, err := w.setup(t).CheckAdding(setup.Adding{Label: "Spare", Plan: "max5x"})
		if err != nil {
			t.Fatalf("CheckAdding error = %v", err)
		}
		if want := (config.NewAccount{Label: "Spare", Plan: "max"}); got.Account != want || got.NewPool != nil {
			t.Errorf("CheckAdding gives %+v, want %+v", got, want)
		}
		if got := w.readConfig(t); got != frameConfig {
			t.Errorf("the config reads\n%s\nwant it as it was", got)
		}
	})
	t.Run("a first run", func(t *testing.T) {
		w := newWorld(t)
		got, err := w.setup(t).CheckAdding(setup.Adding{Label: "Work", Plan: "pro"})
		if err != nil {
			t.Fatalf("CheckAdding error = %v", err)
		}
		if want := (config.NewAccount{Label: "Work", Plan: "pro"}); got.Account != want || got.NewPool != nil {
			t.Errorf("CheckAdding gives %+v, want %+v", got, want)
		}
		if _, err := os.Stat(w.config); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the config is there (%v), want none written", err)
		}
	})
}

func TestCheckAddingRefuses(t *testing.T) {
	tests := []struct {
		name   string
		adding setup.Adding
		field  setup.Field
		why    string
	}{
		{name: "no label", adding: setup.Adding{Plan: config.PlanNone}, field: setup.LabelField, why: "a label is required: every account has one"},
		{name: "a label of blanks", adding: setup.Adding{Label: " \u200b", Plan: config.PlanNone}, field: setup.LabelField, why: "is blank, showing nothing"},
		{name: "a label hiding the character after a sign", adding: setup.Adding{Label: "\u0600Spare", Plan: config.PlanNone}, field: setup.LabelField, why: "holds a sign that joins the character after it, such as an Arabic number sign, which can hide that character"},
		{name: "another account's label, in another case", adding: setup.Adding{Label: "side", Plan: config.PlanNone}, field: setup.LabelField, why: "another account has that label already, ignoring case: give each its own"},
		{name: "a plan config doesn't know", adding: setup.Adding{Label: "Spare", Plan: "max10x"}, field: setup.PlanField, why: "must be pro, max, ultra or none"},
		{name: "a wrong plan and a wrong label, the plan said", adding: setup.Adding{Label: "  ", Plan: "max10x"}, field: setup.PlanField, why: "must be pro, max, ultra or none"},
		{name: "no plan chosen", adding: setup.Adding{Label: "Spare"}, field: setup.PlanField, why: setup.PlanUnchosen},
		{name: "none chosen", adding: setup.Adding{Label: "Spare", Plan: config.PlanNone}, field: setup.PlanField, why: setup.PlanUnchosen},
		{name: "no plan chosen and a wrong label, the label said", adding: setup.Adding{Label: "side"}, field: setup.LabelField, why: "another account has that label already, ignoring case: give each its own"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := frame3(t)
			_, err := w.setup(t).CheckAdding(tt.adding)
			refused, ok := errors.AsType[*setup.Refused](err)
			if !ok || refused.Field != tt.field || refused.Why != tt.why {
				t.Fatalf("CheckAdding error = %v (%+v), want a Refused of field %d saying %q", err, refused, tt.field, tt.why)
			}
			if got := w.readConfig(t); got != frameConfig {
				t.Errorf("the config reads\n%s\nwant it as it was", got)
			}
		})
	}
}

func TestCheckAddingOfAConfigThatCantBeRead(t *testing.T) {
	w := newWorld(t)
	w.writeConfig(t, "[[account]]\nid = \"work\"\n\n[[account]]\nid = \"Work\"\n")
	_, err := w.setup(t).CheckAdding(setup.Adding{Label: "Spare", Plan: config.PlanNone})
	if _, refused := errors.AsType[*setup.Refused](err); refused || err == nil {
		t.Errorf("CheckAdding error = %v, want the config's own, not a Refused", err)
	}
}

func doneInPools(pools string) string {
	return "[[account]]\nid      = \"work\"\nlabel   = \"Work\"\nprimary = true\npool    = \"b2n8\"\n\n" +
		"[[account]]\nid    = \"side\"\nlabel = \"Side\"\npool  = \"b2n8\"\n\n" + pools
}

const (
	defaultPool = "[[pool]]\nid    = \"b2n8\"\nlabel = \"Default\"\n"
	fencedPools = "[[pool]]\nid    = \"b2n8\"\nlabel = \"Default\"\ndirs  = [\"/Code/work\"]\n\n[[pool]]\nid    = \"q7mt\"\nlabel = \"Acme\"\ndirs  = [\"/Code/acme\"]\n"
)

func TestSetupAddsAnAccountInThePoolTheVerbsActOn(t *testing.T) {
	w := newWorld(t)
	w.done(t)
	w.writeConfig(t, doneInPools(defaultPool))
	w.api.organizations = map[string]string{madeToken: "org-personal"}
	r := w.tokenRig(t, &fakeMaker{})

	account, err := r.s.CheckAdding(setup.Adding{Label: "Personal", Plan: "max"})
	if want := (config.NewAccount{Label: "Personal", Plan: "max", Pool: "b2n8"}); err != nil || account.Account != want {
		t.Fatalf("CheckAdding = %+v, %v, want %+v", account, err, want)
	}
	got, err := r.s.MakeToken(t.Context(), setup.TokenFor{Account: account.Account, Add: true}, nil)

	id := derivedID("org-personal")
	checkTokened(t, got, err, setup.Tokened{Result: setup.TokenSaved, Checked: accounts.Checked{Organization: "org-personal"}, ID: id})
	cfg, err := config.Load(w.config, nil)
	if err != nil {
		t.Fatalf("the config doesn't load: %v", err)
	}
	if added, _ := cfg.Accounts.ByID(id); added.Pool != "b2n8" {
		t.Errorf("Personal was added in pool %q, want b2n8, Default", added.Pool)
	}
}

func TestSetupRefusesToAddAnAccountWhereEveryPoolIsFenced(t *testing.T) {
	w := newWorld(t)
	w.done(t)
	w.writeConfig(t, doneInPools(fencedPools))
	r := w.tokenRig(t, &fakeMaker{})
	before := w.snapshot(t)

	_, err := r.s.CheckAdding(setup.Adding{Label: "Personal", Plan: "max"})
	if _, refused := errors.AsType[*setup.Refused](err); refused || !strings.Contains(fmt.Sprint(err), "switchboard accounts add <label> --pool <id>") {
		t.Errorf("CheckAdding error = %v, want the step's, saying to add it with accounts add --pool", err)
	}
	if _, needed := errors.AsType[*accounts.PoolNeededError](err); !needed {
		t.Errorf("CheckAdding error = %v, want an accounts.PoolNeededError", err)
	}

	_, err = r.s.MakeToken(t.Context(), adding, nil)
	if _, needed := errors.AsType[*accounts.PoolNeededError](err); !needed || r.maker.asked > 0 {
		t.Errorf("MakeToken() error = %v, made %d; want an accounts.PoolNeededError, with nothing made", err, r.maker.asked)
	}
	w.checkUnchanged(t, before)
}
