package main

import (
	"strings"
	"testing"
)

func TestConsoleVersionLabels(t *testing.T) {
	version := strings.TrimSpace(buildVersion)
	if version == "" || strings.Contains(consoleHTML, "{{SANDRONE_VERSION}}") ||
		!strings.Contains(consoleHTML, "NOCA · OpenShell · "+version+"</small>") ||
		!strings.Contains(consoleHTML, "Console version</span><b>"+version+"</b>") {
		t.Fatal("footer and settings must show the embedded release version")
	}
}
