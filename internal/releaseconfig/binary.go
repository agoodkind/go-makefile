package releaseconfig

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

const (
	releaseBinaryRequiredFields = 2
	releaseBinaryOptionalFields = 3
)

var (
	errMalformedBinary       = errors.New("release: malformed RELEASE_BINS entry")
	errPrimaryBinaryRequired = errors.New("release: RELEASE_BINS must include the primary binary")
	errMalformedBinaryOption = errors.New("release: malformed RELEASE_BINS option")
	errEmptyBinaryPlatforms  = errors.New("release: empty platforms value in RELEASE_BINS entry")
	errUnknownBinaryOption   = errors.New("release: unknown RELEASE_BINS option")
	errUnknownBinaryBuilder  = errors.New("release: unknown RELEASE_BINS builder")
)

// Binary is one binary the release ships. cgo forces CGO_ENABLED=1 for
// this binary alone, and platforms is an optional space-separated os/arch
// filter; an empty filter builds the binary for every configured platform.
// Both come from the optional third field of a RELEASE_BINS entry, so a
// consumer can ship a pure-Go binary and a cgo variant of the same command
// from one release.
//
// MainPkg is the Go package to build. With MakeTarget set, MainPkg is empty and
// that Make target builds the binary instead, which can be in any language.
type Binary struct {
	Name      string
	MainPkg   string
	CGO       bool
	Platforms string
	// MakeTarget is the target that writes the binary to GO_MK_RELEASE_OUTPUT.
	MakeTarget string
}

// BuildsFor reports whether the binary supports a platform.
//
// An empty platform list includes every target in the release matrix.
//
// A binary restricted to Linux on Arm does not build for Linux on x86.
//
//	binary := Binary{Platforms: "linux/arm64"}
//	fmt.Println(binary.BuildsFor("linux/amd64")) // false
func (binary Binary) BuildsFor(platform string) bool {
	if binary.Platforms == "" {
		return true
	}

	return slices.Contains(strings.Fields(binary.Platforms), platform)
}

// BuildEnv returns the build environment for this binary.
//
// For a binary that requires CGO, BuildEnv sets CGO_ENABLED to 1.
//
// A binary that requires CGO overrides a platform default of zero.
//
//	binary := Binary{CGO: true}
//	fmt.Println(binary.BuildEnv([]string{"CGO_ENABLED=0"})) // [CGO_ENABLED=1]
func (binary Binary) BuildEnv(platformEnv []string) []string {
	if !binary.CGO {
		return platformEnv
	}

	env := make([]string, 0, len(platformEnv)+1)
	for _, entry := range platformEnv {
		if strings.HasPrefix(entry, "CGO_ENABLED=") {
			continue
		}

		env = append(env, entry)
	}

	return append(env, "CGO_ENABLED=1")
}

func parseReleaseBinaries(
	binary string,
	mainPkg string,
	releaseBinsText string,
) ([]Binary, error) {
	fields := strings.Fields(releaseBinsText)
	if len(fields) == 0 {
		return []Binary{
			{Name: binary, MainPkg: mainPkg, CGO: false, Platforms: "", MakeTarget: ""},
		}, nil
	}

	binaries := make([]Binary, 0, len(fields))
	for _, field := range fields {
		parts := strings.Split(field, ":")
		if len(parts) != releaseBinaryRequiredFields && len(parts) != releaseBinaryOptionalFields {
			slog.Error(
				"parse release binary",
				slog.String("entry", field),
				slog.Any("err", errMalformedBinary),
			)

			return nil, fmt.Errorf("%w %q (want name:cmd[:opts])", errMalformedBinary, field)
		}

		name := strings.TrimSpace(parts[0])
		mainPackage := strings.TrimSpace(parts[1])
		if name == "" || mainPackage == "" {
			slog.Error(
				"parse release binary",
				slog.String("entry", field),
				slog.Any("err", errMalformedBinary),
			)

			return nil, fmt.Errorf("%w %q (want name:cmd[:opts])", errMalformedBinary, field)
		}

		entry := Binary{
			Name:       name,
			MainPkg:    mainPackage,
			CGO:        false,
			Platforms:  "",
			MakeTarget: "",
		}
		if len(parts) == releaseBinaryOptionalFields {
			parsed, err := parseReleaseBinaryOptions(entry, field, parts[2])
			if err != nil {
				return nil, err
			}

			entry = parsed
		}

		binaries = append(binaries, entry)
	}

	// RELEASE_BINS is the full set of binaries the release ships, not an
	// addition to BINARY. Require it to include the primary BINARY so an
	// incomplete list cannot silently drop the primary binary, and move the
	// primary to the front so entry order never changes which binary titles
	// the GitHub release.
	primaryIndex := -1

	for index, candidate := range binaries {
		if candidate.Name == binary {
			primaryIndex = index

			break
		}
	}

	if primaryIndex < 0 {
		slog.Error(
			"select primary release binary",
			slog.String("binary", binary),
			slog.Any("err", errPrimaryBinaryRequired),
		)

		return nil, fmt.Errorf("%w %q", errPrimaryBinaryRequired, binary)
	}

	if primaryIndex > 0 {
		primary := binaries[primaryIndex]
		binaries = append(binaries[:primaryIndex], binaries[primaryIndex+1:]...)
		binaries = append([]Binary{primary}, binaries...)
	}

	return binaries, nil
}

// releaseBinaryOption is a recognized key in the optional third field of a
// RELEASE_BINS entry.
type releaseBinaryOption string

const (
	// releaseBinaryOptionCgo forces CGO_ENABLED=1 for one binary.
	releaseBinaryOptionCgo releaseBinaryOption = "cgo"
	// releaseBinaryOptionPlatforms restricts one binary to the listed
	// os/arch targets. It may repeat.
	releaseBinaryOptionPlatforms releaseBinaryOption = "platforms"
	// releaseBinaryOptionBuilder selects what builds one binary.
	releaseBinaryOptionBuilder releaseBinaryOption = "builder"

	// releaseBinaryBuilderGo builds the second field as a Go package.
	releaseBinaryBuilderGo = "go"
	// releaseBinaryBuilderMake runs the second field as a Make target.
	releaseBinaryBuilderMake = "make"
)

// parseReleaseBinaryOptions applies the optional third field of a RELEASE_BINS
// entry, a comma-separated key=value list. Three keys are recognized: cgo forces
// CGO_ENABLED=1 for that binary, platforms restricts it to the listed
// os/arch targets, and builder=make runs its second field as a Make target.
// platforms may repeat to list several targets. An unknown key
// is an error so a typo fails the release instead of silently building the
// wrong artifact.
func parseReleaseBinaryOptions(
	entry Binary,
	field string,
	optionsText string,
) (Binary, error) {
	var platforms []string

	for option := range strings.SplitSeq(optionsText, ",") {
		option = strings.TrimSpace(option)
		if option == "" {
			continue
		}

		key, value, ok := strings.Cut(option, "=")
		if !ok {
			slog.Error(
				"parse release binary option",
				slog.String("entry", field),
				slog.Any("err", errMalformedBinaryOption),
			)

			return Binary{}, fmt.Errorf(
				"%w %q in entry %q (want key=value)",
				errMalformedBinaryOption,
				option,
				field,
			)
		}

		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch releaseBinaryOption(key) {
		case releaseBinaryOptionCgo:
			entry.CGO = envTruthy(value)
		case releaseBinaryOptionPlatforms:
			if value == "" {
				slog.Error(
					"parse release binary platforms",
					slog.String("entry", field),
					slog.Any("err", errEmptyBinaryPlatforms),
				)

				return Binary{}, fmt.Errorf("%w %q", errEmptyBinaryPlatforms, field)
			}

			platforms = append(platforms, value)
		case releaseBinaryOptionBuilder:
			built, err := entry.withBuilder(value)
			if err != nil {
				return Binary{}, fmt.Errorf("%w in entry %q", err, field)
			}

			entry = built
		default:
			slog.Error(
				"parse release binary option",
				slog.String("entry", field),
				slog.Any("err", errUnknownBinaryOption),
			)

			return Binary{}, fmt.Errorf(
				"%w %q in entry %q (want builder, cgo, or platforms)",
				errUnknownBinaryOption,
				key,
				field,
			)
		}
	}

	entry.Platforms = strings.Join(platforms, " ")

	return entry, nil
}

func (binary Binary) withBuilder(builder string) (Binary, error) {
	switch builder {
	case releaseBinaryBuilderGo:
		return binary, nil
	case releaseBinaryBuilderMake:
		binary.MakeTarget = binary.MainPkg
		binary.MainPkg = ""

		return binary, nil
	default:
		slog.Error(
			"parse release binary builder",
			slog.String("builder", builder),
			slog.Any("err", errUnknownBinaryBuilder),
		)

		return Binary{}, fmt.Errorf("%w %q (want go or make)", errUnknownBinaryBuilder, builder)
	}
}

func envTruthy(value string) bool {
	truthyValues := map[string]struct{}{
		"1":    {},
		"true": {},
		"yes":  {},
		"on":   {},
	}
	_, ok := truthyValues[strings.ToLower(strings.TrimSpace(value))]

	return ok
}
