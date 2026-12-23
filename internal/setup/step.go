package setup

type Step int

const (
	StepAccounts Step = iota
	StepPriming
	StepService
	StepLink
	StepSkill
	StepDone
)

func Steps() []Step {
	return []Step{StepAccounts, StepPriming, StepService, StepLink, StepSkill, StepDone}
}

func (s Step) Title() string {
	switch s {
	case StepAccounts:
		return "Accounts"
	case StepPriming:
		return "Priming"
	case StepService:
		return "Service"
	case StepLink:
		return "claude link"
	case StepSkill:
		return "Skill"
	}
	return "Done"
}
