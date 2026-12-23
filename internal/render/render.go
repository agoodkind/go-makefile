// Package render applies scaffold templates to JSON from standard input.
package render

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"text/template"
)

type context struct {
	Binary  string `json:"Binary"`
	Cmd     string `json:"Cmd"`
	Layout  string `json:"Layout"`
	Vpkg    string `json:"Vpkg"`
	BaseURL string `json:"BaseURL"`
}

// Run applies the template in the first argument and returns its exit code.
//
// The command reads project settings from standard input.
//
// Example input for a library project:
//
//	{"Layout":"library"}
func Run() int {
	component := slog.String("component", "render")
	slog.Info("render template", component)

	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: render <template-path>")

		return 1
	}

	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: read stdin: %v\n", err)

		return 1
	}

	var ctx context
	err = json.Unmarshal(raw, &ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: json: %v\n", err)

		return 1
	}

	templatePath := filepath.Clean(flag.Arg(0))
	templateSource, err := os.ReadFile(templatePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: read template: %v\n", err)

		return 1
	}

	scaffold, err := template.New("t").Delims("[[", "]]").Option("missingkey=error").Parse(
		string(templateSource),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: parse: %v\n", err)

		return 1
	}

	err = scaffold.Execute(os.Stdout, ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: execute: %v\n", err)

		return 1
	}

	return 0
}
