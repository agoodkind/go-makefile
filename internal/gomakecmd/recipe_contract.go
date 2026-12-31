package gomakecmd

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	errInvalidMakeProcessID        sentinelError = "--make-pid requires a positive process ID"
	errMissingMakeContractOptions  sentinelError = "validate-make requires --make-pid and --shared-file"
	errEmptyMakeInvocation         sentinelError = "cannot validate an empty Make invocation"
	errUnfinishedVerificationParse sentinelError = "the verification parse did not finish; " +
		"correct Makefile parse errors before running targets"
	errMissingMakeOptionValue sentinelError = "a Make option requires a value"
	errStandardInputMakefile  sentinelError = "recipe validation requires a saved Makefile; " +
		"replace the standard-input Makefile with a file path"
	errDefaultContractMakefile sentinelError = "cannot find the default Makefile for recipe validation; " +
		"pass its path with -f"
	errConflictingMakeRecipe sentinelError = "a Makefile replaces a shared recipe"
	errCallerOwnedRunFlags   sentinelError = "a Makefile assigns a caller-owned run-flags variable"
	errGitHubActionsBranch   sentinelError = "a Makefile branches on GITHUB_ACTIONS"
)

//go:embed makecontract-stop.mk
var makeContractStop []byte

const makeContractStopAsset = "makecontract-stop.mk"

const makeContractSentinel = "go-mk-make-parse-complete"

const makeContractRemediation = "If this is a new error, please correct it now by moving " +
	"the consumer recipe to a separate target and updating its callers"

type makeContractOptions struct {
	processID int
	shared    []string
}

type makeProcessInvocation struct {
	executable  string
	arguments   []string
	environment []string
}

type makeContractFlag string

const (
	makeContractPIDFlag    makeContractFlag = "--make-pid"
	makeContractSharedFlag makeContractFlag = "--shared-file"
)

type makeRecipeLocation struct {
	path   string
	line   string
	target string
	old    bool
}

type makeReplayArguments struct {
	arguments []string
	remaining []string
	hasFile   bool
	files     []string
}

type makeDefaultFile string

type makeLongArgumentOption struct {
	name       string
	takesValue bool
	directory  bool
	file       bool
}

var makeLongArgumentOptions = []makeLongArgumentOption{
	{name: "directory", takesValue: true, directory: true, file: false},
	{name: "file", takesValue: true, file: true, directory: false},
	{name: "makefile", takesValue: true, directory: false, file: true},
	{name: "include-dir", takesValue: true, directory: false, file: false},
	{name: "old-file", takesValue: true, directory: false, file: false},
	{name: "assume-old", takesValue: true, directory: false, file: false},
	{name: "what-if", takesValue: true, directory: false, file: false},
	{name: "new-file", takesValue: true, directory: false, file: false},
	{name: "assume-new", takesValue: true, directory: false, file: false},
	{name: "eval", takesValue: true, directory: false, file: false},
	{name: "jobserver-auth", takesValue: true, directory: false, file: false},
	{name: "jobserver-fds", takesValue: true, directory: false, file: false},
	{name: "jobs", takesValue: false, directory: false, file: false},
	{name: "load-average", takesValue: false, directory: false, file: false},
	{name: "max-load", takesValue: false, directory: false, file: false},
	{name: "output-sync", takesValue: false, directory: false, file: false},
	{name: "debug", takesValue: false, directory: false, file: false},
	{name: "shuffle", takesValue: false, directory: false, file: false},
}

var makeRecipeWarning = regexp.MustCompile(
	"(?m)^(.+):([0-9]+): warning: (overriding|ignoring old) (?:commands|recipe) for target [`'](.+)'\\r?$",
)

var callerOwnedRunFlagsAssignment = regexp.MustCompile(
	`^\s*(?:(?:export|override|private)\s+)*((?:GO_TEST|GO_VET|GOVULNCHECK|DEADCODE|GO_BUILD)_RUN_FLAGS)\s*(?:::=|:=|\?=|\+=|!=|=)`,
)

var githubActionsConditional = regexp.MustCompile(
	`^\s*(?:else\s+)?(?:ifeq|ifneq|ifdef|ifndef)\b.*\bGITHUB_ACTIONS\b`,
)

var callerRunFlagsModuleReplacement = map[string]string{
	"GO_TEST_RUN_FLAGS":     "GO_TEST_FLAGS",
	"GO_VET_RUN_FLAGS":      "GO_VET_FLAGS",
	"GOVULNCHECK_RUN_FLAGS": "GOVULNCHECK_FLAGS",
	"DEADCODE_RUN_FLAGS":    "DEADCODE_FLAGS",
	"GO_BUILD_RUN_FLAGS":    "GO_BUILD_EXTRA_FLAGS",
}

func runValidateMake(arguments []string) int {
	options, err := parseMakeContractOptions(arguments)
	if err == nil {
		err = validateMakeContract(options)
	}

	if err != nil {
		writeStderr("go-makefile: " + err.Error() + "\n")

		return 1
	}

	writeStdout("ok\n")

	return 0
}

func parseMakeContractOptions(arguments []string) (makeContractOptions, error) {
	var options makeContractOptions

	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if index+1 >= len(arguments) {
			return options, &missingValueError{option: argument}
		}

		index++
		value := arguments[index]
		switch makeContractFlag(argument) {
		case makeContractPIDFlag:
			identifier, err := strconv.Atoi(value)
			if err != nil || identifier <= 0 {
				return options, errInvalidMakeProcessID
			}

			options.processID = identifier
		case makeContractSharedFlag:
			options.shared = append(options.shared, value)
		default:
			return options, &unknownOptionError{option: argument}
		}
	}

	if options.processID == 0 || len(options.shared) == 0 {
		return options, errMissingMakeContractOptions
	}

	return options, nil
}

func validateMakeContract(options makeContractOptions) error {
	slog.Debug("validate shared Make recipes", slog.Int("shared_files", len(options.shared)))
	invocation, err := readMakeProcess(options.processID)
	if err != nil {
		slog.Error("read Make invocation failed", slog.Any("err", err))

		return fmt.Errorf("cannot read the Make invocation for recipe validation: %w", err)
	}

	if len(invocation.arguments) == 0 {
		return errEmptyMakeInvocation
	}

	stopFile, err := os.CreateTemp("", "go-mk-contract-*.mk")
	if err != nil {
		return fmt.Errorf("cannot create the Make validation file: %w", err)
	}

	stopPath := stopFile.Name()
	defer func() { _ = os.Remove(stopPath) }()
	if _, err := stopFile.Write(makeContractStop); err != nil {
		_ = stopFile.Close()

		return fmt.Errorf("cannot write the Make validation file: %w", err)
	}

	if err := stopFile.Close(); err != nil {
		return fmt.Errorf("cannot close the Make validation file: %w", err)
	}

	replay, err := makeContractArguments(invocation.arguments[1:])
	if err != nil {
		return err
	}

	var defaultFile makeDefaultFile
	if !replay.hasFile {
		defaultFile, err = defaultMakeContractFile()
		if err != nil {
			return err
		}
	}

	consumerFiles := replay.files
	if len(consumerFiles) == 0 && defaultFile != "" {
		consumerFiles = []string{string(defaultFile)}
	}

	if err := validateConsumerMakefiles(consumerFiles, options.shared); err != nil {
		return err
	}

	replayArguments := finishMakeContractArguments(replay, defaultFile, stopPath)
	command := exec.CommandContext(context.Background(), invocation.executable, replayArguments...)
	command.Env = setEnvVar(invocation.environment, "LC_ALL", "C")
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	runErr := command.Run()
	if err := findMakeRecipeConflict(output.String(), options.shared); err != nil {
		return err
	}

	if runErr == nil || !strings.Contains(output.String(), makeContractSentinel) {
		return errUnfinishedVerificationParse
	}

	return nil
}

// makeContractArguments preserves argument boundaries while removing directory
// options because the running Make process has already changed directories.
const makeReplayExtraArgCount = 8

func makeContractArguments(arguments []string) (makeReplayArguments, error) {
	result := makeReplayArguments{
		arguments: make([]string, 0, len(arguments)+makeReplayExtraArgCount),
		remaining: nil,
		hasFile:   false,
		files:     nil,
	}
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if argument == "--" {
			result.remaining = arguments[index:]

			return result, nil
		}

		option := makeContractOption(argument)
		if option.next {
			if index+1 >= len(arguments) {
				return makeReplayArguments{}, errMissingMakeOptionValue
			}

			index++
			option.value = arguments[index]
		}

		if option.file && option.value == "-" {
			return makeReplayArguments{}, errStandardInputMakefile
		}

		result.hasFile = result.hasFile || option.file
		if option.file && option.value != "" {
			result.files = append(result.files, option.value)
		}
		if option.directory {
			if option.retained != "" {
				result.arguments = append(result.arguments, option.retained)
			}

			continue
		}

		result.arguments = append(result.arguments, argument)
		if option.next {
			result.arguments = append(result.arguments, option.value)
		}
	}

	return result, nil
}

type makeArgumentOption struct {
	directory bool
	file      bool
	next      bool
	value     string
	retained  string
}

func makeContractOption(argument string) makeArgumentOption {
	var absentOption makeArgumentOption

	if strings.HasPrefix(argument, "--") {
		name, value, inline := strings.Cut(argument[2:], "=")
		if option, found := makeContractLongOption(name); found {
			return makeArgumentOption{
				directory: option.directory,
				file:      option.file,
				next:      option.takesValue && !inline,
				value:     value,
				retained:  "",
			}
		}

		return absentOption
	}

	if !strings.HasPrefix(argument, "-") {
		return absentOption
	}

	for offset := 1; offset < len(argument); offset++ {
		switch argument[offset] {
		case 'C', 'f', 'I', 'o', 'W', 'E':
			retained := argument[:offset]
			if retained == "-" {
				retained = ""
			}

			value := argument[offset+1:]

			return makeArgumentOption{
				directory: argument[offset] == 'C',
				file:      argument[offset] == 'f',
				next:      value == "",
				value:     value,
				retained:  retained,
			}
		case 'j', 'l', 'O':
			return absentOption
		}
	}

	return absentOption
}

func makeContractLongOption(name string) (makeLongArgumentOption, bool) {
	var absentOption makeLongArgumentOption

	if name == "" {
		return absentOption, false
	}

	var selected makeLongArgumentOption
	matchCount := 0

	for _, option := range makeLongArgumentOptions {
		if option.name == name {
			return option, true
		}

		if strings.HasPrefix(option.name, name) {
			selected = option
			matchCount++
		}
	}

	return selected, matchCount == 1
}

func finishMakeContractArguments(
	replay makeReplayArguments,
	defaultFile makeDefaultFile,
	stopPath string,
) []string {
	result := replay.arguments
	if !replay.hasFile {
		result = append(result, "-f", string(defaultFile))
	}

	result = append(
		result,
		"_GO_MK_VALIDATE_PARSE=1",
		"_GO_MK_PROVISIONED=1",
		"GO_MK_SKIP_FETCH=1",
		"-j1",
		"-f",
		stopPath,
	)

	return append(result, replay.remaining...)
}

func defaultMakeContractFile() (makeDefaultFile, error) {
	for _, name := range []string{"GNUmakefile", "makefile", makefileName} {
		info, err := os.Stat(name)
		if os.IsNotExist(err) {
			continue
		}

		if err != nil {
			return "", recordOperationError("inspect default Makefile", err)
		}

		if !info.IsDir() {
			return makeDefaultFile(name), nil
		}
	}

	return "", errDefaultContractMakefile
}

func findMakeRecipeConflict(output string, sharedFiles []string) error {
	shared := make(map[string]bool, len(sharedFiles))
	for _, path := range sharedFiles {
		resolved, err := makeContractPath(path)
		if err != nil {
			return err
		}

		shared[resolved] = true
	}

	var replacement makeRecipeLocation

	for _, match := range makeRecipeWarning.FindAllStringSubmatch(output, -1) {
		location := makeRecipeLocation{
			path:   match[1],
			line:   match[2],
			target: match[4],
			old:    match[3] == "ignoring old",
		}
		if !location.old {
			replacement = location

			continue
		}

		if replacement.target != location.target {
			continue
		}

		newShared, err := makeContractSharedLocation(replacement.path, shared)
		if err != nil {
			return err
		}

		oldShared, err := makeContractSharedLocation(location.path, shared)
		if err != nil {
			return err
		}

		if newShared == oldShared {
			continue
		}

		consumer := replacement
		if newShared {
			consumer = location
		}

		return commandError{
			kind: errConflictingMakeRecipe,
			message: fmt.Sprintf(
				"%s:%s replaces the shared recipe for target %q. %s",
				consumer.path,
				consumer.line,
				consumer.target,
				makeContractRemediation,
			),
		}
	}

	return nil
}

func makeContractSharedLocation(path string, shared map[string]bool) (bool, error) {
	if path == "<builtin>" {
		return false, nil
	}

	resolved, err := makeContractPath(path)
	if err != nil {
		return false, err
	}

	return shared[resolved], nil
}

func makeContractPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", recordOperationError("resolve absolute Makefile path", err)
	}

	physical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", recordOperationError("resolve Makefile symlinks", err)
	}

	return physical, nil
}

func validateConsumerMakefiles(consumerFiles []string, sharedPaths []string) error {
	shared := make(map[string]bool, len(sharedPaths))
	for _, path := range sharedPaths {
		resolved, err := makeContractPath(path)
		if err != nil {
			return err
		}

		shared[resolved] = true
	}

	for _, path := range consumerFiles {
		resolved, err := makeContractPath(path)
		if err != nil {
			return err
		}

		if shared[resolved] {
			continue
		}

		if err := checkConsumerMakefileAssignments(path); err != nil {
			return err
		}
	}

	return nil
}

func checkConsumerMakefileAssignments(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return recordOperationError("read consumer Makefile", err)
	}

	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	for index, line := range lines {
		if strings.HasPrefix(line, "\t") {
			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if githubActionsConditional.MatchString(line) {
			return commandError{
				kind: errGitHubActionsBranch,
				message: fmt.Sprintf(
					"%s:%d branches on GITHUB_ACTIONS. Pass CI-only flags through workflow inputs or *_RUN_FLAGS instead",
					path,
					index+1,
				),
			}
		}

		match := callerOwnedRunFlagsAssignment.FindStringSubmatch(line)
		if match == nil {
			continue
		}

		variable := match[1]
		moduleVar := callerRunFlagsModuleReplacement[variable]

		return commandError{
			kind: errCallerOwnedRunFlags,
			message: fmt.Sprintf(
				"%s:%d assigns caller-owned %s. Set static module flags in %s instead, and pass caller or CI flags in %s",
				path,
				index+1,
				variable,
				moduleVar,
				variable,
			),
		}
	}

	return nil
}
