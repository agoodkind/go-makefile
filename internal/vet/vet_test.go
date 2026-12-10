package vet_test

import (
	"errors"
	"slices"
	"testing"

	"goodkind.io/go-makefile/internal/vet"
)

func TestRunVet(t *testing.T) {
	t.Parallel()

	const finding = `{
		"example": {
			"printf": [{
				"posn": "main.go:4:13",
				"message": "wrong format",
				"related": [{"posn": "main.go:3:8", "message": "format defined here"}]
			}]
		}
	}`
	const analyzerError = `{"example":{"printf":{"error":"cannot load prerequisite"}}}`

	tests := []struct {
		name      string
		stdout    string
		stderr    string
		err       error
		status    int
		output    []string
		violation bool
	}{
		{
			name:   "pass",
			stdout: "{}\n{}\n",
		},
		{
			name:   "findings with a successful process exit",
			stdout: "{}\n" + finding,
			status: 1,
			output: []string{
				"main.go:4:13: wrong format (printf)",
				"main.go:3:8: format defined here",
			},
			violation: true,
		},
		{
			name:   "older Go driver writes findings to stderr",
			stderr: "# dependency\n{}\n# example\n" + finding + "\n",
			status: 1,
			output: []string{
				"main.go:4:13: wrong format (printf)",
				"main.go:3:8: format defined here",
			},
			violation: true,
		},
		{
			name:   "analyzer error",
			stdout: analyzerError,
			status: 1,
			output: []string{"printf: cannot load prerequisite"},
		},
		{
			name:   "analyzer error with source findings",
			stdout: analyzerError + "\n" + finding,
			status: 1,
			output: []string{
				"printf: cannot load prerequisite",
				"main.go:4:13: wrong format (printf)",
				"main.go:3:8: format defined here",
			},
			violation: true,
		},
		{
			name:   "tool startup error",
			stderr: "tool output\n",
			err:    errors.New("cannot start vet"),
			status: 1,
			output: []string{"tool output", "cannot start vet"},
		},
	}

	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				result := vet.Run(
					func() ([][]string, error) { return [][]string{{"vet", "-json", "main.go"}}, nil },
					func([]string) ([]byte, []byte, error) {
						return []byte(test.stdout), []byte(test.stderr), test.err
					},
				)
				if result.Status != test.status {
					t.Errorf("status = %d, want %d", result.Status, test.status)
				}

				if result.Violation != test.violation {
					t.Errorf("violation = %t, want %t", result.Violation, test.violation)
				}

				if !slices.Equal(result.Output, test.output) {
					t.Errorf("output = %q, want %q", result.Output, test.output)
				}
			},
		)
	}
}
