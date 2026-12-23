package process

import "testing"

func TestAncestorsClimbToTheAgentAcrossShells(t *testing.T) {
	table := parse("  1 0 /sbin/launchd\n 20 1 -zsh\n 30 20 /opt/tools/claude\n 40 30 /bin/sh\n 50 40 agent-session\n")

	ancestors := table.Ancestors(50)

	if len(ancestors) != 3 || ancestors[0].Name != "sh" || ancestors[1] != (Process{ID: 30, Parent: 20, Name: "claude"}) || ancestors[2].Name != "zsh" {
		t.Fatalf("ancestors = %+v", ancestors)
	}
}
