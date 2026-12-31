package gomakecmd_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

// Make splits include directives at unescaped spaces.
func makeIncludePath(repoRoot, filename string) string {
	return strings.ReplaceAll(filepath.Join(repoRoot, filename), " ", `\ `)
}

func TestCleanRemovesOnlyTheRequestedPath(t *testing.T) {
	t.Parallel()

	root := gomk.TestRepositoryRoot(t)
	for _, test := range []struct {
		target   string
		makefile string
		path     string
	}{
		{"clean", "go.mk", "build output"},
		{"clean-dist", "go-build.mk", "build output/probe"},
	} {
		dir := t.TempDir()
		writeConsumerFile(t, dir, "build", "keep")
		writeConsumerFile(t, dir, "output", "keep")
		writeConsumerFile(t, dir, test.path, "remove")

		output, err := runConsumerMake(
			dir,
			"-f",
			filepath.Join(root, test.makefile),
			test.target,
			"BINARY=build output",
			"CMD=.",
			"DIST_DIR=build output",
			"GO_MK_DEV_DIR="+root,
			"GO_MK_BIN="+gomk.BuiltTestEngine(t),
		)
		if err != nil {
			t.Fatalf("make %s: %v\n%s", test.target, err, output)
		}

		if _, err := os.Stat(filepath.Join(dir, "build output")); !os.IsNotExist(err) {
			t.Fatalf("expected make %s to remove build output, got %v", test.target, err)
		}

		for _, name := range []string{"build", "output"} {
			gomk.AssertFixtureFileText(t, filepath.Join(dir, name), "keep")
		}
	}
}

func TestMakeEntryPoints(t *testing.T) {
	t.Parallel()

	repoRoot := gomk.TestRepositoryRoot(t)

	canonical, err := os.ReadFile(filepath.Join(repoRoot, "templates", "Makefile.tmpl"))
	if err != nil {
		t.Fatal(err)
	}

	renderer, err := template.New("Makefile").Delims("[[", "]]").Option("missingkey=error").Parse(
		string(canonical),
	)
	if err != nil {
		t.Fatal(err)
	}

	engine := gomk.BuiltTestEngine(t)

	for _, layout := range []string{"binary", "library"} {
		for _, source := range []string{"canonical", "embedded"} {
			t.Run(
				layout+"/"+source,
				func(t *testing.T) {
					t.Parallel()

					consumer, err := os.MkdirTemp(t.TempDir(), "consumer checkout ")
					if err != nil {
						t.Fatal(err)
					}

					if err := os.WriteFile(
						filepath.Join(consumer, "go.mod"),
						[]byte("module example.com/probe\n\ngo 1.26.4\n"),
						0o644,
					); err != nil {
						t.Fatal(err)
					}

					context := struct {
						Layout           string
						Binary           string
						Cmd              string
						Vpkg             string
						BootstrapInclude string
					}{
						Layout: layout,
						Binary: "probe",
						Cmd:    "./cmd/probe",
					}
					if source == "embedded" {
						command := exec.Command(engine, "scaffold", "--"+layout, "--yes")
						command.Dir = consumer
						if output, err := command.CombinedOutput(); err != nil {
							t.Fatalf("scaffold failed: %v\n%s", err, output)
						}
					} else {
						var makefile bytes.Buffer
						if err := renderer.Execute(&makefile, context); err != nil {
							t.Fatal(err)
						}

						if err := os.WriteFile(
							filepath.Join(consumer, "Makefile"),
							makefile.Bytes(),
							0o644,
						); err != nil {
							t.Fatal(err)
						}

						bootstrap, err := os.ReadFile(filepath.Join(repoRoot, "bootstrap.mk"))
						if err != nil {
							t.Fatal(err)
						}

						if err := os.WriteFile(
							filepath.Join(consumer, "bootstrap.mk"),
							bootstrap,
							0o644,
						); err != nil {
							t.Fatal(err)
						}
					}

					gomk.SeedTestEngine(t, consumer)
					provision := exec.CommandContext(t.Context(), engine, "provision")
					provision.Dir = consumer
					provision.Env = append(
						os.Environ(),
						"GO_MK_DIR=.gomk",
						"GO_MK_DEV_DIR="+repoRoot,
						"GO_MK_MODULES=go-build.mk go-release.mk",
						"_GO_MK_PROVISIONED=",
					)
					if output, err := provision.CombinedOutput(); err != nil {
						t.Fatalf("provision entry-point fixture: %v\n%s", err, output)
					}

					command := exec.Command("make")
					command.Dir = consumer
					command.Env = append(
						os.Environ(),
						"GO_MK_DIR=.gomk",
						"GO_MK_DEV_DIR=",
						"GO_MK_BIN="+engine,
						"_GO_MK_PROVISIONED=1",
						"GOWORK=off",
						"MAKEFLAGS=",
					)
					output, err := command.CombinedOutput()
					if err != nil {
						t.Fatalf("bare make failed: %v\n%s", err, output)
					}

					if !strings.Contains(string(output), "Canonical entry points:") {
						t.Fatalf("bare make did not print help: %s", output)
					}

					for _, target := range []string{"check", "lint"} {
						for _, scenario := range []struct {
							name      string
							variables []string
						}{
							{name: "lint"},
							{name: "workspace", variables: []string{"GO_MK_WORKSPACE_USE=."}},
							{
								name:      "generate",
								variables: []string{"GO_MK_GENERATE=generate-required"},
							},
							{name: "cgo", variables: []string{"GO_MK_CGO_DEPS=required"}},
						} {
							t.Run(
								target+"/"+scenario.name,
								func(t *testing.T) {
									arguments := append([]string{target}, scenario.variables...)
									command := exec.Command("make", arguments...)
									command.Dir = consumer
									command.Env = append(
										os.Environ(),
										"GO_MK_DIR=.gomk",
										"GO_MK_DEV_DIR=",
										"GO_MK_BIN="+engine,
										"_GO_MK_PROVISIONED=1",
										"GOWORK=off",
										"MAKEFLAGS=",
									)
									output, err := command.CombinedOutput()
									if err == nil {
										t.Fatalf("make %s succeeded: %s", target, output)
									}

									if !strings.Contains(
										string(output),
										"make "+target+" is not supported. Run make build directly.",
									) {
										t.Fatalf(
											"make %s did not print build guidance: %v\n%s",
											target,
											err,
											output,
										)
									}

									if strings.Contains(string(output), "lint-golangci") {
										t.Fatalf("make %s ran lint: %s", target, output)
									}

									if _, err := os.Stat(
										filepath.Join(consumer, "go.work"),
									); !os.IsNotExist(err) {
										t.Fatalf(
											"make %s created go.work or failed to inspect it: %v",
											target,
											err,
										)
									}
								},
							)
						}
					}
				},
			)
		}
	}
}
