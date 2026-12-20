package command

import (
	_ "embed"
	"strings"
)

//go:embed docs/usage.txt
var usageText string

// The trailing newline is trimmed so that usage can be embedded in error
// messages, which the caller terminates with its own newline.
var usage = strings.TrimSuffix(usageText, "\n")

//go:embed docs/test.txt
var testUsageText string

var testUsage = strings.TrimSuffix(testUsageText, "\n")
