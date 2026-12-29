package gomakecmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestBuildWorkflowConfiguresDarwinCcache(t *testing.T) {
	workflow := readBuildWorkflow(t)

	restore := buildWorkflowStep(t, workflow, "Restore darwin ccache")
	requireWorkflowContains(t, restore, "id: darwin-ccache-restore")
	requireWorkflowContains(t, restore, "uses: actions/cache/restore@v6")
	requireWorkflowContains(t, restore, "path: ~/.ccache")
	requireWorkflowContains(t, restore, darwinCcacheWorkflowKey())
	requireWorkflowContains(
		t,
		restore,
		"ccache-${{ runner.os }}-${{ runner.arch }}-${{ github.repository_id }}-release-${{ matrix.goos }}-${{ matrix.goarch }}-${{ matrix.container }}-${{ matrix.cc }}-",
	)

	configure := buildWorkflowStep(t, workflow, "Configure darwin cross compilers")
	requireWorkflowContains(t, configure, `echo "CCACHE_DIR=${HOME}/.ccache"`)
	requireWorkflowContains(t, configure, `echo "CCACHE_BASEDIR=${GITHUB_WORKSPACE}"`)
	requireWorkflowContains(t, configure, `echo "CCACHE_COMPILERCHECK=content"`)
	requireWorkflowContains(t, configure, `echo "CCACHE_NOHASHDIR=true"`)
	requireWorkflowContains(t, configure, `mkdir -p "${HOME}/.ccache"`)
	// ccache interposes through masquerade symlinks so GO_MK_CC stays a single
	// word; consumer dep recipes may invoke "$CC" as one word and a two-word
	// value fails there with exit 127.
	requireWorkflowContains(
		t,
		configure,
		`ln -sf "${ccache_bin}" "${wrapper_dir}/${{ matrix.cc }}"`,
	)
	requireWorkflowContains(
		t,
		configure,
		`ln -sf "${ccache_bin}" "${wrapper_dir}/${{ matrix.cxx }}"`,
	)
	requireWorkflowContains(t, configure, `echo "${wrapper_dir}" >> "${GITHUB_PATH}"`)
	requireWorkflowContains(t, configure, `echo "GO_MK_CC=${{ matrix.cc }}"`)
	requireWorkflowContains(t, configure, `echo "GO_MK_CXX=${{ matrix.cxx }}"`)
	requireWorkflowContains(t, configure, "ccache --zero-stats")

	show := buildWorkflowStep(t, workflow, "Show ccache stats")
	requireWorkflowContains(t, show, "if: inputs.cgo")

	save := buildWorkflowStep(t, workflow, "Save darwin ccache")
	requireWorkflowContains(
		t,
		save,
		"if: matrix.cc != '' && inputs.cgo && steps.darwin-ccache-restore.outputs.cache-hit != 'true'",
	)
	requireWorkflowContains(t, save, "uses: actions/cache/save@v6")
	requireWorkflowContains(t, save, "path: ~/.ccache")

	requireWorkflowOrder(
		t,
		workflow,
		"      - name: Configure darwin cross compilers",
		"      - name: Build go-mk cache manifest",
	)
	// Match the "Compile" step exactly with a trailing newline, so the assertion
	// does not accidentally anchor on another step name.
	requireWorkflowOrder(t, workflow, "      - name: Compile\n", "      - name: Save darwin ccache")
}

// TestBuildWorkflowCcacheKeysAreReusable proves no compiler-cache key carries a
// value unique to one run. Such a key can never be hit, so the save guarded on a
// miss runs every time and each run leaves an entry nothing will read again. A
// repository shares one cache budget, and eviction removes whatever was touched
// least recently rather than whatever is useless, so those write-once entries
// push out the caches other jobs restore.
func TestBuildWorkflowCcacheKeysAreReusable(t *testing.T) {
	workflow := readBuildWorkflow(t)

	for _, runScoped := range []string{
		"github.run_id",
		"github.run_attempt",
		"github.run_number",
		"github.sha",
	} {
		for _, line := range strings.Split(workflow, "\n") {
			trimmed := strings.TrimSpace(line)
			if !strings.HasPrefix(trimmed, "key: ccache-") &&
				!strings.HasPrefix(trimmed, "ccache-") {
				continue
			}

			if strings.Contains(trimmed, runScoped) {
				t.Errorf(
					"compiler-cache key carries %s, so it can never be hit:\n%s",
					runScoped,
					trimmed,
				)
			}
		}
	}
}

// TestBuildWorkflowCcacheKeysTrackSubmodulePins proves every compiler-cache key
// carries the submodule fingerprint. A submodule holding C or C++ code is pinned
// by a commit recorded in the index, so bumping it changes what compiles while
// every tracked file stays byte-identical. Without the fingerprint the key still
// matches, the save is skipped, and the cache keeps objects for sources that no
// longer exist.
func TestBuildWorkflowCcacheKeysTrackSubmodulePins(t *testing.T) {
	workflow := readBuildWorkflow(t)

	fingerprint := buildWorkflowStep(t, workflow, "Fingerprint submodule pins")
	requireWorkflowContains(t, fingerprint, "id: submodule-pins")
	requireWorkflowContains(t, fingerprint, "git submodule status --recursive")

	keyCount := 0

	for _, line := range strings.Split(workflow, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "key: ccache-") {
			continue
		}

		keyCount++
		if !strings.Contains(trimmed, "steps.submodule-pins.outputs.digest") {
			t.Errorf("compiler-cache key does not track submodule pins:\n%s", trimmed)
		}
	}

	if keyCount == 0 {
		t.Fatal("workflow declares no compiler-cache key")
	}
}

// TestCIWorkflowCompilesWithCallerCgo proves the CI compile matrix builds with
// the caller's cgo input, that the input's default matches the release
// workflow's, and that scaffold's record of that default matches the workflow.
// The compile stage runs the cgo-stub check only when cgo is off, so a caller
// that sets cgo in neither workflow must compile in CI the way its release does.
// Scaffold writes an explicit cgo only when a caller's inherited default differs
// from its release, so a default that drifted from ciCgoInputDefault would leave
// callers compiling with a cgo setting their release does not use.
func TestCIWorkflowCompilesWithCallerCgo(t *testing.T) {
	ciWorkflow := readReusableWorkflow(t, "_ci.yml")
	releaseWorkflow := readReusableWorkflow(t, "_release.yml")

	ciDefault := workflowInputDefault(t, ciWorkflow, "cgo")
	if releaseDefault := workflowInputDefault(
		t,
		releaseWorkflow,
		"cgo",
	); ciDefault != releaseDefault {
		t.Fatalf(
			"_ci.yml cgo default = %q, _release.yml cgo default = %q, want equal",
			ciDefault,
			releaseDefault,
		)
	}

	if ciDefault != gomk.CICgoInputDefault {
		t.Fatalf(
			"_ci.yml cgo default = %q, scaffold ciCgoInputDefault = %q, want equal",
			ciDefault,
			gomk.CICgoInputDefault,
		)
	}

	requireWorkflowContains(
		t,
		workflowJob(t, ciWorkflow, "compile"),
		"      cgo: ${{ inputs.cgo }}\n",
	)
	requireWorkflowContains(
		t,
		workflowJob(t, releaseWorkflow, "compile"),
		"      cgo: ${{ inputs.cgo }}\n",
	)
}

func TestReleaseLibraryWorkflowAndCIDetectAreDeclarative(t *testing.T) {
	libraryWorkflow := readReusableWorkflow(t, "_release_library.yml")
	requireWorkflowContains(t, libraryWorkflow, "name: Release library\n")
	requireWorkflowContains(
		t,
		libraryWorkflow,
		"concurrency:\n  group: release\n  cancel-in-progress: false\n",
	)
	publishJob := workflowJob(t, libraryWorkflow, "publish")
	requireWorkflowContains(t, publishJob, "    permissions:\n      contents: write\n")
	requireWorkflowContains(t, publishJob, "      tag: ${{ steps.publish.outputs.tag }}\n")
	requireWorkflowContains(t, publishJob, "        run: make release\n")
	if workflowInputDefault(t, libraryWorkflow, "tag_format") != `"semver"` {
		t.Fatalf(
			"_release_library.yml tag_format default = %q, want %q",
			workflowInputDefault(t, libraryWorkflow, "tag_format"),
			`"semver"`,
		)
	}

	forbiddenSnippets := []string{
		"id-token:",
		"attestations:",
		"\n    if:",
		"\n      - if:",
		"\n        if:",
	}
	for _, forbidden := range forbiddenSnippets {
		if strings.Contains(libraryWorkflow, forbidden) {
			t.Fatalf("_release_library.yml unexpectedly contains %q", forbidden)
		}
	}

	ciWorkflow := readReusableWorkflow(t, "_ci.yml")
	detectStep := buildWorkflowStep(t, ciWorkflow, "Detect release configuration")
	requireWorkflowContains(t, detectStep, "run: make go-mk-ci-release-detect")
}

func TestReusableWorkflowsInstallBootstrapHelperBeforeMake(t *testing.T) {
	cases := []struct {
		workflow string
		job      string
		firstCmd string
	}{
		{workflow: "_ci.yml", job: "prepare", firstCmd: "run: make go-mk-ci-job-layout"},
		{workflow: "_ci.yml", job: "build", firstCmd: "run: make go-mk-cache-manifest"},
		{workflow: "_ci.yml", job: "quality", firstCmd: "run: make go-mk-cache-manifest"},
		{workflow: "_build.yml", job: "compile", firstCmd: "run: make go-mk-cache-manifest"},
		{workflow: "_package.yml", job: "package", firstCmd: "run: make release-package"},
		{workflow: "_tag.yml", job: "tag", firstCmd: "run: make release-tag"},
		{workflow: "_publish.yml", job: "publish", firstCmd: "run: make release-publish"},
		{workflow: "_publish.yml", job: "verify", firstCmd: "run: make release-verify"},
		{workflow: "_release_library.yml", job: "publish", firstCmd: "run: make release"},
		{workflow: "_release_modules.yml", job: "tag", firstCmd: "run: make release-tag"},
		{workflow: "_release_modules.yml", job: "publish", firstCmd: "run: make release-publish"},
		{workflow: "_release_modules.yml", job: "verify", firstCmd: "make --no-print-directory"},
		{workflow: "_mutation.yml", job: "mutation", firstCmd: "run: make mutation"},
	}

	const bootstrapAction = "uses: agoodkind/go-makefile/.github/actions/bootstrap@main"
	for _, testCase := range cases {
		body := workflowJob(t, readReusableWorkflow(t, testCase.workflow), testCase.job)
		requireWorkflowOrder(t, body, bootstrapAction, testCase.firstCmd)
	}
}

func readBuildWorkflow(t *testing.T) string {
	t.Helper()

	return readReusableWorkflow(t, "_build.yml")
}

func readReusableWorkflow(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(gomk.TestRepositoryRoot(t), ".github", "workflows", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return string(data)
}

// workflowInputDefault returns the default of one workflow_call input, read from
// that input's own block so a same-named key under jobs never matches.
func workflowInputDefault(t *testing.T, workflow string, name string) string {
	t.Helper()
	inputsStart := strings.Index(workflow, "\n    inputs:\n")
	if inputsStart < 0 {
		t.Fatal("workflow declares no workflow_call inputs")
	}

	marker := "\n      " + name + ":\n"
	start := strings.Index(workflow[inputsStart:], marker)
	if start < 0 {
		t.Fatalf("workflow missing input %q", name)
	}

	for _, line := range strings.Split(workflow[inputsStart+start+len(marker):], "\n") {
		if strings.TrimSpace(line) != "" && gomk.LeadingSpaceCount(line) <= 6 {
			break
		}

		if value, found := strings.CutPrefix(strings.TrimSpace(line), "default:"); found {
			return strings.TrimSpace(value)
		}
	}

	t.Fatalf("workflow input %q has no default", name)

	return ""
}

// workflowJob returns the body of one top-level job, ending at the next job key.
func workflowJob(t *testing.T, workflow string, name string) string {
	t.Helper()
	marker := "\n  " + name + ":\n"
	start := strings.Index(workflow, marker)
	if start < 0 {
		t.Fatalf("workflow missing job %q", name)
	}

	var body strings.Builder

	for _, line := range strings.Split(workflow[start+len(marker):], "\n") {
		if strings.TrimSpace(line) != "" && gomk.LeadingSpaceCount(line) <= 2 {
			break
		}

		body.WriteString(line + "\n")
	}

	return body.String()
}

func buildWorkflowStep(t *testing.T, workflow string, name string) string {
	t.Helper()
	marker := "      - name: " + name
	start := strings.Index(workflow, marker)
	if start < 0 {
		t.Fatalf("workflow missing step %q", name)
	}

	remainder := workflow[start+len(marker):]
	next := strings.Index(remainder, "\n      - ")
	if next < 0 {
		return workflow[start:]
	}

	return workflow[start : start+len(marker)+next]
}

func requireWorkflowContains(t *testing.T, text string, snippet string) {
	t.Helper()
	if !strings.Contains(text, snippet) {
		t.Fatalf("workflow snippet missing:\n%s\n\nin:\n%s", snippet, text)
	}
}

func requireWorkflowOrder(t *testing.T, workflow string, before string, after string) {
	t.Helper()
	beforeIndex := strings.Index(workflow, before)
	if beforeIndex < 0 {
		t.Fatalf("workflow missing %q", before)
	}

	afterIndex := strings.Index(workflow, after)
	if afterIndex < 0 {
		t.Fatalf("workflow missing %q", after)
	}

	if beforeIndex >= afterIndex {
		t.Fatalf("workflow has %q after %q", before, after)
	}
}

func darwinCcacheWorkflowKey() string {
	return "ccache-${{ runner.os }}-${{ runner.arch }}-${{ github.repository_id }}-release-${{ matrix.goos }}-${{ matrix.goarch }}-${{ matrix.container }}-${{ matrix.cc }}-${{ hashFiles(format('{0}/go.mod', inputs.working_directory), format('{0}/go.sum', inputs.working_directory), format('{0}/go.work', inputs.working_directory), format('{0}/go.work.sum', inputs.working_directory)) }}-${{ steps.submodule-pins.outputs.digest }}"
}
