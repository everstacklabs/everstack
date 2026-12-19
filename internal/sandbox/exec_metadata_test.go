package sandbox

import (
	"errors"
	"strings"
	"testing"
)

func TestExecTelemetryOmitsArgumentsAndBackendErrorDetails(t *testing.T) {
	m := new(SandboxManager)
	m.SetCloudAuditMetadata(true)
	for _, tc := range []struct {
		cmd  []string
		want string
	}{{[]string{"/bin/sh", "-c", "private input"}, "sh"}, {[]string{"private input"}, "exec"}, {nil, "exec"}} {
		if got := m.execTelemetryCommand(tc.cmd); got != tc.want {
			t.Fatal(got)
		}
	}
	if strings.Contains(m.execTelemetryError(errors.New("private input")).Error(), "private") {
		t.Fatal("included backend error detail")
	}
}
