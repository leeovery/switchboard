package cli

import (
	"cmp"

	"github.com/leeovery/switchboard/internal/status"
)

func (a *app) projects() status.Projects {
	if a.Root == nil {
		return status.Projects{}
	}
	home, _ := a.HomeDir()
	return status.NewProjects(status.ProjectsConfig{
		Root: a.Root, Home: home, TempDir: cmp.Or(a.Getenv("TMPDIR"), "/tmp"), UID: a.UID, Find: a.FindProject,
		Repository: a.RepositoryOf,
	})
}
