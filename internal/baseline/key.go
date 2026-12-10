// Package baseline rewrites lint baseline files and reports neutral update
// counts. The command layer in cmd/go-mk performs finding capture and the token
// gate; this package owns the baseline rewrite, the update statistics, and the
// rendered output. The rewrite keeps the byte format of the awk script it
// replaced, and committed consumer baselines depend on that format.
package baseline

import (
	"regexp"

	"goodkind.io/go-makefile/internal/findings"
)

// lineColPattern matches the first :LINE:COL: coordinate in a finding.
// RE2 and awk both select the leftmost match.
var lineColPattern = regexp.MustCompile(`:[0-9]+:[0-9]+:`)

// stripDotDot removes leading "../" segments, mirroring the awk
// `while (index(line, "../") == 1)` loop. It operates on bytes, matching awk's
// byte-based index/substr.
func stripDotDot(line string) string {
	for len(line) >= 3 && line[:3] == "../" {
		line = line[3:]
	}

	return line
}

// collapseLineCol replaces the first :LINE:COL: coordinate with ":::" so a
// finding matches regardless of where it moves within a file. Mirrors the awk
// substr rewrite around the first match only.
func collapseLineCol(line string) string {
	loc := lineColPattern.FindStringIndex(line)
	if loc == nil {
		return line
	}

	return line[:loc[0]] + ":::" + line[loc[1]:]
}

// Key reduces a finding to its baseline identifier.
//
// The capture step normalizes checkout prefixes before passing a finding to
// this function.
//
//	fmt.Println(Key("main.go:5:1: note")) // main.go::: note
func Key(finding string) string {
	return findings.SourceLocationKey(
		findings.ErrorExpressionKey(collapseLineCol(stripDotDot(finding))),
	)
}
