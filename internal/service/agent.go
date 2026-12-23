package service

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/leeovery/switchboard/internal/router"
	"github.com/leeovery/switchboard/internal/routercopy"
)

const (
	// Past this launchd kills the router. Its default, 20 seconds, is shorter than
	// the drain alone.
	exitTimeout = router.StopTimeout + saveMargin
	// To save state and write the request ledger's last lines after the drain.
	saveMargin = 7 * time.Second
)

const (
	configFlag   = "--config"
	logLevelFlag = "--log-level"
	fromFlag     = "--" + routercopy.FromFlag
)

// A value flag given without = takes the next argument, whatever it reads.
var valueFlags = []string{fromFlag, configFlag, logLevelFlag}

// The router reads its tokens from files, so it needs no more of the installer's
// environment than these.
var carried = []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "SWITCHBOARD_CONFIG", "SWITCHBOARD_LOG_LEVEL", "CLAUDE_CONFIG_DIR"}

// launchd runs the router in /, so these are carried absolute. The XDG ones stay
// as they are: switchboard ignores a relative one.
var madeAbsolute = []string{"SWITCHBOARD_CONFIG", "CLAUDE_CONFIG_DIR"}

type agent struct {
	Label       string
	Program     []string
	Environment []variable
	Log         string
	// Seconds.
	ExitTimeOut int
	own         routercopy.Copy
	from        string
	// built is from with its links followed, "" for an agent not described.
	built string
}

type variable struct {
	Name, Value string
}

func (s *Service) agent(opts InstallOptions) (agent, error) {
	own, err := s.routerCopy()
	if err != nil {
		return agent{}, fmt.Errorf("find the router's copy of switchboard: %w", err)
	}
	program := []string{own.Path(), "serve", fromFlag, opts.Executable}
	config, err := absolute(opts.Config)
	if err != nil {
		return agent{}, fmt.Errorf("find the config file: %w", err)
	}
	if config != "" {
		program = append(program, configFlag, config)
	}
	if opts.LogLevel != "" {
		program = append(program, logLevelFlag, opts.LogLevel)
	}
	environment, err := s.variables(opts)
	if err != nil {
		return agent{}, err
	}
	return agent{Label: Label, Program: program, Environment: environment, Log: s.Log(), ExitTimeOut: int(exitTimeout / time.Second), own: own, from: opts.Executable}, nil
}

// The plist names the copy by its path, so a router given an empty HOME can
// still run it: the copy is under the user's home then.
func (s *Service) routerCopy() (routercopy.Copy, error) {
	return routercopy.Find(s.cfg.Getenv, func() (string, error) { return cmp.Or(s.home, s.cfg.Home), nil })
}

func (s *Service) variables(opts InstallOptions) ([]variable, error) {
	if opts.environment == nil {
		return carry(s.cfg.Getenv)
	}
	names := slices.Sorted(maps.Keys(opts.environment))
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(carriedRank(a), carriedRank(b)) })
	environment := make([]variable, len(names))
	for i, name := range names {
		environment[i] = variable{Name: name, Value: opts.environment[name]}
	}
	return environment, nil
}

func carriedRank(name string) int {
	if i := slices.Index(carried, name); i >= 0 {
		return i
	}
	return len(carried)
}

func carry(getenv func(string) string) ([]variable, error) {
	var environment []variable
	for _, name := range carried {
		value := getenv(name)
		if value == "" {
			continue
		}
		if slices.Contains(madeAbsolute, name) {
			var err error
			if value, err = absolute(value); err != nil {
				return nil, fmt.Errorf("find %s: %w", name, err)
			}
		}
		environment = append(environment, variable{Name: name, Value: value})
	}
	return environment, nil
}

func (a agent) plist() ([]byte, error) {
	var b bytes.Buffer
	if err := plistTemplate.Execute(&b, a); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ProcessType is Interactive as launchd otherwise throttles the CPU and I/O of a
// router every Claude Code request waits on.
var plistTemplate = template.Must(template.New("plist").Funcs(template.FuncMap{"xml": xmlText}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>{{xml .Label}}</string>
	<key>ProgramArguments</key>
	<array>
	{{- range .Program}}
		<string>{{xml .}}</string>
	{{- end}}
	</array>
	{{- with .Environment}}
	<key>EnvironmentVariables</key>
	<dict>
		{{- range .}}
		<key>{{xml .Name}}</key>
		<string>{{xml .Value}}</string>
		{{- end}}
	</dict>
	{{- end}}
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ExitTimeOut</key>
	<integer>{{.ExitTimeOut}}</integer>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>StandardOutPath</key>
	<string>{{xml .Log}}</string>
	<key>StandardErrorPath</key>
	<string>{{xml .Log}}</string>
</dict>
</plist>
`))

var xmlText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
