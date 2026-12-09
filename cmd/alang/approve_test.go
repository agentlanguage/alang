package main

import (
	"context"
	"strings"
	"testing"

	"github.com/agentlanguage/alang/lang"
)

func TestTerminalApproverWithoutTerminal(t *testing.T) {
	// tests run with stdin that is not a terminal, so requests are denied
	approve := terminalApprover()
	req := lang.DictOf("id", "p1", "agent", "ops", "tool", "bash", "effect", "edit", "input", lang.DictOf("command", "ls"))
	v, err := approve(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := lang.Repr(v); !strings.Contains(got, `"allow": False`) || !strings.Contains(got, "no terminal") {
		t.Errorf("got %s", got)
	}
}
