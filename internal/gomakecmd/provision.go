package gomakecmd

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"goodkind.io/go-makefile/internal/clock"
	"goodkind.io/go-makefile/internal/gomakecmd/dirhide"
	"goodkind.io/go-makefile/internal/lint"
)

const (
	devDirEnv       = "GO_MK_DEV_DIR"
	provisionedEnv  = "_GO_MK_PROVISIONED"
	modulesEnv      = "GO_MK_MODULES"
	codeloadBaseEnv = "GO_MK_CODELOAD_BASE"
	apiRefEnv       = "GO_MK_API_REF"
)

const (
	errProvisionAssets           sentinelError = "cannot provision Go Makefile assets"
	errMissingProvisionedAsset   sentinelError = "error: _GO_MK_PROVISIONED=1 but .make is missing a required asset"
	errIncompleteProvisionAssets sentinelError = "provisioned assets are incomplete"
	errInstallProvisionAsset     sentinelError = "cannot install a provisioned asset"
	errValidateProvisionUpstream sentinelError = "cannot validate provisioned assets"
	errDownloadProvisionAssets   sentinelError = "cannot download provisioned assets"
	errMissingStagedAsset        sentinelError = "error: staged tree is missing a required asset"
	errIncompleteInstalledAssets sentinelError = "error: .make is incomplete after install"
	errFetchProvisionArchive     sentinelError = "cannot fetch the provision archive"
	errClearProvisionState       sentinelError = "cannot clear the provisioning state"
	errAcquireProvisionLock      sentinelError = "cannot acquire the provisioning lock"
)

// A git commit id is 40 hex digits for SHA-1 or 64 for SHA-256.
var commitIDPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

const (
	provisionSelfAsset   = "scripts/go-mk-bootstrap.sh"
	provisionLockWait    = 30 * time.Second
	defaultCodeloadBase  = "https://codeload.github.com"
	defaultProvisionRepo = "agoodkind/go-makefile"
	defaultProvisionRef  = "main"
	fetchMaxTimeSeconds  = "15"
	fetchSpeedLimit      = "1024"
	fetchSpeedTime       = "10"
	fetchRetryMaxTime    = "30"
	validationConnect    = "2"
	validationMaxTime    = "3"
	fetchConnectTimeout  = "5"
)

type provisionConfig struct {
	apiRepo      string
	apiRef       string
	devDir       string
	modules      []string
	provisioned  bool
	codeloadBase string
}

func runProvision() int {
	cfg := loadProvisionConfig()
	if err := provisionAssets(cfg); err != nil {
		writeStderr(err.Error() + "\n")

		return 1
	}

	return 0
}

func loadProvisionConfig() provisionConfig {
	modules := strings.Fields(strings.TrimSpace(os.Getenv(modulesEnv)))
	codeloadBase := strings.TrimSpace(os.Getenv(codeloadBaseEnv))
	if codeloadBase == "" {
		codeloadBase = defaultCodeloadBase
	}

	apiRepo := strings.TrimSpace(os.Getenv(lint.EngineAPIRepoEnv))
	if apiRepo == "" {
		apiRepo = defaultProvisionRepo
	}

	apiRef := strings.TrimSpace(os.Getenv(apiRefEnv))
	if apiRef == "" {
		apiRef = defaultProvisionRef
	}

	return provisionConfig{
		apiRepo:      apiRepo,
		apiRef:       apiRef,
		devDir:       strings.TrimSpace(os.Getenv(devDirEnv)),
		modules:      modules,
		provisioned:  strings.TrimSpace(os.Getenv(provisionedEnv)) == "1",
		codeloadBase: strings.TrimRight(codeloadBase, "/"),
	}
}

func provisionDir() string {
	return activeMakeDir()
}

func provisionStateFile() string {
	return filepath.Join(provisionDir(), ".go-mk-fetch-state")
}

func provisionCommitFile() string {
	return filepath.Join(provisionDir(), ".go-mk-commit")
}

func provisionAssets(cfg provisionConfig) error {
	dir := provisionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Error("provision mkdir .make failed", slog.Any("err", err))

		return fmt.Errorf("go-mk provision: mkdir .make: %w", err)
	}

	dirhide.Hide(dir)

	release, err := acquireProvisionLock()
	if err != nil {
		return err
	}
	defer release()

	if cfg.devDir != "" {
		if err := installProvisionFromDevDir(cfg); err != nil {
			return commandError{
				kind:    errProvisionAssets,
				message: "error: could not install from GO_MK_DEV_DIR=" + cfg.devDir,
			}
		}

		if err := provisionAssetsComplete(cfg, dir); err != nil {
			return commandError{
				kind: errProvisionAssets,
				message: fmt.Sprintf(
					"error: GO_MK_DEV_DIR=%s does not provide every required asset",
					cfg.devDir,
				),
			}
		}

		return nil
	}

	if cfg.provisioned {
		if err := provisionAssetsComplete(cfg, dir); err == nil {
			return nil
		}

		return errMissingProvisionedAsset
	}

	cachedAssetsAvailable := false
	if !runningInCI() {
		cachedAssetsAvailable = provisionAssetsComplete(cfg, dir) == nil
	}

	knownETag := ""
	if !runningInCI() && cachedAssetsAvailable {
		etag, knownRef := readProvisionState()
		if knownRef == cfg.apiRef {
			knownETag = etag
		}
	}

	if knownETag != "" {
		statusCode, probeErr := validateProvisionUpstream(cfg, knownETag)
		if statusCode == http.StatusNotModified {
			return nil
		}

		if probeErr != nil {
			if !runningInCI() && cachedAssetsAvailable {
				serveProvisionFromDiskWarning(cfg)

				return nil
			}

			writeStderr(
				fmt.Sprintf(
					"validate_upstream: curl exited, falling back to a full fetch: %v\n",
					probeErr,
				),
			)
		}
	}

	if err := downloadAndInstallProvision(cfg); err != nil {
		if !runningInCI() && cachedAssetsAvailable {
			serveProvisionFromDiskWarning(cfg)

			return nil
		}

		return commandError{
			kind: errProvisionAssets,
			message: "error: could not provision go-makefile assets. Set GO_MK_DEV_DIR, or check network access to " +
				cfg.codeloadBase,
		}
	}

	return nil
}

func provisionCodeloadURL(cfg provisionConfig) string {
	return cfg.codeloadBase + "/" + cfg.apiRepo + "/tar.gz/" + cfg.apiRef
}

func provisionRequiredAssets(cfg provisionConfig) []string {
	required := [...]string{
		"go.mk",
		"golangci.yml",
		"notices.txt",
		"scripts/go-mk-fetch-one.sh",
		"scripts/go-mk-bin.sh",
		"scripts/go-mk-sync.sh",
		provisionSelfAsset,
	}
	assets := make([]string, 0, len(required)+len(cfg.modules))
	assets = append(assets, required[:]...)

	return append(assets, cfg.modules...)
}

func provisionAssetsComplete(cfg provisionConfig, baseDir string) error {
	for _, assetName := range provisionRequiredAssets(cfg) {
		assetPath := filepath.Join(baseDir, assetName)
		info, err := os.Lstat(assetPath)
		if err != nil {
			return recordOperationError("inspect provisioned asset", err)
		}

		if info.Mode()&os.ModeSymlink != 0 {
			writeStderr(
				fmt.Sprintf(
					"error: %s is a symlink; refusing to treat it as a provisioned asset\n",
					assetPath,
				),
			)

			return commandError{
				kind:    errIncompleteProvisionAssets,
				message: assetPath + " is a symlink",
			}
		}

		if !info.Mode().IsRegular() || info.Size() == 0 {
			return commandError{
				kind:    errIncompleteProvisionAssets,
				message: assetPath + " is missing or empty",
			}
		}
	}

	return nil
}

func installProvisionFromDevDir(cfg provisionConfig) error {
	if err := clearProvisionState(); err != nil {
		return err
	}

	for _, assetName := range provisionRequiredAssets(cfg) {
		sourcePath := filepath.Join(cfg.devDir, assetName)
		if _, err := os.Stat(sourcePath); err != nil {
			continue
		}

		targetPath := filepath.Join(provisionDir(), assetName)
		if err := installProvisionAsset(sourcePath, targetPath); err != nil {
			return err
		}
	}

	return nil
}

func installProvisionFromStage(stageDir string, cfg provisionConfig) error {
	dir := provisionDir()

	for _, assetName := range provisionRequiredAssets(cfg) {
		sourcePath := filepath.Join(stageDir, assetName)
		targetPath := filepath.Join(dir, assetName)
		if err := installProvisionAsset(sourcePath, targetPath); err != nil {
			return err
		}
	}

	return nil
}

func installProvisionAsset(sourcePath string, targetPath string) error {
	slog.Info(
		"provision install asset",
		slog.String("source", sourcePath),
		slog.String("target", targetPath),
	)
	if targetIsDirectory(targetPath) {
		return commandError{
			kind: errInstallProvisionAsset,
			message: fmt.Sprintf(
				"error: %s is a directory (or a symlink to one); refusing to install an asset over it",
				targetPath,
			),
		}
	}

	targetDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return commandError{
			kind:    errInstallProvisionAsset,
			message: "error: could not create " + targetDir,
		}
	}

	if filepath.Base(targetPath) == "go.mk" {
		if rawSource, readErr := os.ReadFile(sourcePath); readErr == nil &&
			strings.Contains(string(rawSource), "# Compatibility redirect shim") {
			rendered, renderErr := renderBundledGoMK()
			if renderErr != nil {
				return renderErr
			}

			return writeAtomicFile(targetPath, rendered, workspaceFileMode)
		}
	}

	tempFile, err := os.CreateTemp(targetDir, filepath.Base(targetPath)+".tmp.")
	if err != nil {
		return commandError{
			kind:    errInstallProvisionAsset,
			message: "error: could not create a temporary file beside " + targetPath,
		}
	}

	tempName := tempFile.Name()
	sourceFile, err := os.Open(sourcePath)
	if err != nil {
		_ = tempFile.Close()
		_ = os.Remove(tempName)

		return commandError{
			kind:    errInstallProvisionAsset,
			message: fmt.Sprintf("error: could not install %s into %s", sourcePath, targetPath),
		}
	}

	_, copyErr := io.Copy(tempFile, sourceFile)
	_ = sourceFile.Close()
	closeErr := tempFile.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tempName)

		return commandError{
			kind:    errInstallProvisionAsset,
			message: fmt.Sprintf("error: could not install %s into %s", sourcePath, targetPath),
		}
	}

	mode := os.FileMode(workspaceFileMode)
	if strings.HasSuffix(targetPath, ".sh") {
		mode = workspaceExecutableMode
	}

	if err := os.Chmod(tempName, mode); err != nil {
		_ = os.Remove(tempName)

		return commandError{
			kind:    errInstallProvisionAsset,
			message: "error: could not set permissions on " + targetPath,
		}
	}

	if err := os.Rename(tempName, targetPath); err != nil {
		_ = os.Remove(tempName)

		return commandError{
			kind:    errInstallProvisionAsset,
			message: "error: could not move " + targetPath + " into place",
		}
	}

	return nil
}

func targetIsDirectory(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}

	return info.IsDir()
}

func validateProvisionUpstream(cfg provisionConfig, knownETag string) (int, error) {
	args := []string{
		"-sS",
		"--head",
		"--connect-timeout",
		validationConnect,
		"--max-time",
		validationMaxTime,
		"-o",
		os.DevNull,
		"-w",
		"%{http_code}",
	}
	if knownETag != "" {
		args = append(args, "-H", "If-None-Match: "+knownETag)
	}

	args = append(args, provisionCodeloadURL(cfg))
	stdout, stderr, exitCode, err := runCurl(args)
	if err != nil {
		return 0, err
	}

	if exitCode != 0 {
		return 0, commandError{
			kind:    errValidateProvisionUpstream,
			message: fmt.Sprintf("curl exited %d: %s", exitCode, strings.TrimSpace(stderr)),
		}
	}

	status, convErr := strconv.Atoi(strings.TrimSpace(stdout))
	if convErr != nil {
		return 0, recordOperationError("parse upstream asset status", convErr)
	}

	return status, nil
}

func downloadAndInstallProvision(cfg provisionConfig) error {
	slog.Info("provision download archive", slog.String("url", provisionCodeloadURL(cfg)))
	stageRoot, err := os.MkdirTemp(os.TempDir(), "go-mk-stage.")
	if err != nil {
		return commandError{
			kind: errDownloadProvisionAssets,
			message: fmt.Sprintf(
				"error: could not create a staging directory (TMPDIR=%s): a local setup problem, not necessarily a network one",
				os.TempDir(),
			),
		}
	}

	defer func() { _ = os.RemoveAll(stageRoot) }()

	headersPath := filepath.Join(stageRoot, "headers")
	archivePath := filepath.Join(stageRoot, "snapshot.tar.gz")
	status, err := curlGetArchive(provisionCodeloadURL(cfg), archivePath, headersPath)
	if err != nil {
		return err
	}

	if status != http.StatusOK {
		return commandError{
			kind: errDownloadProvisionAssets,
			message: fmt.Sprintf(
				"error: tarball fetch returned HTTP %d from %s",
				status,
				cfg.codeloadBase,
			),
		}
	}

	stageDir := filepath.Join(stageRoot, "tree")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return recordOperationError("create provisioning directory", err)
	}

	tarCmd := exec.CommandContext(
		context.Background(),
		"tar",
		"-xzf",
		archivePath,
		"-C",
		stageDir,
		"--strip-components",
		"1",
	)
	if output, tarErr := tarCmd.CombinedOutput(); tarErr != nil {
		return commandError{
			kind:    errDownloadProvisionAssets,
			message: "error: tar extract exited: " + strings.TrimSpace(string(output)),
		}
	}

	if err := provisionAssetsComplete(cfg, stageDir); err != nil {
		return errMissingStagedAsset
	}

	if err := clearProvisionState(); err != nil {
		return err
	}

	if err := installProvisionFromStage(stageDir, cfg); err != nil {
		return err
	}

	if err := provisionAssetsComplete(cfg, provisionDir()); err != nil {
		return errIncompleteInstalledAssets
	}

	saveProvisionMetadata(cfg, archivePath, headersPath)

	return nil
}

func saveProvisionMetadata(cfg provisionConfig, archivePath string, headersPath string) {
	slog.Debug("record installed provision metadata", slog.String("ref", cfg.apiRef))
	recordProvisionCommit(archivePath)
	etagValue := etagFromHeaders(headersPath)
	if etagValue == "" {
		_ = os.Remove(provisionStateFile())
		writeStderr(
			fmt.Sprintf(
				"go-makefile: upstream served no ETag header; installed the fetched tree "+
					"but could not record validation state, so every run will download "+
					"unconditionally until ETag returns. Check upstream (%s).\n",
				cfg.codeloadBase,
			),
		)

		return
	}

	if err := writeProvisionState(cfg.apiRef, etagValue); err != nil {
		statePath := provisionStateFile()
		_ = os.Remove(statePath)
		writeStderr(
			fmt.Sprintf(
				"go-makefile: installed the fetched tree but could not write %s, "+
					"so every run will download unconditionally until that path is writable\n",
				statePath,
			),
		)
	}
}

func curlGetArchive(url string, archivePath string, headersPath string) (int, error) {
	slog.Info("provision curl get archive", slog.String("url", url))
	args := []string{
		"-sS",
		"--connect-timeout",
		fetchConnectTimeout,
		"--max-time",
		fetchMaxTimeSeconds,
		"--speed-limit",
		fetchSpeedLimit,
		"--speed-time",
		fetchSpeedTime,
		"--retry",
		"3",
		"--retry-delay",
		"2",
		"--retry-max-time",
		fetchRetryMaxTime,
		"-D",
		headersPath,
		"-o",
		archivePath,
		"-w",
		"%{http_code}",
		url,
	}
	stdout, stderr, exitCode, err := runCurl(args)
	if err != nil {
		return 0, err
	}

	if exitCode != 0 {
		return 0, commandError{
			kind: errFetchProvisionArchive,
			message: fmt.Sprintf(
				"error: curl exited %d fetching the tarball: %s",
				exitCode,
				strings.TrimSpace(stderr),
			),
		}
	}

	status, convErr := strconv.Atoi(strings.TrimSpace(stdout))
	if convErr != nil {
		return 0, recordOperationError("parse downloaded archive status", convErr)
	}

	return status, nil
}

func runCurl(args []string) (string, string, int, error) {
	slog.Debug("provision curl", slog.Int("args", len(args)))
	command := exec.CommandContext(context.Background(), "curl", args...)
	var stdout strings.Builder
	var stderr strings.Builder
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	if err == nil {
		return stdout.String(), stderr.String(), 0, nil
	}

	exitErr := &exec.ExitError{}
	ok := errors.As(err, &exitErr)
	if !ok {
		return stdout.String(), stderr.String(), 0, err
	}

	return stdout.String(), stderr.String(), exitErr.ExitCode(), nil
}

func etagFromHeaders(path string) string {
	slog.Debug("provision read etag headers", slog.String("path", path))
	body, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	value := ""

	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimRight(line, "\r")
		name, content, found := strings.Cut(line, ":")
		if !found {
			continue
		}

		if strings.EqualFold(strings.TrimSpace(name), "etag") {
			value = strings.TrimSpace(content)
		}
	}

	return value
}

func readProvisionState() (string, string) {
	statePath := provisionStateFile()
	slog.Debug("provision read state", slog.String("path", statePath))
	content, err := os.ReadFile(statePath)
	if err != nil {
		return "", ""
	}

	etag := ""
	ref := ""

	for line := range strings.SplitSeq(string(content), "\n") {
		if after, ok := strings.CutPrefix(line, "etag="); ok {
			etag = after
		}

		if after, ok := strings.CutPrefix(line, "ref="); ok {
			ref = after
		}
	}

	return etag, ref
}

func writeProvisionState(ref string, etag string) error {
	slog.Info("provision write state", slog.String("ref", ref))
	content := fmt.Sprintf("ref=%s\netag=%s\ntimestamp=%d\n", ref, etag, clock.Now().Unix())

	return writeAtomicFile(provisionStateFile(), []byte(content), workspaceFileMode)
}

func clearProvisionState() error {
	statePath := provisionStateFile()
	commitPath := provisionCommitFile()
	slog.Debug("provision clear state", slog.String("path", statePath))
	removalError := ""
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		removalError = err.Error()
	}

	if _, err := os.Lstat(statePath); err == nil {
		return commandError{
			kind: errClearProvisionState,
			message: fmt.Sprintf(
				"error: could not remove %s, so refusing to modify .make while stale validation state survives: %s",
				statePath,
				removalError,
			),
		}
	}

	if err := os.Remove(commitPath); err != nil && !os.IsNotExist(err) {
		slog.Error(
			"provision clear commit failed",
			slog.String("path", commitPath),
			slog.String("err", err.Error()),
		)

		return fmt.Errorf("error: could not remove %s before replacing .make: %w", commitPath, err)
	}

	return nil
}

// go.mk installs the go-mk engine at the commit in provisionCommitPath.
// Installing from main through the Go module proxy can return an older
// engine than the codeload tarball. That engine can lack newer commands.
// Without a readable commit, the file stays absent and go.mk installs at
// GO_MK_API_REF.
func recordProvisionCommit(archivePath string) {
	commit, err := tarballCommit(archivePath)
	if err != nil || commit == "" {
		slog.Warn("provision archive has no commit id", slog.String("archive", archivePath))

		return
	}

	slog.Info("provision write commit", slog.String("commit", commit))
	commitPath := provisionCommitFile()
	err = writeAtomicFile(commitPath, []byte(commit+"\n"), workspaceFileMode)
	if err != nil {
		slog.Error(
			"provision write commit failed",
			slog.String("path", commitPath),
			slog.String("err", err.Error()),
		)
		_ = os.Remove(commitPath)
	}
}

// codeload and git archive write the commit id as the `comment` record of the
// pax global header, the first entry of the archive.
func tarballCommit(archivePath string) (string, error) {
	archiveFile, err := os.Open(archivePath)
	if err != nil {
		return "", recordOperationError("open provision archive", err)
	}

	defer func() { _ = archiveFile.Close() }()
	gzipReader, err := gzip.NewReader(archiveFile)
	if err != nil {
		return "", recordOperationError("open compressed provision archive", err)
	}

	defer func() { _ = gzipReader.Close() }()
	header, err := tar.NewReader(gzipReader).Next()
	if err != nil {
		return "", recordOperationError("read provision archive header", err)
	}

	if header.Typeflag != tar.TypeXGlobalHeader {
		return "", nil
	}

	commit := strings.TrimSpace(header.PAXRecords["comment"])
	if !commitIDPattern.MatchString(commit) {
		return "", nil
	}

	return commit, nil
}

func serveProvisionFromDiskWarning(cfg provisionConfig) {
	etag, _ := readProvisionState()
	if etag == "" {
		etag = unknownVersion
	}

	ageDisplay := "an unknown time"
	content, err := os.ReadFile(provisionStateFile())
	if err == nil {
		for line := range strings.SplitSeq(string(content), "\n") {
			if !strings.HasPrefix(line, "timestamp=") {
				continue
			}

			recorded, convErr := strconv.ParseInt(strings.TrimPrefix(line, "timestamp="), 10, 64)
			if convErr != nil {
				break
			}

			age := clock.Now().Unix() - recorded
			if age < secondsPerMinute {
				ageDisplay = fmt.Sprintf("%ds", age)
			} else {
				ageDisplay = fmt.Sprintf("%dm", age/secondsPerMinute)
			}
		}
	}

	writeStderr(
		fmt.Sprintf(
			"go-makefile: upstream unreachable; serving .make assets validated %s ago (etag %s). "+
				"Set _GO_MK_PROVISIONED=1 to silence, or check network access to %s\n",
			ageDisplay,
			etag,
			cfg.codeloadBase,
		),
	)
}

const (
	envTrueValue     = "true"
	envFalseValue    = "false"
	unknownVersion   = "unknown"
	secondsPerMinute = int64(time.Minute / time.Second)
)

func runningInCI() bool {
	return os.Getenv(lint.GitHubActionsEnv) == envTrueValue &&
		strings.TrimSpace(os.Getenv(lint.GitHubRunIDEnv)) != ""
}

func acquireProvisionLock() (func(), error) {
	lockDir, err := provisionLockDir()
	if err != nil {
		return func() {}, err
	}

	deadline := clock.Now().Add(provisionLockWait)

	for {
		mkdirErr := os.Mkdir(lockDir, 0o755)
		if mkdirErr == nil {
			pidPath := filepath.Join(lockDir, "pid")
			if err := os.WriteFile(
				pidPath,
				[]byte(strconv.Itoa(os.Getpid())+"\n"),
				0o600,
			); err != nil {
				_ = os.RemoveAll(lockDir)

				return func() {}, commandError{
					kind: errAcquireProvisionLock,
					message: fmt.Sprintf(
						"error: could not record the lock holder in %s: a local setup problem, not a lock conflict",
						lockDir,
					),
				}
			}

			return func() { _ = os.RemoveAll(lockDir) }, nil
		}

		if _, statErr := os.Stat(lockDir); statErr != nil {
			slog.Error(
				"provision lock mkdir failed",
				slog.String("dir", lockDir),
				slog.Any("err", mkdirErr),
			)

			return func() {}, fmt.Errorf(
				"error: could not create the lock directory %s: %w. "+
					"This is a local setup problem, not another build holding the lock",
				lockDir,
				mkdirErr,
			)
		}

		if staleProvisionLock(lockDir) {
			staleName := lockDir + ".stale." + strconv.Itoa(os.Getpid())
			if err := os.Rename(lockDir, staleName); err == nil {
				_ = os.RemoveAll(staleName)

				continue
			}
		}

		if clock.Now().After(deadline) {
			return func() {}, commandError{
				kind: errAcquireProvisionLock,
				message: fmt.Sprintf(
					"error: another go-makefile parse has held %s for %ds. If no other build is running, remove that directory.",
					lockDir,
					int(provisionLockWait.Seconds()),
				),
			}
		}

		retryTimer := time.NewTimer(time.Second)
		<-retryTimer.C
	}
}

func provisionLockDir() (string, error) {
	workingDir, err := os.Getwd()
	if err != nil {
		return "", recordOperationError("resolve provisioning lock directory", err)
	}

	physical, err := filepath.EvalSymlinks(workingDir)
	if err != nil {
		physical = workingDir
	}

	sum := sha256.Sum256([]byte(physical))
	digest := hex.EncodeToString(sum[:])

	return filepath.Join(os.TempDir(), "go-mk-lock-"+digest), nil
}

func staleProvisionLock(lockDir string) bool {
	slog.Debug("provision check stale lock", slog.String("dir", lockDir))
	body, err := os.ReadFile(filepath.Join(lockDir, "pid"))
	if err != nil {
		return false
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(body)))
	if err != nil || pid <= 0 {
		return false
	}

	process, err := os.FindProcess(pid)
	if err != nil {
		return true
	}

	if err := process.Signal(syscall.Signal(0)); err != nil {
		return true
	}

	return false
}
