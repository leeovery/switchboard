package setup

import "github.com/leeovery/switchboard/internal/skill"

// Skill returns a row to draw even if it fails.
func (s *Setup) Skill() (Said, error) {
	found, err := skill.Refresh(s.SkillFile)
	if err != nil {
		return notInstalled(err), err
	}
	at := s.fromHome(s.SkillFile)
	switch {
	case !found.Installed:
		if err := skill.Install(s.SkillFile); err != nil {
			return notInstalled(err), err
		}
		logger.Info("installed the skill", "path", s.SkillFile)
		return Said{Mark: Done, Label: "Installed", Detail: at}, nil
	case found.Rewritten:
		logger.Info("brought the skill up to date", "path", s.SkillFile, "was", found.Was)
		return Said{Mark: Done, Label: "Updated", Detail: at}, nil
	}
	return Said{Mark: Done, Label: "Up to date", Detail: at}, nil
}

func notInstalled(err error) Said {
	return Said{Mark: Failed, Label: NotInstalled, Detail: err.Error()}
}
