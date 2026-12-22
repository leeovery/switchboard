package router_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/switchboard/internal/logs/logstest"
)

func TestAModelWhoseThinkingIsntKnownIsToldOfOnceARun(t *testing.T) {
	log := logstest.Capture(t)
	up := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(up.Close)
	ask := func(proxy string, models ...string) {
		for _, model := range models {
			body := strings.Replace(messages, "claude-opus-5-5", model, 1)
			readAll(t, send(t, http.MethodPost, proxy+"/v1/messages", claudeCode(workToken), strings.NewReader(body)))
		}
	}
	told := func() []string {
		var models []string
		for _, line := range log.Lines() {
			if strings.Contains(line, "taken as tied") {
				if !strings.Contains(line, "level=INFO") {
					t.Errorf("the log tells of a model as\n%s\nwant it at info", line)
				}
				_, model, _ := strings.Cut(line, "model=")
				models = append(models, model)
			}
		}
		return models
	}

	proxy := serveProxy(t, newRouter(t, up.URL))
	ask(proxy, "claude-opus-7", "claude-opus-5-5", "claude-opus-5-6", "claude-opus-7", "claude-novel-1", "claude-opus-7")
	want := []string{"claude-opus-7", "claude-novel-1"}
	if got := told(); !slices.Equal(got, want) {
		t.Errorf("the log tells of %q, want %q: each model it doesn't know, once", got, want)
	}

	ask(serveProxy(t, newRouter(t, up.URL)), "claude-opus-7")
	if got, want := told(), append(want, "claude-opus-7"); !slices.Equal(got, want) {
		t.Errorf("once the router has run again, the log tells of %q, want %q", got, want)
	}
}
