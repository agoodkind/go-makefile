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
	"runtime"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/version"
)

const (
	bootstrapReleaseBaseURLEnv = "GO_MK_RELEASE_BASE_URL"
	bootstrapDirectModeEnv     = "_GO_MK_DIRECT"
	bootstrapSkipFetchEnv      = "GO_MK_SKIP_FETCH"
	bootstrapSmokeFetchArg     = "smoke-fetch"
	bootstrapDefaultReleaseURL = "https://github.com"
	bootstrapHTTPTimeout       = 45 * time.Second

	errBootstrapOfflineSmoke sentinelError = "smoke-fetch requires network access"
	errBootstrapReleaseQuery sentinelError = "could not query latest go-mk release"
	errBootstrapChecksum     sentinelError = "go-mk release checksum verification failed"
	errBootstrapArchive      sentinelError = "go-mk release archive is invalid"
	errBootstrapVersion      sentinelError = "go-mk release version mismatch"
)

func runBootstrap(args []string) int {
	return statusFromError(executeBootstrap(args))
}

func executeBootstrap(args []string) error {
	cfg := loadProvisionConfig()
	if os.Getenv(bootstrapSkipFetchEnv) == "1" {
		cfg.provisioned = true
	}

	directMode := os.Getenv(bootstrapDirectModeEnv) == "1"
	releaseBase := strings.TrimRight(
		lintEnvDefault(bootstrapReleaseBaseURLEnv, bootstrapDefaultReleaseURL),
		"/",
	)
	releasesURL := releaseBase + "/" + cfg.apiRepo + "/releases"

	if err := ensureMakeDir(); err != nil {
		return err
	}

	if len(args) == 1 && args[0] == bootstrapSmokeFetchArg {
		return runBootstrapSmokeFetch(cfg, releasesURL)
	}

	if os.Getenv(lint.EngineBinaryEnv) != "" || cfg.provisioned {
		return runProvisionForMode(cfg, directMode)
	}

	outputPath, err := bootstrapEngineOutputPath()
	if err != nil {
		return err
	}

	if hasLocalDevEngine(cfg.devDir) {
		capability, buildErr := buildBootstrapEngineFromDir(cfg.devDir, outputPath)
		if buildErr != nil {
			return buildErr
		}

		return execProvisionedEngine(outputPath, capability, directMode)
	}

	if cfg.apiRef != defaultProvisionRef &&
		cfg.devDir == "" &&
		cfg.codeloadBase == defaultCodeloadBase {
		if capability, refErr := buildBootstrapEngineFromRef(cfg, outputPath); refErr == nil {
			return execProvisionedEngine(outputPath, capability, directMode)
		}
	}

	if bootstrapUseSourceArchive(cfg, directMode) {
		if directMode {
			writeStdout("legacy\n")

			return nil
		}

		return provisionAssets(cfg)
	}

	if tag, tagErr := queryLatestBootstrapRelease(releasesURL); tagErr == nil {
		if strings.TrimSpace(version.Version) == tag {
			return provisionBundle(cfg)
		}

		if capability, dlErr := downloadBootstrapRelease(
			releasesURL,
			tag,
			outputPath,
		); dlErr == nil {
			return execProvisionedEngine(outputPath, capability, directMode)
		}
	}

	writeStderr(fmt.Sprintf("warning: go-mk update failed. Reusing %s.\n", outputPath))

	return provisionBundle(cfg)
}

func runBootstrapSmokeFetch(cfg provisionConfig, releasesURL string) error {
	slog.Info("bootstrap smoke-fetch")
	if cfg.provisioned {
		return commandError{
			kind:    errBootstrapOfflineSmoke,
			message: "smoke-fetch requires network access. Disable offline mode.",
		}
	}

	staging, err := os.MkdirTemp(activeMakeDir(), ".go-mk-smoke.")
	if err != nil {
		return recordOperationError("create smoke-fetch staging directory", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	tag, err := queryLatestBootstrapRelease(releasesURL)
	if err != nil {
		return err
	}

	_, err = downloadBootstrapRelease(releasesURL, tag, filepath.Join(staging, "go-mk"))

	return err
}

func runProvisionForMode(cfg provisionConfig, directMode bool) error {
	if bootstrapUseSourceArchive(cfg, directMode) {
		if directMode {
			writeStdout("legacy\n")

			return nil
		}

		return provisionAssets(cfg)
	}

	return provisionBundle(cfg)
}

func bootstrapUseSourceArchive(cfg provisionConfig, directMode bool) bool {
	if cfg.provisioned && !directMode {
		goMkPath := filepath.Join(activeMakeDir(), "go.mk")
		if raw, err := os.ReadFile(goMkPath); err == nil && len(raw) > 0 &&
			!strings.Contains(string(raw), "\n# go-mk release wrapper\n") &&
			!strings.HasPrefix(string(raw), "# go-mk release wrapper\n") {
			return true
		}
	}

	if hasLocalDevEngine(cfg.devDir) {
		return false
	}

	return cfg.devDir != "" ||
		cfg.apiRef != defaultProvisionRef ||
		cfg.codeloadBase != defaultCodeloadBase
}

func hasLocalDevEngine(devDir string) bool {
	if devDir == "" {
		return false
	}

	info, err := os.Stat(filepath.Join(devDir, "cmd", "go-mk"))

	return err == nil && info.IsDir()
}

func bootstrapEngineOutputPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", recordOperationError("resolve working directory", err)
	}

	return filepath.Join(cwd, activeMakeDir(), "go-mk"), nil
}

func buildBootstrapEngineFromDir(sourceDir string, outputPath string) (string, error) {
	slog.Info("bootstrap build go-mk from source", slog.String("source", sourceDir))
	stagingFile, err := os.CreateTemp(filepath.Dir(outputPath), "go-mk.")
	if err != nil {
		return "", recordOperationError("create staged go-mk binary", err)
	}

	stagingPath := stagingFile.Name()
	_ = stagingFile.Close()
	defer func() { _ = os.Remove(stagingPath) }()

	ctx := context.Background()
	buildCmd := exec.CommandContext(
		ctx,
		"go",
		"build",
		"-C",
		sourceDir,
		"-o",
		stagingPath,
		"./cmd/go-mk",
	)
	buildCmd.Env = append(
		os.Environ(),
		"CGO_ENABLED=0",
		"GOOS="+runtime.GOOS,
		"GOARCH="+runtime.GOARCH,
	)
	buildCmd.Stderr = os.Stderr
	if err := buildCmd.Run(); err != nil {
		return "", recordOperationError("build go-mk from source", err)
	}

	capability, err := probeEngineProvisionCapability(stagingPath)
	if err != nil {
		return "", err
	}

	if err := os.Rename(stagingPath, outputPath); err != nil {
		return "", recordOperationError("install staged go-mk binary", err)
	}

	return capability, nil
}

func buildBootstrapEngineFromRef(cfg provisionConfig, outputPath string) (string, error) {
	slog.Info("bootstrap build go-mk from ref", slog.String("ref", cfg.apiRef))
	staging, err := os.MkdirTemp(activeMakeDir(), ".go-mk-ref.")
	if err != nil {
		return "", recordOperationError("create ref staging directory", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	archivePath := filepath.Join(staging, "archive.tar.gz")
	archiveURL := provisionCodeloadURL(cfg)
	if err := downloadBootstrapFile(archiveURL, archivePath); err != nil {
		return "", err
	}

	sourceDir := filepath.Join(staging, "src")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		return "", recordOperationError("create ref source directory", err)
	}

	if err := extractTarGzStripped(archivePath, sourceDir); err != nil {
		return "", err
	}

	if !hasLocalDevEngine(sourceDir) {
		return "", commandError{
			kind:    errBootstrapArchive,
			message: "ref archive did not contain cmd/go-mk",
		}
	}

	return buildBootstrapEngineFromDir(sourceDir, outputPath)
}

func queryLatestBootstrapRelease(releasesURL string) (string, error) {
	latestURL := releasesURL + "/latest"
	slog.Info("bootstrap query latest release", slog.String("url", latestURL))
	client := &http.Client{
		Timeout: bootstrapHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: nil,
		Jar:       nil,
	}
	request, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodHead,
		latestURL,
		nil,
	)
	if err != nil {
		return "", recordOperationError("create latest release request", err)
	}

	response, err := client.Do(request)
	if err != nil {
		return "", recordOperationError("query latest go-mk release", err)
	}
	defer func() { _ = response.Body.Close() }()

	location := strings.TrimSpace(response.Header.Get("Location"))
	_, tag, found := strings.Cut(location, "/releases/tag/")
	if !found {
		return "", commandError{
			kind:    errBootstrapReleaseQuery,
			message: "unexpected latest release redirect URL: " + location,
		}
	}

	tag = strings.Split(tag, "?")[0]
	tag = strings.Split(tag, "#")[0]
	tag = strings.TrimRight(tag, "/")
	if tag == "" {
		return "", commandError{
			kind:    errBootstrapReleaseQuery,
			message: "missing release tag in " + location,
		}
	}

	return tag, nil
}

func downloadBootstrapRelease(
	releasesURL string,
	tag string,
	destination string,
) (string, error) {
	slog.Info("bootstrap download release", slog.String("tag", tag))
	assetName := fmt.Sprintf("go-mk_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	downloadBase := releasesURL + "/download/" + tag

	staging, err := os.MkdirTemp(activeMakeDir(), ".go-mk-release.")
	if err != nil {
		return "", recordOperationError("create release staging directory", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	checksumsPath := filepath.Join(staging, "checksums.txt")
	assetPath := filepath.Join(staging, assetName)
	if err := downloadBootstrapFile(downloadBase+"/checksums.txt", checksumsPath); err != nil {
		return "", err
	}

	if err := downloadBootstrapFile(downloadBase+"/"+assetName, assetPath); err != nil {
		return "", err
	}

	if err := verifyBootstrapChecksum(checksumsPath, assetPath, assetName); err != nil {
		return "", err
	}

	candidatePath := filepath.Join(staging, "go-mk")
	if err := extractSingleBinaryFromTarGz(assetPath, "go-mk", candidatePath); err != nil {
		return "", err
	}

	capability, err := probeEngineProvisionCapability(candidatePath)
	if err != nil {
		return "", err
	}

	if capability == "provision-bundle" && !engineReportsVersion(candidatePath, tag) {
		return "", commandError{
			kind:    errBootstrapVersion,
			message: "go-mk did not report expected version " + tag,
		}
	}

	if err := os.Rename(candidatePath, destination); err != nil {
		return "", recordOperationError("install downloaded go-mk release", err)
	}

	return capability, nil
}

func downloadBootstrapFile(url string, destination string) error {
	slog.Info("bootstrap download file", slog.String("url", url))
	client := &http.Client{
		Timeout:       bootstrapHTTPTimeout,
		Transport:     nil,
		CheckRedirect: nil,
		Jar:           nil,
	}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return recordOperationError("create download request", err)
	}

	response, err := client.Do(request)
	if err != nil {
		return recordOperationError("download release file", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return commandError{
			kind:    errBootstrapReleaseQuery,
			message: fmt.Sprintf("download %s returned HTTP %d", url, response.StatusCode),
		}
	}

	file, err := os.Create(destination)
	if err != nil {
		return recordOperationError("create downloaded file", err)
	}

	if _, err := io.Copy(file, response.Body); err != nil {
		_ = file.Close()

		return recordOperationError("write downloaded file", err)
	}

	return recordOperationError("close downloaded file", file.Close())
}

func verifyBootstrapChecksum(checksumsPath string, assetPath string, assetName string) error {
	rawChecksums, err := os.ReadFile(checksumsPath)
	if err != nil {
		return recordOperationError("read checksums.txt", err)
	}

	expected := ""
	for _, line := range strings.Split(string(rawChecksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == assetName {
			expected = fields[0]

			break
		}
	}

	if expected == "" {
		return commandError{
			kind:    errBootstrapChecksum,
			message: "checksums.txt did not include " + assetName,
		}
	}

	assetFile, err := os.Open(assetPath)
	if err != nil {
		return recordOperationError("open release archive for checksum", err)
	}
	defer func() { _ = assetFile.Close() }()

	hasher := sha256.New()
	if _, err := io.Copy(hasher, assetFile); err != nil {
		return recordOperationError("hash release archive", err)
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != expected {
		return commandError{
			kind:    errBootstrapChecksum,
			message: "checksum mismatch for " + assetName,
		}
	}

	return nil
}

func extractSingleBinaryFromTarGz(archivePath string, name string, destination string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return recordOperationError("open release archive", err)
	}
	defer func() { _ = file.Close() }()

	gzReader, err := gzip.NewReader(file)
	if err != nil {
		return recordOperationError("open gzip stream", err)
	}
	defer func() { _ = gzReader.Close() }()

	tarReader := tar.NewReader(gzReader)
	for {
		header, nextErr := tarReader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return recordOperationError("read release tar archive", nextErr)
		}

		if filepath.Base(header.Name) != name || header.Typeflag != tar.TypeReg {
			continue
		}

		outFile, createErr := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if createErr != nil {
			return recordOperationError("create extracted binary", createErr)
		}

		if _, copyErr := io.Copy(outFile, tarReader); copyErr != nil {
			_ = outFile.Close()

			return recordOperationError("extract binary from archive", copyErr)
		}

		return recordOperationError("close extracted binary", outFile.Close())
	}

	return commandError{
		kind:    errBootstrapArchive,
		message: archivePath + " did not contain regular executable " + name,
	}
}

func extractTarGzStripped(archivePath string, destDir string) error {
	slog.Info("bootstrap extract archive", slog.String("archive", archivePath))
	cmd := exec.CommandContext(
		context.Background(),
		"tar",
		"-xzf",
		archivePath,
		"-C",
		destDir,
		"--strip-components",
		"1",
	)
	if err := cmd.Run(); err != nil {
		return recordOperationError("extract ref archive", err)
	}

	return nil
}

func probeEngineProvisionCapability(binaryPath string) (string, error) {
	out, err := exec.CommandContext(context.Background(), binaryPath, "-flags").Output()
	if err != nil {
		slog.Error(
			"probe go-mk capabilities failed",
			slog.String("path", binaryPath),
			slog.Any("err", err),
		)

		return "", fmt.Errorf("probe go-mk capabilities: %w", err)
	}

	advertised := "\n" + string(out) + "\n"
	if !strings.Contains(advertised, "\nName: provision\n") {
		return "", commandError{
			kind:    errBootstrapArchive,
			message: "go-mk binary does not support provision",
		}
	}

	if strings.Contains(advertised, "\nName: provision-bundle\n") {
		return "provision-bundle", nil
	}

	return "provision", nil
}

func engineReportsVersion(binaryPath string, tag string) bool {
	slog.Debug("bootstrap check engine version", slog.String("path", binaryPath))
	out, err := exec.CommandContext(context.Background(), binaryPath, "version").Output()
	if err != nil {
		return false
	}

	firstLine := strings.Split(string(out), "\n")[0]

	return strings.TrimSpace(firstLine) == "version: "+tag
}

func execProvisionedEngine(binaryPath string, capability string, directMode bool) error {
	slog.Info("bootstrap run provisioned engine", slog.String("command", capability))
	if directMode && capability == "provision" {
		writeStdout("legacy\n")

		return nil
	}

	cmd := exec.CommandContext(context.Background(), binaryPath, capability)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()

	return recordOperationError("run "+capability, cmd.Run())
}
