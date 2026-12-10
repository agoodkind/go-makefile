package gomakecmd_test

import (
	"strings"
	"testing"
)

const goWorkWithMissingUse = "go 1.26\n\nuse (\n\t.\n\t./third_party/gone\n)\n"

func TestWorkspaceDropsUndeclaredUsePathWithoutGoMod(t *testing.T) {
	t.Parallel()

	consumerDir := newConsumerRepository(t, afterNoticeDate)
	writeConsumerFile(t, consumerDir, "go.work", goWorkWithMissingUse)

	output, err := runConsumerMake(consumerDir, "go-mk-workspace")
	if err != nil {
		t.Fatalf("make go-mk-workspace: %v\n%s", err, output)
	}

	goWork := readConsumerFile(t, consumerDir, "go.work")
	if strings.Contains(goWork, "third_party/gone") {
		t.Fatalf("go.work still lists third_party/gone:\n%s\nmake output:\n%s", goWork, output)
	}
}

func TestWorkspaceKeepsDeclaredUsePathWithoutGoMod(t *testing.T) {
	t.Parallel()

	consumerDir := newConsumerRepository(t, afterNoticeDate)
	writeConsumerFile(t, consumerDir, "go.work", goWorkWithMissingUse)

	output, err := runConsumerMake(
		consumerDir,
		"go-mk-workspace",
		"GO_MK_WORKSPACE_USE=. third_party/gone",
	)
	if err != nil {
		t.Fatalf("make go-mk-workspace: %v\n%s", err, output)
	}

	goWork := readConsumerFile(t, consumerDir, "go.work")
	if !strings.Contains(goWork, "./third_party/gone") {
		t.Fatalf("go.work dropped declared third_party/gone:\n%s\nmake output:\n%s", goWork, output)
	}
}
