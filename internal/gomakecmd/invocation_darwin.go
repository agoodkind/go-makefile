package gomakecmd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log/slog"

	"golang.org/x/sys/unix"
)

const processArgumentHeaderSize = 4

const (
	errMakeArgumentHeaderIncomplete sentinelError = "the Make process argument header is incomplete"
	errMakeArgumentHeaderInvalid    sentinelError = "the Make process argument header is invalid"
	errMakeArgumentListIncomplete   sentinelError = "the Make process argument list is incomplete"
	errMakeEnvironmentIncomplete    sentinelError = "the Make process environment is incomplete"
)

func readMakeProcess(identifier int) (makeProcessInvocation, error) {
	raw, err := unix.SysctlRaw("kern.procargs2", identifier)
	if err != nil {
		slog.Error("read Make process arguments", slog.Any("err", err))

		return makeProcessInvocation{}, fmt.Errorf("read Make process arguments: %w", err)
	}

	if len(raw) < processArgumentHeaderSize {
		return makeProcessInvocation{}, errMakeArgumentHeaderIncomplete
	}

	count := int(binary.NativeEndian.Uint32(raw[:processArgumentHeaderSize]))
	rest := raw[processArgumentHeaderSize:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 || count <= 0 {
		return makeProcessInvocation{}, errMakeArgumentHeaderInvalid
	}

	executable := string(rest[:end])
	rest = bytes.TrimLeft(rest[end+1:], "\x00")

	arguments := make([]string, 0, count)
	for range count {
		end = bytes.IndexByte(rest, 0)
		if end < 0 {
			return makeProcessInvocation{}, errMakeArgumentListIncomplete
		}

		arguments = append(arguments, string(rest[:end]))
		rest = rest[end+1:]
	}

	environment := make([]string, 0)

	for len(rest) > 0 && rest[0] != 0 {
		end = bytes.IndexByte(rest, 0)
		if end < 0 {
			return makeProcessInvocation{}, errMakeEnvironmentIncomplete
		}

		environment = append(environment, string(rest[:end]))
		rest = rest[end+1:]
	}

	return makeProcessInvocation{
		executable:  executable,
		arguments:   arguments,
		environment: environment,
	}, nil
}
