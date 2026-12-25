package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/skill"
)

func newAgentCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "agent",
		Short: "Print the guide Claude follows to use switchboard",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), skill.Guide())
			return err
		},
	}
}
