package gomakecmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

// newConsumer builds a temp repo shaped like a real consumer: its own Makefile
// that includes the committed bootstrap.mk. It also pre-seeds
// .make/scripts/go-mk-bootstrap.sh with this checkout's own copy of the
// helper, so bootstrap.mk's own acquisition step (_go_mk_get_bootstrap)
// finds it already on disk and reuses it rather than fetching
// raw.githubusercontent.com/agoodkind/go-makefile/main/scripts/go-mk-bootstrap.sh:
// that URL reflects whatever is on the real main branch, not this
// worktree's uncommitted or unmerged changes to the script, so relying on
// it would make the test depend on push/merge state instead of being
// hermetic. This mirrors a real, common case too: a machine that has
// already run make once has the helper cached exactly this way.
func newConsumer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	repoRoot := gomk.TestRepositoryRoot(t)

	source := filepath.Join(repoRoot, "bootstrap.mk")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read bootstrap.mk: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "bootstrap.mk"), body, 0o644); err != nil {
		t.Fatalf("write bootstrap.mk: %v", err)
	}

	helperSource := filepath.Join(repoRoot, "scripts", "go-mk-bootstrap.sh")
	helperBody, err := os.ReadFile(helperSource)
	if err != nil {
		t.Fatalf("read scripts/go-mk-bootstrap.sh: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, ".gomk", "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir .gomk/scripts: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(dir, ".gomk", "scripts", "go-mk-bootstrap.sh"),
		helperBody,
		0o755,
	); err != nil {
		t.Fatalf("seed .gomk/scripts/go-mk-bootstrap.sh: %v", err)
	}

	gomk.SeedTestEngine(t, dir)

	makefile := "BINARY := probe\nCMD := ./cmd/probe\ninclude bootstrap.mk\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	return dir
}

// runMake parses the consumer Makefile without running any recipe, which is
// enough to exercise the whole parse-time fetch path. Variables in env are set
// in the process environment, which GNU Make auto-exports to $(shell ...).
// That is only one of the three ways a consumer can set a GO_MK_* variable,
// and it is the one that happens to work even when bootstrap.mk forgets to
// forward it, so use runMakeWithCommandLineVars for the other two.
func runMake(t *testing.T, dir string, env map[string]string) (string, int) {
	t.Helper()
	gomk.SeedTestEngine(t, dir)
	environment := map[string]string{"GO_MK_BIN": filepath.Join(dir, ".make", "go-mk")}

	for key, value := range env {
		environment[key] = value
	}

	command := exec.Command("make", "-n", "help")
	command.Dir = dir
	command.Env = gomk.TestTestProcessEnvironment(environment)
	var combined strings.Builder
	command.Stdout = &combined
	command.Stderr = &combined
	err := command.Run()
	code := 0
	var exitErr *exec.ExitError
	if err != nil {
		if !gomk.TestAsExitError(err, &exitErr) {
			t.Fatalf("run make: %v", err)
		}

		code = exitErr.ExitCode()
	}

	return combined.String(), code
}

// runMakeWithCommandLineVars passes its variables as `make VAR=value`
// arguments rather than through the environment. GNU Make sets the Make
// variable for a command-line assignment but does NOT export it, so anything
// bootstrap.mk fails to forward explicitly reaches the helper as unset. A
// consumer writing `VAR := value` in their own Makefile before the include
// hits the same path, so this covers both of the two origins that runMake
// cannot reach.
func runMakeWithCommandLineVars(t *testing.T, dir string, vars map[string]string) (string, int) {
	t.Helper()
	gomk.SeedTestEngine(t, dir)
	arguments := []string{"-n", "help"}

	for key, value := range vars {
		arguments = append(arguments, key+"="+value)
	}

	command := exec.Command("make", arguments...)
	command.Dir = dir
	command.Env = gomk.TestTestProcessEnvironment(map[string]string{
		"GO_MK_BIN": filepath.Join(dir, ".make", "go-mk"),
	})
	var combined strings.Builder
	command.Stdout = &combined
	command.Stderr = &combined
	err := command.Run()
	code := 0
	var exitErr *exec.ExitError
	if err != nil {
		if !gomk.TestAsExitError(err, &exitErr) {
			t.Fatalf("run make: %v", err)
		}

		code = exitErr.ExitCode()
	}

	return combined.String(), code
}

// devDirTree writes a complete set of required assets to a directory, so it
// can stand in for a developer's own go-makefile checkout. go.mk prints a
// marker the test can look for, which is how a caller tells "the dev tree was
// used" apart from "upstream was downloaded over it".
func devDirTree(t *testing.T, marker string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir dev scripts: %v", err)
	}

	for name, body := range helperFiles() {
		if name == "go.mk" {
			body = "help:\n\t@printf '" + marker + "\\n'\n"
		}

		if name == "scripts/go-mk-bootstrap.sh" {
			helperBody, err := os.ReadFile(
				filepath.Join(gomk.TestRepositoryRoot(t), "scripts", "go-mk-bootstrap.sh"),
			)
			if err != nil {
				t.Fatalf("read helper: %v", err)
			}

			body = string(helperBody)
		}

		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}

		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	return dir
}

// TestDevDirHonoredWhenSetOnTheMakeCommandLine covers the origin the rest of
// the suite cannot reach. bootstrap.mk decides what to do from GO_MK_DEV_DIR
// and then runs the helper, which owns every asset install; if the variable is
// not forwarded explicitly the two disagree. With an unreachable upstream the
// symptom is an error telling the user to set the variable they just set, and
// with a reachable one it is worse and silent: the helper downloads upstream
// over the developer's own checkout, so they build and lint against main while
// believing they are testing local edits.
func TestDevDirHonoredWhenSetOnTheMakeCommandLine(t *testing.T) {
	dir := newConsumer(t)
	devDir := devDirTree(t, "from-dev-dir")

	output, code := runMakeWithCommandLineVars(
		t,
		dir,
		map[string]string{
			"GO_MK_DEV_DIR":       devDir,
			"GO_MK_CODELOAD_BASE": unreachableCodeloadBase(t),
		},
	)
	if code != 0 {
		t.Fatalf(
			"parse exit = %d with GO_MK_DEV_DIR set on the command line, want 0: %s",
			code,
			output,
		)
	}

	if !strings.Contains(output, "from-dev-dir") {
		t.Fatalf(
			"parse output = %q, want the dev tree's go.mk (marker \"from-dev-dir\"); "+
				"the helper used upstream instead of the developer's checkout",
			output,
		)
	}
}

// TestProvisionedHonoredWhenSetOnTheMakeCommandLine is the same split for the
// flag that means "do not touch the network, the assets are already here".
// bootstrap.mk honors it while the helper, not seeing it, fetches anyway, so
// an air-gapped or pre-vendored build fails at parse time, which is the exact
// case the flag exists to serve.
func TestProvisionedHonoredWhenSetOnTheMakeCommandLine(t *testing.T) {
	dir := newConsumer(t)

	for name, body := range helperFiles() {
		// Leave the helper alone. newConsumer seeded .make with this
		// checkout's real script, and helperFiles carries a stub that exits 0
		// without doing anything. Writing that stub here would make the parse
		// succeed no matter what the flag does, so the test would pass against
		// the very bug it exists to catch.
		if name == "scripts/go-mk-bootstrap.sh" {
			continue
		}

		if name == "go.mk" {
			body = "help:\n\t@printf 'vendored\\n'\n"
		}

		writeBootstrapAsset(t, dir, name, body)
	}

	output, code := runMakeWithCommandLineVars(
		t,
		dir,
		map[string]string{
			"_GO_MK_PROVISIONED":  "1",
			"GO_MK_CODELOAD_BASE": unreachableCodeloadBase(t),
		},
	)
	if code != 0 {
		t.Fatalf(
			"parse exit = %d with _GO_MK_PROVISIONED=1 on the command line and a complete .make, "+
				"want 0 (the flag must prevent every network access): %s",
			code,
			output,
		)
	}
}

// consumerFiles is the served tree for a parse test. go.mk is a stub with a
// help target, so the parse succeeds without pulling the real engine.
//
// scripts/go-mk-bootstrap.sh, by contrast, must be the real script rather than
// a stub. The helper installs its own successor, so whatever the server serves
// under that name becomes the helper bootstrap.mk executes on the NEXT parse.
// Serving a stub therefore makes a consumer downgrade itself: the cold parse
// overwrites the seeded real helper with the stub, and the warm parse then runs
// a script that exits 0 without contacting anything, which reads as a passing
// parse that issued no requests.
func consumerFiles(t *testing.T) map[string]string {
	t.Helper()
	files := helperFiles()
	files["go.mk"] = "help:\n\t@printf 'stub help\\n'\n"

	for _, asset := range []string{"scripts/go-mk-bootstrap.sh", "scripts/go-mk-bin.sh"} {
		helperBody, err := os.ReadFile(filepath.Join(gomk.TestRepositoryRoot(t), asset))
		if err != nil {
			t.Fatalf("read %s: %v", asset, err)
		}

		files[asset] = string(helperBody)
	}

	return files
}

func TestOfflineParseDoesNotDestroyCachedAssets(t *testing.T) {
	server := newFetchServer(t, consumerFiles(t))
	dir := newConsumer(t)

	output, code := runMake(t, dir, map[string]string{"GO_MK_CODELOAD_BASE": server.CodeloadBase()})
	if code != 0 {
		t.Fatalf("warm parse exit = %d, want 0: %s", code, output)
	}

	before := readBootstrapAsset(t, dir, "go.mk")
	if before == "" {
		t.Fatal("go.mk absent after the first parse")
	}

	// Upstream disappears. The parse may fail, but it must not remove assets.
	_, _ = runMake(t, dir, map[string]string{"GO_MK_CODELOAD_BASE": "http://127.0.0.1:9"})

	if after := readBootstrapAsset(t, dir, "go.mk"); after != before {
		t.Fatalf(
			"go.mk = %q after an offline parse, want the cached body %q preserved",
			after,
			before,
		)
	}

	if readBootstrapAsset(t, dir, "golangci.yml") == "" {
		t.Fatal("golangci.yml was destroyed by an offline parse")
	}
}

// TestProvisionedRejectsAnEmptyHelper covers the provisioned guard, which used
// $(wildcard) and so accepted any path that exists. An empty helper satisfies
// that, and bash exits 0 on an empty script, so GO_MK_PROVISION came back "ok"
// and the parse continued with nothing provisioned. An interrupted earlier
// run, a full disk, or a hand-created placeholder all produce that file.
func TestProvisionedRejectsAnEmptyHelper(t *testing.T) {
	dir := newConsumer(t)
	helperPath := filepath.Join(dir, ".gomk", "scripts", "go-mk-bootstrap.sh")
	if err := os.WriteFile(helperPath, nil, 0o755); err != nil {
		t.Fatalf("truncate the cached helper: %v", err)
	}

	for name, body := range helperFiles() {
		if name == "scripts/go-mk-bootstrap.sh" {
			continue
		}

		if name == "go.mk" {
			// A working go.mk with the target the parse asks for. Without it
			// the parse dies on "No rule to make target help" whatever the
			// guard does, and this test passes for that reason instead.
			// Confirmed: with helperFiles' marker go.mk, the test passed
			// against the old $(wildcard) guard.
			body = "help:\n\t@printf 'vendored help\\n'\n"
		}

		writeAsset(t, dir, name, body)
	}

	output, code := runMake(
		t,
		dir,
		map[string]string{
			"_GO_MK_PROVISIONED":  "1",
			"GO_MK_CODELOAD_BASE": unreachableCodeloadBase(t),
		},
	)
	if code == 0 {
		t.Fatalf(
			"parse exit = 0 with an empty %s, want non-zero: an empty script exits 0, "+
				"so the parse would continue with no engine provisioned\noutput: %s",
			helperPath,
			output,
		)
	}

	if !strings.Contains(output, "non-empty") {
		t.Fatalf(
			"parse failed but not on the helper guard, so this test would pass for an "+
				"unrelated reason\noutput: %s",
			output,
		)
	}
}

// TestDevDirHelperAcquisitionReplacesRatherThanOverwrites covers bootstrap.mk's
// own dev-dir acquisition, which copied the dev copy over the cached helper in
// place. cp writes through the existing inode, so a concurrent parse executing
// that file can read the new content at its old offset, which is the hazard
// install_self exists to avoid on the staged path.
//
// Isolating it needs care. The parse also runs the helper, and the helper
// reinstalls its own successor from the dev dir through install_self, so the
// inode changes whatever bootstrap.mk did. Confirmed: an inode assertion after
// a successful parse passed against the in-place copy. A dev helper that exits
// non-zero stops the run before install_self, so the acquisition is the only
// thing that touched the file.
//
// Truncation is not the observable either: cp opens the source before it
// truncates the target, so an unreadable source leaves the target intact.
// Confirmed: that assertion also passed against the in-place copy.
func TestDevDirHelperAcquisitionReplacesRatherThanOverwrites(t *testing.T) {
	dir := newConsumer(t)
	helperPath := filepath.Join(dir, ".gomk", "scripts", "go-mk-bootstrap.sh")
	inodeBefore := inodeOf(t, helperPath)

	devDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(devDir, "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir dev scripts: %v", err)
	}

	const devBody = "#!/usr/bin/env bash\n# dev dir helper that refuses to provision\nexit 1\n"
	if err := os.WriteFile(
		filepath.Join(devDir, "scripts", "go-mk-bootstrap.sh"),
		[]byte(devBody),
		0o755,
	); err != nil {
		t.Fatalf("write dev helper: %v", err)
	}

	// The parse fails, which is the point: it stops after the acquisition and
	// before any install.
	runMake(
		t,
		dir,
		map[string]string{
			"GO_MK_DEV_DIR":       devDir,
			"GO_MK_CODELOAD_BASE": unreachableCodeloadBase(t),
		},
	)

	installed, err := os.ReadFile(helperPath)
	if err != nil {
		t.Fatalf("read the helper after acquisition: %v", err)
	}

	if string(installed) != devBody {
		t.Fatalf(
			"the dev helper was not installed (%q), so this test proves nothing about how it was installed",
			string(installed),
		)
	}

	if inodeAfter := inodeOf(t, helperPath); inodeAfter == inodeBefore {
		t.Fatalf(
			"helper inode unchanged (%d) after the dev-dir acquisition replaced its body; "+
				"the file was written through rather than replaced, so a concurrent parse executing "+
				"it can read new content at an old offset",
			inodeBefore,
		)
	}
}

// TestOldBootstrapPrimePreservesCachedAssetsOffline covers go.mk's own prime,
// the path a consumer whose committed bootstrap.mk predates the helper still
// takes. It used to delete every asset it owns before downloading their
// replacements, which is the delete-then-fetch shape this branch exists to
// remove: with the network down the consumer lost its cached helper scripts
// and could not build until the network returned.
func TestOldBootstrapPrimePreservesCachedAssetsOffline(t *testing.T) {
	dir := t.TempDir()
	realGoMk, err := os.ReadFile(filepath.Join(gomk.TestRepositoryRoot(t), "go.mk"))
	if err != nil {
		t.Fatalf("read go.mk: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, ".make", "scripts"), 0o755); err != nil {
		t.Fatalf("mkdir .make/scripts: %v", err)
	}

	// A warm tree carrying exactly the assets the prime owns.
	writeAsset(t, dir, "go.mk", string(realGoMk))

	cached := map[string]string{
		"scripts/go-mk-fetch-one.sh": "#!/usr/bin/env bash\n# cached fetch-one\nexit 0\n",
		"scripts/go-mk-bin.sh":       "#!/usr/bin/env bash\n# cached bin\nexit 0\n",
		"scripts/go-mk-sync.sh":      "#!/usr/bin/env bash\n# cached sync\nexit 0\n",
		"notices.txt":                "cached notices\n",
	}
	for name, body := range cached {
		writeAsset(t, dir, name, body)
	}

	// A pre-helper bootstrap.mk: it never sets GO_MK_PROVISION, which is the
	// condition that lets go.mk run its own prime.
	oldBootstrap := "GO_MK := .make/go.mk\nGO_MK_BOOTSTRAP_FETCHED := 1\n-include $(GO_MK)\n"
	if err := os.WriteFile(
		filepath.Join(dir, "bootstrap.mk"),
		[]byte(oldBootstrap),
		0o644,
	); err != nil {
		t.Fatalf("write old bootstrap.mk: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(dir, "Makefile"),
		[]byte("BINARY := probe\ninclude bootstrap.mk\n"),
		0o644,
	); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	runMake(t, dir, map[string]string{"GO_MK_CODELOAD_BASE": unreachableCodeloadBase(t)})

	for name, body := range cached {
		if got := readAsset(t, dir, name); got != body {
			t.Fatalf(
				"%s = %q after an offline parse, want the cached body %q preserved: "+
					"the prime deleted it before its replacement existed",
				name,
				got,
				body,
			)
		}
	}
}

func TestWarmParseIssuesOneRequestTotal(t *testing.T) {
	server := newFetchServer(t, consumerFiles(t))
	dir := newConsumer(t)

	if output, code := runMake(
		t,
		dir,
		map[string]string{"GO_MK_CODELOAD_BASE": server.CodeloadBase()},
	); code != 0 {
		t.Fatalf("cold parse exit = %d: %s", code, output)
	}

	coldRequests := len(server.Requests())

	if output, code := runMake(
		t,
		dir,
		map[string]string{"GO_MK_CODELOAD_BASE": server.CodeloadBase()},
	); code != 0 {
		t.Fatalf("warm parse exit = %d: %s", code, output)
	}

	warmRequests := server.Requests()[coldRequests:]
	if len(warmRequests) != 1 {
		t.Fatalf("warm parse issued %d requests, want exactly 1", len(warmRequests))
	}

	if warmRequests[0].Status != 304 {
		t.Fatalf("warm request status = %d, want 304", warmRequests[0].Status)
	}
}

// TestHelperAcquisitionBoundedWhenBootstrapURLStalls covers
// _go_mk_get_bootstrap's own curl call, the one fetch that is
// consumer-committed rather than fetched, and therefore the one place a
// later hardening change cannot reach every consumer without another PR.
// It stalls the server GO_MK_BOOTSTRAP_BASE_URL points at (mirroring
// GO_MK_CODELOAD_BASE's role for the helper's own fetches) and asserts the
// acquisition gives up within a bounded wall-clock time, not merely that
// it eventually fails: an exit-code-only assertion would have passed at
// 134 seconds, which is how this exact class of bug (curl retrying a
// speed-limit or max-time abort as a transient error, uncapped) hid the
// first time in provision(). Unlike newConsumer, this deliberately does
// not seed .make/scripts/go-mk-bootstrap.sh, since the acquisition path
// under test only runs when no cached helper is already on disk.
func TestHelperAcquisitionBoundedWhenBootstrapURLStalls(t *testing.T) {
	t.Parallel()

	server := newFetchServer(t, helperFiles())
	server.StallUntilCanceled()
	dir := t.TempDir()

	source := filepath.Join(gomk.TestRepositoryRoot(t), "bootstrap.mk")
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read bootstrap.mk: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "bootstrap.mk"), body, 0o644); err != nil {
		t.Fatalf("write bootstrap.mk: %v", err)
	}

	makefile := "BINARY := probe\nCMD := ./cmd/probe\ninclude bootstrap.mk\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatalf("write Makefile: %v", err)
	}

	start := time.Now()
	output, code := runMake(
		t,
		dir,
		map[string]string{
			"GO_MK_BOOTSTRAP_BASE_URL": server.CodeloadBase(),
		},
	)
	elapsed := time.Since(start)
	t.Logf("helper acquisition took %s against a stalled bootstrap URL", elapsed)

	if code == 0 {
		t.Fatalf("parse exit = 0, want non-zero against a stalled bootstrap URL: %s", output)
	}

	// Measured worst case is ~34s (3 attempts x ~10s speed-limit abort + 2
	// retry delays x 2s) under --retry-max-time 30. 45s gives margin for
	// CI/host jitter while still proving the stalled fetch is bounded.
	const wallClockCeiling = 45 * time.Second
	if elapsed > wallClockCeiling {
		t.Fatalf(
			"helper acquisition took %s against a stalled bootstrap URL, want under %s (a retried stall is not bounded)",
			elapsed,
			wallClockCeiling,
		)
	}
}

func TestDeadCacheVariablesAreGone(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(gomk.TestRepositoryRoot(t), "go.mk"))
	if err != nil {
		t.Fatalf("read go.mk: %v", err)
	}

	for _, name := range []string{"GO_MK_URL", "GO_MK_CACHE_DIR", "GO_MK_CACHE "} {
		if strings.Contains(string(body), name) {
			t.Fatalf("go.mk still defines the unused variable %s", strings.TrimSpace(name))
		}
	}
}

func TestMoratoriumWordingIsGone(t *testing.T) {
	root := gomk.TestRepositoryRoot(t)

	for _, relative := range []string{
		"bootstrap.mk",
		"internal/gomakecmd/scaffold_assets/bootstrap.mk",
		"scripts/go-mk-fetch-one.sh",
	} {
		body, err := os.ReadFile(filepath.Join(root, relative))
		if err != nil {
			t.Fatalf("read %s: %v", relative, err)
		}

		if strings.Contains(strings.ToLower(string(body)), "moratorium") {
			t.Fatalf("%s still references the moratorium", relative)
		}
	}
}

// TestBootstrapCompatibleWithSystemBash verifies that bootstrap.mk and
// scripts/go-mk-bootstrap.sh parse and run under /bin/bash (Bash 3.2 on macOS).
func TestBootstrapCompatibleWithSystemBash(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("/bin/bash not available")
	}

	repoRoot := gomk.TestRepositoryRoot(t)
	helperPath := filepath.Join(repoRoot, "scripts", "go-mk-bootstrap.sh")
	syntaxCmd := exec.Command("/bin/bash", "-n", helperPath)
	if out, err := syntaxCmd.CombinedOutput(); err != nil {
		t.Fatalf("/bin/bash -n %s failed: %v\n%s", helperPath, err, string(out))
	}

	dir := newConsumer(t)
	output, code := runMakeWithCommandLineVars(
		t,
		dir,
		map[string]string{
			"SHELL":               "/bin/bash",
			"GO_MK_DEV_DIR":       repoRoot,
			"_GO_MK_PROVISIONED":  "0",
		},
	)
	if code != 0 {
		t.Fatalf("make SHELL=/bin/bash exited %d:\n%s", code, output)
	}
}

// TestGoMkSkipsItsOwnPrimeWhenHelperProvisioned covers the actual behavior
// this task's interface promises: go.mk skips its own prime when
// GO_MK_PROVISION shows the helper already provisioned this run. This is
// the one property TestOldBootstrapStillParsesWithNewGoMk does not
// actually exercise, since that test's own inline old-bootstrap snippet
// extracts the whole served tarball into .make/ itself, so every asset
// go.mk might need is already present regardless of whether go.mk's own
// prime also runs; it cannot tell "prime ran redundantly" apart from
// "prime correctly stayed out of the way."
//
// This test uses the real (new) bootstrap.mk via newConsumer, which sets
// GO_MK_PROVISION after the helper succeeds, paired with the real go.mk
// (not consumerFiles' stub) so go.mk's own prime-guard logic actually
// runs. go.mk's _go_mk_prime fetches straight from the real
// codeload.github.com, not the local GO_MK_CODELOAD_BASE test server, so
// if it ran a second time it would overwrite the served stub
// scripts/go-mk-fetch-one.sh (a few bytes, served only by the local
// fetchServer) with the real script's actual content pulled from the real
// internet, which this asserts against.
func TestGoMkSkipsItsOwnPrimeWhenHelperProvisioned(t *testing.T) {
	files := consumerFiles(t)
	realGoMk, err := os.ReadFile(filepath.Join(gomk.TestRepositoryRoot(t), "go.mk"))
	if err != nil {
		t.Fatalf("read go.mk: %v", err)
	}

	files["go.mk"] = string(realGoMk)
	server := newFetchServer(t, files)
	dir := newConsumer(t)

	output, code := runMake(t, dir, map[string]string{"GO_MK_CODELOAD_BASE": server.CodeloadBase()})
	if code != 0 {
		t.Fatalf("parse exit = %d, want 0: %s", code, output)
	}

	const stub = "#!/usr/bin/env bash\nexit 0\n"
	if got := readBootstrapAsset(t, dir, "scripts/go-mk-fetch-one.sh"); got != stub {
		t.Fatalf(
			"scripts/go-mk-fetch-one.sh = %q, want the helper-provisioned stub %q preserved (go.mk's own prime must not run a second time)",
			got,
			stub,
		)
	}

	// Content alone cannot detect the prime running, because the prime fetches
	// from the same redirected server and reinstalls a byte-identical stub, so
	// the assertion above passes either way. The request count is what
	// distinguishes them: the helper's own provision is one request, and a
	// prime that also runs adds a second.
	if requests := server.Requests(); len(requests) != 1 {
		t.Fatalf(
			"server saw %d requests, want exactly 1: go.mk's prime ran in addition to the "+
				"helper's provision, which is what GO_MK_PROVISION is supposed to prevent",
			len(requests),
		)
	}
}

func writeBootstrapAsset(t *testing.T, dir string, relative string, body string) {
	t.Helper()
	path := filepath.Join(dir, ".gomk", relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}

	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readBootstrapAsset(t *testing.T, dir string, relative string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, ".gomk", relative))
	if err != nil {
		return ""
	}

	return string(body)
}
