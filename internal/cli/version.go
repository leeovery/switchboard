package cli

import (
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/leeovery/switchboard/internal/redact"
)

// A dashboard reads an upgrade's version by this, so its form only changes in
// ways an older version can still read.
const versionSaid = " version "

const versionTemplate = "{{.DisplayName}}" + versionSaid + "{{.Version}}\n"

func newVersionCommand(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version, as --version does",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), cmd.Root().DisplayName()+versionSaid+a.Version+"\n")
			return err
		},
	}
}

func versionIn(out []byte) (string, error) {
	said := strings.TrimSpace(string(out))
	_, version, ok := strings.Cut(said, versionSaid)
	if !ok || version == "" || strings.ContainsFunc(version, unicode.IsSpace) {
		return "", fmt.Errorf("it printed %q, not its version", redact.Text(said))
	}
	return version, nil
}
