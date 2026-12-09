//go:build !unix

package lang

import "os/exec"

func killGroup(cmd *exec.Cmd) {}
