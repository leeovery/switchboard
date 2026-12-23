package shell

import (
	"bytes"
	"embed"
	"fmt"
	"strings"
	"text/template"
)

//go:embed init/*.tmpl
var inits embed.FS

// Init returns sh's file. bash's sources the completion script from a file beside
// it, as sh, which can read bash's startup file, can't parse the script. Sourced,
// the file prints nothing and ends with a status of 0.
func Init(sh Shell, dir, bin string, completion []byte) ([]byte, error) {
	name := string(sh) + ".tmpl"
	tmpl, err := template.New(name).Funcs(template.FuncMap{"quote": singleQuoted(sh)}).ParseFS(inits, "init/"+name)
	if err != nil {
		return nil, fmt.Errorf("switchboard has no file for %s: %w", sh, err)
	}
	var b bytes.Buffer
	err = tmpl.Execute(&b, struct {
		Bin, Completion, CompletionFile string
	}{Bin: bin, Completion: strings.TrimRight(string(completion), "\n"), CompletionFile: CompletionFile(dir)})
	if err != nil {
		return nil, fmt.Errorf("write switchboard's file for %s: %w", sh, err)
	}
	return b.Bytes(), nil
}

func singleQuoted(sh Shell) func(string) string {
	if sh == Fish {
		escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace
		return func(s string) string { return "'" + escape(s) + "'" }
	}
	return func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
}

func doubleQuoted(sh Shell) func(string) string {
	if sh == Fish {
		return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`).Replace
	}
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace
}
