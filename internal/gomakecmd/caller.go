package gomakecmd

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// reconcileCIWorkflow owns the consumer's CI caller so the CI-permissions drift
// cannot recur. When no ci.yml exists it scaffolds the canonical caller. When a
// ci.yml calls the reusable CI workflow it repairs the caller
// job's permissions block in place (adding id-token and attestations write for
// the reusable release-build path) and adds secrets: inherit so the signing
// secrets reach that build, while preserving the uses line, with inputs,
// comments, and formatting. Each caller job takes the cgo value of
// the release caller job that shares its working_directory, so CI compiles with
// the cgo setting the release uses. A ci.yml that does not reference the
// reusable workflow is left untouched, matching the custom-workflow rule for
// release.yml.
const (
	scaffoldLayoutBinary    = "binary"
	workflowPermissionWrite = "write"
	workflowIndentStep      = 2
)

func reconcileCIWorkflow(stdout io.Writer) error {
	slog.Info("scaffold reconcile ci workflow")
	releaseCgo, releaseErr := releaseCgoByWorkingDirectory()
	if releaseErr != nil {
		return releaseErr
	}

	if !fileExists(ciWorkflowPath) {
		contents, err := scaffoldAssetFS.ReadFile(ciWorkflowAssetPath)
		if err != nil {
			return recordOperationError("read embedded CI workflow", err)
		}

		rendered, _ := syncCallerCgo(string(contents), releaseCgo)
		if err := writeCallerWorkflow(ciWorkflowPath, []byte(rendered)); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created .github/workflows/ci.yml")

		return nil
	}

	existing, err := readCallerWorkflow(ciWorkflowPath)
	if err != nil {
		return err
	}

	if !strings.Contains(string(existing), ciReusableWorkflowRef) {
		fmt.Fprintln(
			stdout,
			"skipping .github/workflows/ci.yml (exists; leaving consumer workflow unchanged)",
		)

		return nil
	}

	repaired, permsChanged := repairCallerPermissions(
		string(existing),
		ciReusableWorkflowRef,
		ciCallerPermissions,
	)
	repaired, secretsChanged := ensureSecretsInherit(repaired, ciReusableWorkflowRef)
	repaired, cgoChanged := syncCallerCgo(repaired, releaseCgo)
	if !permsChanged && !secretsChanged && !cgoChanged {
		fmt.Fprintln(stdout, "skipping .github/workflows/ci.yml (already current)")

		return nil
	}

	if err := writeCallerWorkflow(ciWorkflowPath, []byte(repaired)); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated .github/workflows/ci.yml")

	return nil
}

// workflowPermission is a single permissions-block entry (a scope key and its
// grant), used to insert or repair a reusable-workflow caller's permissions.
type workflowPermission struct {
	key   string
	value string
}

// requiredReleasePermissions are the permission keys the reusable release
// workflow's attestation steps need. Consumers that granted only contents:write
// failed at startup because the id-token and attestations grants were missing,
// so scaffold repairs the release caller to grant all three.
var requiredReleasePermissions = []workflowPermission{
	{"contents", workflowPermissionWrite},
	{"id-token", workflowPermissionWrite},
	{"attestations", workflowPermissionWrite},
}

// ciCallerPermissions are the permission keys the reusable CI workflow's
// release-build path needs from its caller: repo read for checkout, an OIDC
// token, and attestation write. A CI caller is purely the reusable-CI job, so
// contents:read is the correct least-privilege grant, and repairing to these
// exact values also ensures contents is present (a permissions block that omits
// it would otherwise leave contents at none and break checkout).
var ciCallerPermissions = []workflowPermission{
	{"contents", "read"},
	{"id-token", workflowPermissionWrite},
	{"attestations", workflowPermissionWrite},
}

// reconcileReleaseWorkflow owns the consumer's release caller so the
// release-permissions drift cannot recur. When no release.yml exists it
// scaffolds the canonical caller for every repo. When releaseBinary is known,
// it also writes the binary input used by post-publish release verification.
// When a release.yml already calls the go-makefile reusable release workflow it
// repairs the release job's permissions block in place, adding any missing
// required key while preserving the uses line, the with inputs, secrets:
// inherit, comments, and formatting. A release.yml that does not reference the
// reusable workflow is left untouched, matching the custom-workflow rule for
// ci.yml.
func reconcileReleaseWorkflow(releaseBinary string, stdout io.Writer) error {
	slog.Info("scaffold reconcile release workflow")
	if !fileExists(releaseWorkflowPath) {
		contents, err := scaffoldAssetFS.ReadFile(releaseWorkflowAssetPath)
		if err != nil {
			return recordOperationError("read embedded release workflow", err)
		}

		rendered, _ := repairReleaseBinaryInput(string(contents), releaseBinary)
		if err := writeCallerWorkflow(releaseWorkflowPath, []byte(rendered)); err != nil {
			return err
		}

		fmt.Fprintln(stdout, "created .github/workflows/release.yml")

		return nil
	}

	existing, err := readCallerWorkflow(releaseWorkflowPath)
	if err != nil {
		return err
	}

	if !strings.Contains(string(existing), releaseReusableWorkflowRef) {
		fmt.Fprintln(
			stdout,
			"skipping .github/workflows/release.yml (exists; leaving consumer workflow unchanged)",
		)

		return nil
	}

	repaired, permissionsChanged := repairReleasePermissions(string(existing))
	repaired, binaryChanged := repairReleaseBinaryInput(repaired, releaseBinary)
	if !permissionsChanged && !binaryChanged {
		fmt.Fprintln(stdout, "skipping .github/workflows/release.yml (already current)")

		return nil
	}

	if err := writeCallerWorkflow(releaseWorkflowPath, []byte(repaired)); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "updated .github/workflows/release.yml")

	return nil
}

// repairReleasePermissions repairs the release caller's permissions block using
// the release workflow's required grant.
func repairReleasePermissions(content string) (string, bool) {
	return repairCallerPermissions(content, releaseReusableWorkflowRef, requiredReleasePermissions)
}

func repairReleaseBinaryInput(content string, releaseBinary string) (string, bool) {
	releaseBinary = strings.TrimSpace(releaseBinary)
	if releaseBinary == "" {
		return content, false
	}

	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, releaseReusableWorkflowRef)
	changed := false

	for _, indice := range slices.Backward(indices) {
		var did bool
		lines, did = upsertJobWithEntryAt(lines, indice, "binary", releaseBinary)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

// releaseCgoByWorkingDirectory reads the release caller and maps each reusable
// release job's working_directory to the cgo value it passes. A job that omits
// cgo maps to false, the reusable release workflow's default. A directory is
// left out when a job's cgo is not a literal true or false, when its with block
// cannot be read line by line, or when two jobs for it disagree, since scaffold
// cannot tell which value CI should carry. A missing release.yml yields an
// empty
// map.
func releaseCgoByWorkingDirectory() (map[string]string, error) {
	releaseCgo := map[string]string{}
	if !fileExists(releaseWorkflowPath) {
		return releaseCgo, nil
	}

	contents, err := readCallerWorkflow(releaseWorkflowPath)
	if err != nil {
		return nil, recordOperationError("read the release workflow", err)
	}

	lines := strings.Split(strings.ReplaceAll(string(contents), "\r\n", "\n"), "\n")
	unresolved := map[string]bool{}

	for _, usesIndex := range allUsesLineIndices(lines, releaseReusableWorkflowRef) {
		entries, ok := jobWithEntries(lines, usesIndex)
		if !ok {
			continue
		}

		workingDirectory := path.Clean(entries[workingDirectoryInputKey])
		cgoValue, present := entries[cgoInputKey]
		if !present {
			cgoValue = envFalseValue
		}

		if cgoValue != envTrueValue && cgoValue != envFalseValue {
			unresolved[workingDirectory] = true

			continue
		}

		if recorded, seen := releaseCgo[workingDirectory]; seen && recorded != cgoValue {
			unresolved[workingDirectory] = true
		}

		releaseCgo[workingDirectory] = cgoValue
	}

	for workingDirectory := range unresolved {
		delete(releaseCgo, workingDirectory)
	}

	return releaseCgo, nil
}

// ciCgoInputDefault is the default of the reusable CI workflow's cgo input. A
// caller job that omits cgo compiles with this value.
const ciCgoInputDefault = envFalseValue

// syncCallerCgo sets the cgo input of every reusable CI caller job to the value
// releaseCgo records for the job's working_directory, so CI compiles with the
// release's cgo setting. A job with no matching release job is left alone. A
// job that omits cgo inherits ciCgoInputDefault, so it is only rewritten when
// the release passes the other value. The second return value reports whether
// any line changed.
func syncCallerCgo(content string, releaseCgo map[string]string) (string, bool) {
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, ciReusableWorkflowRef)
	changed := false

	for _, usesIndex := range slices.Backward(indices) {
		entries, ok := jobWithEntries(lines, usesIndex)
		if !ok {
			continue
		}

		releaseValue, matched := releaseCgo[path.Clean(entries[workingDirectoryInputKey])]
		if !matched {
			continue
		}

		effectiveValue, present := entries[cgoInputKey]
		if !present {
			effectiveValue = ciCgoInputDefault
		}

		if effectiveValue == releaseValue {
			continue
		}

		var did bool
		lines, did = upsertJobWithEntryAt(lines, usesIndex, cgoInputKey, releaseValue)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

// jobWithEntries returns the scalar entries of the with block of the job whose
// uses line sits at usesIndex, with inline comments and surrounding quotes
// removed. A job with no with key returns an empty map. The second return value
// is false when the job header cannot be found or the with key is not the block
// form, since neither shape can be read line by line.
func jobWithEntries(lines []string, usesIndex int) (map[string]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return nil, false
	}

	jobEnd := jobBodyEndIndex(lines, usesIndex, leadingSpaceCount(lines[jobHeaderIndex]))
	entries := map[string]string{}
	withIndex := jobChildKeyLineIndex(lines, jobHeaderIndex+1, jobEnd, usesIndent, "with")
	if withIndex < 0 {
		return entries, true
	}

	if !isBlockFormKey(lines[withIndex]) {
		return nil, false
	}

	childIndent := -1

	for index := withIndex + 1; index < jobEnd; index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		indent := leadingSpaceCount(lines[index])
		if indent <= usesIndent {
			break
		}

		if childIndent < 0 {
			childIndent = indent
		}

		if indent != childIndent {
			continue
		}

		key, value, found := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if !found {
			continue
		}

		entries[strings.TrimSpace(key)] = workflowScalarValue(value)
	}

	return entries, true
}

// workflowScalarValue strips an inline comment and one layer of quotes from a
// workflow scalar, so `"true"`, `true`, and `true # note` all read as true.
func workflowScalarValue(value string) string {
	value = strings.TrimSpace(value)
	if commentIndex := strings.Index(value, " #"); commentIndex >= 0 {
		value = strings.TrimSpace(value[:commentIndex])
	}

	return strings.Trim(value, `"'`)
}

// upsertJobWithEntryAt sets an input on the job at usesIndex. It creates a
// with block when the job omits one and preserves inline YAML.
func upsertJobWithEntryAt(
	lines []string,
	usesIndex int,
	key string,
	value string,
) ([]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return lines, false
	}

	jobIndent := leadingSpaceCount(lines[jobHeaderIndex])
	jobEnd := jobBodyEndIndex(lines, usesIndex, jobIndent)
	withIndex := jobChildKeyLineIndex(lines, jobHeaderIndex+1, jobEnd, usesIndent, "with")
	if withIndex >= 0 {
		if !isBlockFormKey(lines[withIndex]) {
			return lines, false
		}

		return insertOrUpdateBlockEntryLines(lines, withIndex, jobEnd, usesIndent, key, value)
	}

	insertAt := usesIndex + 1
	permissionsIndex := jobChildKeyLineIndex(
		lines,
		jobHeaderIndex+1,
		jobEnd,
		usesIndent,
		"permissions",
	)
	if permissionsIndex >= 0 && isBlockFormPermissions(lines[permissionsIndex]) {
		insertAt = blockEndIndex(lines, permissionsIndex, jobEnd, usesIndent)
	}

	indentStep := usesIndent - jobIndent
	childIndent := usesIndent + indentStep
	block := []string{
		strings.Repeat(" ", usesIndent) + "with:",
		strings.Repeat(" ", childIndent) + key + ": " + value,
	}
	updated := make([]string, 0, len(lines)+len(block))
	updated = append(updated, lines[:insertAt]...)
	updated = append(updated, block...)
	updated = append(updated, lines[insertAt:]...)

	return updated, true
}

// repairCallerPermissions updates matching reusable workflow jobs.
// It inserts missing permission blocks and fixes individual block grants.
// Scalar and inline-map permissions retain their original values. The
// boolean result reports whether the caller changed.
func repairCallerPermissions(
	content string,
	usesRef string,
	permissions []workflowPermission,
) (string, bool) {
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, usesRef)
	changed := false

	for _, indice := range slices.Backward(indices) {
		var did bool
		lines, did = repairCallerPermissionsAt(lines, indice, permissions)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

func repairCallerPermissionsAt(
	lines []string,
	usesIndex int,
	permissions []workflowPermission,
) ([]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return lines, false
	}

	jobIndent := leadingSpaceCount(lines[jobHeaderIndex])
	jobEnd := jobBodyEndIndex(lines, usesIndex, jobIndent)
	permissionsIndex := permissionsLineIndex(lines, jobHeaderIndex+1, jobEnd, usesIndent)
	if permissionsIndex < 0 {
		return insertPermissionsBlockLines(
			lines,
			usesIndex,
			usesIndent,
			usesIndent-jobIndent,
			permissions,
		), true
	}

	if !isBlockFormPermissions(lines[permissionsIndex]) {
		return lines, false
	}

	return insertMissingPermissionsLines(lines, permissionsIndex, jobEnd, usesIndent, permissions)
}

// allUsesLineIndices returns the index of every job uses line that references
// usesRef, so a caller with more than one reusable-workflow job (for example a
// repo that runs the reusable CI workflow once per module) has each job
// repaired, not only the first.
func allUsesLineIndices(lines []string, usesRef string) []int {
	var indices []int

	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "uses:") && strings.Contains(trimmed, usesRef) {
			indices = append(indices, index)
		}
	}

	return indices
}

func jobHeaderIndexAbove(lines []string, fromIndex int, childIndent int) int {
	for index := fromIndex - 1; index >= 0; index-- {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		if leadingSpaceCount(lines[index]) < childIndent {
			return index
		}
	}

	return -1
}

func jobBodyEndIndex(lines []string, fromIndex int, jobIndent int) int {
	for index := fromIndex + 1; index < len(lines); index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		if leadingSpaceCount(lines[index]) <= jobIndent {
			return index
		}
	}

	return len(lines)
}

func permissionsLineIndex(lines []string, startIndex int, endIndex int, jobChildIndent int) int {
	return jobChildKeyLineIndex(lines, startIndex, endIndex, jobChildIndent, "permissions")
}

func jobChildKeyLineIndex(
	lines []string,
	startIndex int,
	endIndex int,
	jobChildIndent int,
	wantKey string,
) int {
	for index := startIndex; index < endIndex; index++ {
		if leadingSpaceCount(lines[index]) != jobChildIndent {
			continue
		}

		key, _, found := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if found && strings.TrimSpace(key) == wantKey {
			return index
		}
	}

	return -1
}

// isBlockFormPermissions reports whether a permissions key line is the block
// form (permissions: with no inline value), as opposed to the scalar form
// (permissions: write-all) or the inline-map form (permissions: { ... }). Only
// the block form is safe to repair in place by adding or rewriting child keys.
func isBlockFormPermissions(line string) bool {
	return isBlockFormKey(line)
}

func isBlockFormKey(line string) bool {
	_, value, _ := strings.Cut(strings.TrimSpace(line), ":")

	return strings.TrimSpace(value) == ""
}

func blockEndIndex(lines []string, blockIndex int, jobEnd int, parentIndent int) int {
	index := blockIndex + 1
	for index < jobEnd {
		if isBlankOrCommentLine(lines[index]) {
			index++

			continue
		}

		if leadingSpaceCount(lines[index]) <= parentIndent {
			break
		}

		index++
	}

	return index
}

func insertOrUpdateBlockEntryLines(
	lines []string,
	blockIndex int,
	jobEnd int,
	parentIndent int,
	key string,
	value string,
) ([]string, bool) {
	childIndent := -1

	insertAt := blockIndex + 1
	for index := blockIndex + 1; index < jobEnd; index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		indent := leadingSpaceCount(lines[index])
		if indent <= parentIndent {
			break
		}

		if childIndent < 0 {
			childIndent = indent
		}

		insertAt = index + 1
		if indent != childIndent {
			continue
		}

		childKey, _, _ := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if strings.TrimSpace(childKey) == key {
			updated := append([]string(nil), lines...)
			corrected := strings.Repeat(" ", indent) + key + ": " + value
			if updated[index] == corrected {
				return updated, false
			}

			updated[index] = corrected

			return updated, true
		}
	}

	if childIndent < 0 {
		childIndent = parentIndent + workflowIndentStep
	}

	entry := strings.Repeat(" ", childIndent) + key + ": " + value
	updated := make([]string, 0, len(lines)+1)
	updated = append(updated, lines[:insertAt]...)
	updated = append(updated, entry)
	updated = append(updated, lines[insertAt:]...)

	return updated, true
}

func insertPermissionsBlockLines(
	lines []string,
	usesIndex int,
	jobChildIndent int,
	indentStep int,
	permissions []workflowPermission,
) []string {
	childIndent := jobChildIndent + indentStep
	block := make([]string, 0, 1+len(permissions))
	block = append(block, strings.Repeat(" ", jobChildIndent)+"permissions:")

	for _, permission := range permissions {
		block = append(block, strings.Repeat(" ", childIndent)+permission.key+": "+permission.value)
	}

	updated := make([]string, 0, len(lines)+len(block))
	updated = append(updated, lines[:usesIndex+1]...)
	updated = append(updated, block...)
	updated = append(updated, lines[usesIndex+1:]...)

	return updated
}

func insertMissingPermissionsLines(
	lines []string,
	permissionsIndex int,
	jobEnd int,
	jobChildIndent int,
	permissions []workflowPermission,
) ([]string, bool) {
	presentIndex := map[string]int{}
	childIndent := -1

	lastChildIndex := permissionsIndex
	for index := permissionsIndex + 1; index < jobEnd; index++ {
		if isBlankOrCommentLine(lines[index]) {
			continue
		}

		indent := leadingSpaceCount(lines[index])
		if indent <= jobChildIndent {
			break
		}

		if childIndent < 0 {
			childIndent = indent
		}

		key, _, _ := strings.Cut(strings.TrimSpace(lines[index]), ":")
		presentIndex[strings.TrimSpace(key)] = index
		lastChildIndex = index
	}

	if childIndent < 0 {
		childIndent = jobChildIndent + workflowIndentStep
	}

	updated := append([]string(nil), lines...)
	changed := false

	for _, permission := range permissions {
		index, ok := presentIndex[permission.key]
		if !ok {
			continue
		}

		corrected := strings.Repeat(
			" ",
			leadingSpaceCount(updated[index]),
		) + permission.key + ": " + permission.value
		if updated[index] != corrected {
			updated[index] = corrected
			changed = true
		}
	}

	insertions := make([]string, 0, len(permissions))
	for _, permission := range permissions {
		if _, ok := presentIndex[permission.key]; !ok {
			insertions = append(
				insertions,
				strings.Repeat(" ", childIndent)+permission.key+": "+permission.value,
			)
		}
	}

	if len(insertions) == 0 {
		return updated, changed
	}

	result := make([]string, 0, len(updated)+len(insertions))
	result = append(result, updated[:lastChildIndex+1]...)
	result = append(result, insertions...)
	result = append(result, updated[lastChildIndex+1:]...)

	return result, true
}

// ensureSecretsInherit adds a job-level `secrets: inherit` to the reusable-CI
// caller job so the consumer's signing secrets reach the reusable workflow's
// release-build path. It finds the job whose uses line references usesRef
// and, if
// that job body has no `secrets:` key at the job-child indentation, inserts
// `secrets: inherit` right after the uses line. A job that already declares a
// `secrets:` key (inherit or an explicit mapping) is left untouched. The second
// return value reports whether the line was inserted.
func ensureSecretsInherit(content string, usesRef string) (string, bool) {
	lineEnding := "\n"
	if strings.Contains(content, "\r\n") {
		lineEnding = "\r\n"
	}

	lines := strings.Split(content, lineEnding)
	indices := allUsesLineIndices(lines, usesRef)
	changed := false

	for _, indice := range slices.Backward(indices) {
		var did bool
		lines, did = ensureSecretsInheritAt(lines, indice)
		changed = changed || did
	}

	return strings.Join(lines, lineEnding), changed
}

func ensureSecretsInheritAt(lines []string, usesIndex int) ([]string, bool) {
	usesIndent := leadingSpaceCount(lines[usesIndex])
	jobHeaderIndex := jobHeaderIndexAbove(lines, usesIndex, usesIndent)
	if jobHeaderIndex < 0 {
		return lines, false
	}

	jobIndent := leadingSpaceCount(lines[jobHeaderIndex])

	jobEnd := jobBodyEndIndex(lines, usesIndex, jobIndent)
	for index := jobHeaderIndex + 1; index < jobEnd; index++ {
		if leadingSpaceCount(lines[index]) != usesIndent {
			continue
		}

		key, _, found := strings.Cut(strings.TrimSpace(lines[index]), ":")
		if found && strings.TrimSpace(key) == "secrets" {
			return lines, false
		}
	}

	// Insert after the uses line and any contiguous comment or blank lines that
	// document it, so a comment block stays attached to uses rather than being
	// split from it.
	insertAt := usesIndex + 1
	for insertAt < jobEnd && isBlankOrCommentLine(lines[insertAt]) {
		insertAt++
	}

	secretsLine := strings.Repeat(" ", usesIndent) + "secrets: inherit"
	updated := make([]string, 0, len(lines)+1)
	updated = append(updated, lines[:insertAt]...)
	updated = append(updated, secretsLine)
	updated = append(updated, lines[insertAt:]...)

	return updated, true
}

func leadingSpaceCount(line string) int {
	count := 0

	for _, character := range line {
		if character != ' ' {
			break
		}

		count++
	}

	return count
}

func isBlankOrCommentLine(line string) bool {
	trimmed := strings.TrimSpace(line)

	return trimmed == "" || strings.HasPrefix(trimmed, "#")
}

func readCallerWorkflow(path string) ([]byte, error) {
	repository, err := os.OpenRoot(".")
	if err != nil {
		return nil, recordOperationError("open scaffolding checkout", err)
	}

	defer func() { _ = repository.Close() }()
	contents, err := repository.ReadFile(path)

	return contents, recordOperationError("read caller workflow within checkout", err)
}

func writeCallerWorkflow(path string, contents []byte) error {
	repository, err := os.OpenRoot(".")
	if err != nil {
		return recordOperationError("open scaffolding checkout", err)
	}

	defer func() { _ = repository.Close() }()
	if err := repository.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return recordOperationError("create caller workflow directory within checkout", err)
	}

	return recordOperationError(
		"write caller workflow within checkout",
		repository.WriteFile(path, contents, 0o600),
	)
}
