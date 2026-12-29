package setup

import (
	"errors"

	"github.com/leeovery/switchboard/internal/hooks"
)

func (s *Setup) Hooks() Said {
	switchboard, err := s.Binary()
	if err != nil {
		logger.Warn("can't find switchboard's binary for the hooks", "error", err)
		return withoutHooks(err)
	}
	path := s.HookFiles.Settings
	outcome, err := s.HookFiles.Install(switchboard)
	does := "Claude Code says when a session doesn't start through switchboard, and how the pool's pace stands · " + s.fromHome(path)
	leftOut, some := errors.AsType[*hooks.LeftOutError](err)
	switch {
	case some:
		logger.Warn("installed the hooks but for some events, left alone as they hold no array", "path", path, "events", leftOut.Events)
		return Said{Mark: Warning, Label: hooksLabel, Detail: leftOut.Error() + " · " + s.fromHome(path)}
	case err != nil:
		logger.Warn("can't install the hooks", "path", path, "error", err)
		return withoutHooks(err)
	case outcome == hooks.Installed:
		logger.Info("installed the hooks", "path", path)
		return Said{Mark: Done, Label: hooksLabel, Detail: does}
	case outcome == hooks.PutRight:
		logger.Info("put the hooks right", "path", path)
		return Said{Mark: Done, Label: hooksLabel, Detail: "put right: " + does}
	}
	return Said{Mark: Done, Label: hooksLabel, Detail: "in place: " + does}
}

const hooksLabel = "Hooks"

func withoutHooks(err error) Said {
	return Said{
		Mark:   Warning,
		Label:  hooksLabel,
		Detail: "setup carries on without them, so no session says it isn't through switchboard, or hears the pool's pace: " + err.Error(),
	}
}
