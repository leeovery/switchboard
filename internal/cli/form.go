package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"
)

const jsonUsage = "print JSON, as off a terminal"

type formFlags struct {
	json, pretty bool
}

// add wraps cmd.Args, so it's called after that's set.
func (f *formFlags) add(cmd *cobra.Command) {
	f.addWithJSON(cmd, jsonUsage)
}

func (f *formFlags) addWithJSON(cmd *cobra.Command, usage string) {
	cmd.Flags().BoolVar(&f.json, "json", false, usage)
	cmd.Flags().BoolVar(&f.pretty, "pretty", false, "print the form for a person, as on a terminal")
	next := cmd.Args
	if next == nil {
		next = cobra.ArbitraryArgs
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if f.json && f.pretty {
			return errors.New("--json prints JSON, so it takes no --pretty")
		}
		return next(cmd, args)
	}
}

func (a *app) printsJSON(f formFlags, out io.Writer) bool {
	var asJSON bool
	var why string
	switch {
	case f.json:
		asJSON, why = true, "--json"
	case f.pretty:
		why = "--pretty"
	case a.Terminal(out):
		why = "stdout is a terminal"
	default:
		asJSON, why = true, "stdout isn't a terminal"
	}
	logger.Debug("chose the form to print", "json", asJSON, "because", why)
	return asJSON
}

// schema goes up only when a field's meaning changes or one is removed, not
// when one is added.
const schema = 1

func writeJSON(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("print JSON: %w", err)
	}
	marked, err := schemaFirst(body)
	if err != nil {
		return fmt.Errorf("print %T: %w", v, err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, marked, "", "  "); err != nil {
		return fmt.Errorf("print JSON: %w", err)
	}
	out.WriteByte('\n')
	_, err = out.WriteTo(w)
	return err
}

func writeStored(w io.Writer, line []byte) error {
	return writeStoredInPool(w, line, "")
}

func writeStoredInPool(w io.Writer, line []byte, poolLabel string) error {
	var lead []byte
	if poolLabel != "" {
		label, err := json.Marshal(poolLabel)
		if err != nil {
			return fmt.Errorf("print a stored line's pool: %w", err)
		}
		lead = append([]byte(`"pool_label":`), label...)
	}
	marked, err := schemaFirst(line, lead...)
	if err != nil {
		return fmt.Errorf("print a stored line: %w", err)
	}
	_, err = w.Write(append(marked, '\n'))
	return err
}

func schemaFirst(object []byte, lead ...byte) ([]byte, error) {
	fields, ok := bytes.CutPrefix(bytes.TrimSpace(object), []byte("{"))
	if !ok {
		return nil, errors.New("it isn't a JSON object")
	}
	fields = bytes.TrimSpace(fields)
	marked := []byte(`{"schema":` + strconv.Itoa(schema))
	if len(lead) > 0 {
		marked = append(append(marked, ','), lead...)
	}
	if !bytes.HasPrefix(fields, []byte("}")) {
		marked = append(marked, ',')
	}
	return append(marked, fields...), nil
}
