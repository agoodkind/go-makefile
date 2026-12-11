package release

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	registryContentType    = "application/vnd.api+json"
	registryHTTPTimeout    = 30 * time.Second
	registryErrorBodyLimit = 1024
	httpSuccessMin         = 200
	httpSuccessMax         = 299
)

var (
	errRegistryInputRequired = errors.New("release: registry input required")
	errRegistryGPGRequired   = errors.New(
		"release: GPG_PRIVATE_KEY required for registry publication",
	)
	errRegistryNoArchives = errors.New(
		"release: no matching archives found for registry publication",
	)
	errRegistryUnexpectedHTTP = errors.New("release: registry returned non-2xx HTTP status")
)

type packageAttributes struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type packageResource struct {
	ID         string            `json:"id,omitempty"`
	Type       string            `json:"type"`
	Attributes packageAttributes `json:"attributes"`
}

type packageSinglePayload struct {
	Data packageResource `json:"data"`
}

type packageListResponse struct {
	Data []packageResource `json:"data"`
}

type versionAttributes struct {
	VersionNumber string `json:"versionNumber"`
	Protocols     string `json:"protocols"`
}

type versionResource struct {
	ID         string            `json:"id,omitempty"`
	Type       string            `json:"type"`
	Attributes versionAttributes `json:"attributes"`
}

type versionSinglePayload struct {
	Data versionResource `json:"data"`
}

type versionListResponse struct {
	Data []versionResource `json:"data"`
}

type implementationAttributes struct {
	OS                  string `json:"os"`
	Arch                string `json:"arch"`
	Filename            string `json:"filename"`
	DownloadURL         string `json:"downloadUrl"`
	ShasumsURL          string `json:"shasumsUrl"`
	ShasumsSignatureURL string `json:"shasumsSignatureUrl"`
	Shasum              string `json:"shasum"`
	KeyID               string `json:"keyId"`
	ASCIIArmor          string `json:"asciiArmor"`
	TrustSignature      string `json:"trustSignature"`
	Source              string `json:"source"`
	SourceURL           string `json:"sourceUrl"`
}

type implementationResource struct {
	ID         string                   `json:"id,omitempty"`
	Type       string                   `json:"type"`
	Attributes implementationAttributes `json:"attributes"`
}

type implementationSinglePayload struct {
	Data implementationResource `json:"data"`
}

type implementationListResponse struct {
	Data []implementationResource `json:"data"`
}

// PublishRegistry registers the published release version and its platform
// archive implementations in a JSON:API v1 artifact registry.
//
// A configuration without a registry URL skips publication.
//
// This call returns nil without sending an HTTP request.
//
//	cfg := releaseconfig.Config{}
//	err := release.PublishRegistry(
//		context.Background(),
//		nil,
//		cfg,
//		nil,
//		"",
//		release.GPGSignature{},
//	)
//	fmt.Println(err) // <nil>
func PublishRegistry(
	ctx context.Context,
	client *http.Client,
	cfg releaseconfig.Config,
	archives []string,
	checksumsPath string,
	gpgSig GPGSignature,
) error {
	if !cfg.Registry.Enabled() {
		return nil
	}

	if err := validateRegistryInputs(cfg.Registry, gpgSig); err != nil {
		return err
	}

	httpClient := client
	if httpClient == nil {
		httpClient = &http.Client{Timeout: registryHTTPTimeout}
	}

	packageID, err := ensureRegistryPackage(ctx, httpClient, cfg.Registry)
	if err != nil {
		return err
	}

	versionID, err := ensureRegistryVersion(ctx, httpClient, cfg, packageID)
	if err != nil {
		return err
	}

	archiveIndex := indexArchivesByName(archives)
	checksumsName := filepath.Base(checksumsPath)
	sigName := filepath.Base(gpgSig.SignaturePath)

	return registerArchiveImplementations(
		ctx,
		httpClient,
		cfg,
		packageID,
		versionID,
		archiveIndex,
		checksumsName,
		sigName,
		gpgSig,
	)
}

func validateRegistryInputs(registry releaseconfig.RegistryConfig, gpgSig GPGSignature) error {
	required := []struct {
		name  string
		value string
	}{
		{name: "RELEASE_REGISTRY_ORG_ID", value: registry.OrgID},
		{name: "RELEASE_REGISTRY_PACKAGE_NAME", value: registry.PackageName},
		{name: "RELEASE_REGISTRY_PROTOCOLS", value: registry.Protocols},
		{name: "RELEASE_REGISTRY_TOKEN", value: registry.Token},
		{name: "RELEASE_DOWNLOAD_BASE_URL", value: registry.DownloadBaseURL},
	}

	for _, field := range required {
		if strings.TrimSpace(field.value) == "" {
			err := fmt.Errorf(
				"%w: %s must be set when RELEASE_REGISTRY_URL is set",
				errRegistryInputRequired,
				field.name,
			)
			slog.Error(
				"release missing registry input",
				slog.String("field", field.name),
				slog.Any("err", err),
			)

			return err
		}
	}

	if gpgSig.SignaturePath == "" || gpgSig.KeyID == "" || gpgSig.ASCIIArmor == "" {
		return errRegistryGPGRequired
	}

	return nil
}

func ensureRegistryPackage(
	ctx context.Context,
	client *http.Client,
	registry releaseconfig.RegistryConfig,
) (string, error) {
	endpoint := fmt.Sprintf("%s/api/v1/organization/%s/provider", registry.URL, registry.OrgID)

	listBody, err := registryRequest(ctx, client, registry.Token, http.MethodGet, endpoint, nil)
	if err != nil {
		slog.Error("release list registry packages failed", slog.Any("error", err))

		return "", fmt.Errorf("release: list registry packages: %w", err)
	}

	var listed packageListResponse
	if err := json.Unmarshal(listBody, &listed); err != nil {
		slog.Error("release decode registry package list failed", slog.Any("error", err))

		return "", fmt.Errorf("release: decode registry package list: %w", err)
	}

	for _, item := range listed.Data {
		if item.Attributes.Name == registry.PackageName {
			return item.ID, nil
		}
	}

	description := registry.PackageDescription
	if description == "" {
		description = registry.PackageName
	}

	payload := packageSinglePayload{
		Data: packageResource{
			ID:   "",
			Type: "provider",
			Attributes: packageAttributes{
				Name:        registry.PackageName,
				Description: description,
			},
		},
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		slog.Error("release encode registry package failed", slog.Any("error", err))

		return "", fmt.Errorf("release: encode registry package: %w", err)
	}

	createdBody, err := registryRequest(
		ctx,
		client,
		registry.Token,
		http.MethodPost,
		endpoint,
		encoded,
	)
	if err != nil {
		slog.Error(
			"release create registry package failed",
			slog.String("package", registry.PackageName),
			slog.Any("error", err),
		)

		return "", fmt.Errorf("release: create registry package %q: %w", registry.PackageName, err)
	}

	var created packageSinglePayload
	if err := json.Unmarshal(createdBody, &created); err != nil {
		slog.Error("release decode created registry package failed", slog.Any("error", err))

		return "", fmt.Errorf("release: decode created registry package: %w", err)
	}

	return created.Data.ID, nil
}

func ensureRegistryVersion(
	ctx context.Context,
	client *http.Client,
	cfg releaseconfig.Config,
	packageID string,
) (string, error) {
	versionNumber := cfg.Version()
	endpoint := fmt.Sprintf(
		"%s/api/v1/organization/%s/provider/%s/version",
		cfg.Registry.URL,
		cfg.Registry.OrgID,
		packageID,
	)

	listBody, err := registryRequest(ctx, client, cfg.Registry.Token, http.MethodGet, endpoint, nil)
	if err != nil {
		slog.Error("release list registry versions failed", slog.Any("error", err))

		return "", fmt.Errorf("release: list registry versions: %w", err)
	}

	var listed versionListResponse
	if err := json.Unmarshal(listBody, &listed); err != nil {
		slog.Error("release decode registry version list failed", slog.Any("error", err))

		return "", fmt.Errorf("release: decode registry version list: %w", err)
	}

	for _, item := range listed.Data {
		if item.Attributes.VersionNumber == versionNumber {
			return item.ID, nil
		}
	}

	payload := versionSinglePayload{
		Data: versionResource{
			ID:   "",
			Type: "version",
			Attributes: versionAttributes{
				VersionNumber: versionNumber,
				Protocols:     cfg.Registry.Protocols,
			},
		},
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		slog.Error("release encode registry version failed", slog.Any("error", err))

		return "", fmt.Errorf("release: encode registry version: %w", err)
	}

	createdBody, err := registryRequest(
		ctx,
		client,
		cfg.Registry.Token,
		http.MethodPost,
		endpoint,
		encoded,
	)
	if err != nil {
		slog.Error(
			"release create registry version failed",
			slog.String("version", versionNumber),
			slog.Any("error", err),
		)

		return "", fmt.Errorf("release: create registry version %s: %w", versionNumber, err)
	}

	var created versionSinglePayload
	if err := json.Unmarshal(createdBody, &created); err != nil {
		slog.Error("release decode created registry version failed", slog.Any("error", err))

		return "", fmt.Errorf("release: decode created registry version: %w", err)
	}

	return created.Data.ID, nil
}

func existingRegistryImplementations(
	ctx context.Context,
	client *http.Client,
	token string,
	endpoint string,
) (map[string]bool, error) {
	listBody, err := registryRequest(ctx, client, token, http.MethodGet, endpoint, nil)
	if err != nil {
		slog.Error("release list registry implementations failed", slog.Any("error", err))

		return nil, fmt.Errorf("release: list registry implementations: %w", err)
	}

	var listed implementationListResponse
	if err := json.Unmarshal(listBody, &listed); err != nil {
		slog.Error("release decode registry implementation list failed", slog.Any("error", err))

		return nil, fmt.Errorf("release: decode registry implementation list: %w", err)
	}

	existing := make(map[string]bool, len(listed.Data))

	for _, item := range listed.Data {
		existing[item.Attributes.OS+"/"+item.Attributes.Arch] = true
	}

	return existing, nil
}

func registerArchiveImplementations(
	ctx context.Context,
	client *http.Client,
	cfg releaseconfig.Config,
	packageID string,
	versionID string,
	archiveIndex map[string]string,
	checksumsName string,
	sigName string,
	gpgSig GPGSignature,
) error {
	endpoint := fmt.Sprintf(
		"%s/api/v1/organization/%s/provider/%s/version/%s/implementation",
		cfg.Registry.URL,
		cfg.Registry.OrgID,
		packageID,
		versionID,
	)

	existing, err := existingRegistryImplementations(ctx, client, cfg.Registry.Token, endpoint)
	if err != nil {
		return err
	}

	shasumsURL := cfg.Registry.DownloadBaseURL + "/" + checksumsName
	sigURL := cfg.Registry.DownloadBaseURL + "/" + sigName
	matched := 0
	created := 0

	for _, platform := range cfg.Platforms {
		osName, arch, ok := strings.Cut(platform, "/")
		if !ok {
			continue
		}

		filename := cfg.ArchiveFileName(cfg.Binary, osName, arch)
		archivePath, found := archiveIndex[filename]
		if !found {
			continue
		}

		matched++
		if existing[platform] {
			continue
		}

		if err := registerOneImplementation(
			ctx,
			client,
			cfg.Registry,
			endpoint,
			osName,
			arch,
			filename,
			archivePath,
			shasumsURL,
			sigURL,
			gpgSig,
		); err != nil {
			return err
		}

		created++
	}

	if matched == 0 {
		err := fmt.Errorf("%w in %s", errRegistryNoArchives, cfg.Registry.URL)
		slog.Error(
			"release registry found no matching archives",
			slog.String("url", cfg.Registry.URL),
			slog.Any("err", err),
		)

		return err
	}

	slog.Info(
		"release published to registry",
		slog.String("package", cfg.Registry.PackageName),
		slog.String("version", cfg.Version()),
		slog.Int("matched", matched),
		slog.Int("created", created),
	)

	return nil
}

func registerOneImplementation(
	ctx context.Context,
	client *http.Client,
	registry releaseconfig.RegistryConfig,
	endpoint string,
	osName string,
	arch string,
	filename string,
	archivePath string,
	shasumsURL string,
	sigURL string,
	gpgSig GPGSignature,
) error {
	sum, err := sha256File(archivePath)
	if err != nil {
		slog.Error(
			"release hash archive failed",
			slog.String("filename", filename),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: hash %s: %w", filename, err)
	}

	payload := implementationSinglePayload{
		Data: implementationResource{
			ID:   "",
			Type: "implementation",
			Attributes: implementationAttributes{
				OS:                  osName,
				Arch:                arch,
				Filename:            filename,
				DownloadURL:         registry.DownloadBaseURL + "/" + filename,
				ShasumsURL:          shasumsURL,
				ShasumsSignatureURL: sigURL,
				Shasum:              sum,
				KeyID:               gpgSig.KeyID,
				ASCIIArmor:          gpgSig.ASCIIArmor,
				TrustSignature:      registry.TrustSignature,
				Source:              registry.Source,
				SourceURL:           registry.SourceURL,
			},
		},
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		slog.Error("release encode registry implementation failed", slog.Any("error", err))

		return fmt.Errorf("release: encode %s/%s implementation: %w", osName, arch, err)
	}

	if _, err := registryRequest(
		ctx,
		client,
		registry.Token,
		http.MethodPost,
		endpoint,
		encoded,
	); err != nil {
		slog.Error(
			"release register implementation failed",
			slog.String("platform", osName+"/"+arch),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: register %s/%s implementation: %w", osName, arch, err)
	}

	return nil
}

func indexArchivesByName(archives []string) map[string]string {
	indexed := make(map[string]string, len(archives))

	for _, archivePath := range archives {
		indexed[filepath.Base(archivePath)] = archivePath
	}

	return indexed
}

func registryRequest(
	ctx context.Context,
	client *http.Client,
	token string,
	method string,
	endpoint string,
	body []byte,
) ([]byte, error) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		slog.Error("release build registry request failed", slog.Any("error", err))

		return nil, fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", registryContentType)
	if len(body) > 0 {
		req.Header.Set("Content-Type", registryContentType)
	}

	resp, err := client.Do(req)
	if err != nil {
		slog.Error(
			"release execute registry request failed",
			slog.String("method", method),
			slog.String("endpoint", endpoint),
			slog.Any("error", err),
		)

		return nil, fmt.Errorf("execute %s %s: %w", method, endpoint, err)
	}

	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		slog.Error("release read registry response failed", slog.Any("error", err))

		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < httpSuccessMin || resp.StatusCode > httpSuccessMax {
		snippet := string(respBody)
		if len(snippet) > registryErrorBodyLimit {
			snippet = snippet[:registryErrorBodyLimit]
		}

		return nil, fmt.Errorf(
			"%w: HTTP %d from %s %s: %s",
			errRegistryUnexpectedHTTP,
			resp.StatusCode,
			method,
			endpoint,
			strings.TrimSpace(snippet),
		)
	}

	return respBody, nil
}
