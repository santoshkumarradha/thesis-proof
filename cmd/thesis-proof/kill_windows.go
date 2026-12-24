package main

import "os/exec"

// On Windows LaTeX runs in the container, where cancellation removes the whole container.
func killWholeGroup(*exec.Cmd) {}
