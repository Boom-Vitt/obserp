package main

import "os/exec"

// detachSession is a no-op: Windows has no sessions to detach into.
func detachSession(*exec.Cmd) {}
