package cli_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/switchboard/internal/claude"
	"github.com/leeovery/switchboard/internal/quota"
	"github.com/leeovery/switchboard/internal/status"
)

func TestStatusWorksOutWhatARouterFromBeforeDoesntGive(t *testing.T) {
	built := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	given := status.Document{
		GeneratedAt: built, Source: status.SourceRouter, Best: "side", Router: status.Health{Healthy: true},
		Accounts: []status.Account{
			{ID: "work", Label: "Work", Reserve: 0.05, TokenSet: true, FetchedAt: built, Windows: []quota.Window{
				{Key: "5h", Label: "Session", Utilization: 0.4, ResetsAt: built.Add(3 * time.Hour)},
				{Key: "7d", Label: "Week", Utilization: 0.93, ResetsAt: built.Add(4 * 24 * time.Hour)},
			}},
			{ID: "personal", Label: "Personal"},
			{ID: "side", Label: "Side", TokenSet: true, FetchedAt: built, Windows: []quota.Window{
				{Key: "5h", Label: "Session", Utilization: 0.2, ResetsAt: built.Add(time.Hour)},
				{Key: "7d", Label: "Week", Utilization: 0.1, ResetsAt: built.Add(6 * 24 * time.Hour)},
			}},
		},
	}
	want := given.WorkedOut(claude.Policy())
	if want.ComingUp == nil || want.Pool.Windows == nil {
		t.Fatalf("WorkedOut() = %+v, want what's coming up and the pool", want)
	}
	tests := []struct {
		name string
		doc  status.Document
	}{
		{name: "from a router from before, which gives none of it", doc: given},
		{name: "from a router that gives it, as it gave it", doc: want},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServeSetup(t, "http://127.0.0.1:1", nil)
			srv.accounts = threeAccounts
			srv.writeConfig(t)
			serveRouter(t, srv.socket(), new(atomic.Int64), map[string]http.HandlerFunc{
				"GET /status": func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(tt.doc) },
			})
			if got := statusJSON(t, srv.deps); !reflect.DeepEqual(got, want) {
				t.Errorf("switchboard status --json printed\n%+v\nwant the router's document with what's worked out of it\n%+v", got, want)
			}
		})
	}
}

// The router never plays it, as it builds a document at every ask.
func TestStatusAndUsageGiveTheMarginTheRouterLeftOut(t *testing.T) {
	built := time.Date(2026, 9, 28, 13, 12, 0, 0, time.UTC)
	half := func(id string) status.Account {
		return status.Account{ID: id, Label: id, TokenSet: true, FetchedAt: built, Windows: []quota.Window{
			{Key: "7d", Label: "Week", Utilization: 0.5, ResetsAt: built.Add(6 * 24 * time.Hour)},
		}}
	}
	doc := status.Document{
		GeneratedAt: built, Source: status.SourceRouter, Router: status.Health{Healthy: true}, Demand: &status.Demand{Day: 0.008, Hours: 24},
		Accounts: []status.Account{half("work"), half("side")},
	}
	srv := newServeSetup(t, "http://127.0.0.1:1", nil)
	srv.writeConfig(t)
	srv.deps.Now = func() time.Time { return built }
	serveRouter(t, srv.socket(), new(atomic.Int64), map[string]http.HandlerFunc{
		"GET /health": reportsPools,
		"GET /status": func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(doc) },
	})

	for _, verb := range []string{"status", "usage"} {
		t.Run(verb, func(t *testing.T) {
			got := run(t, srv.deps, verb, "--json")
			var printed status.Document
			if err := json.Unmarshal([]byte(got.stdout), &printed); err != nil {
				t.Fatalf("switchboard %s --json = %+v, want a document (%v)", verb, got, err)
			}
			// One week at 0.8% an hour is gone in 125 hours, short of the resets in 144.
			if m := printed.Margin; m == nil || m.Lasts || m.RunsOut.Sub(built) < 120*time.Hour || m.RunsOut.Sub(built) > 144*time.Hour || m.Less == 0 {
				t.Errorf("switchboard %s --json gives the margin %+v, want the pool running out before its resets, and how much less would last", verb, m)
			}
		})
	}
}
