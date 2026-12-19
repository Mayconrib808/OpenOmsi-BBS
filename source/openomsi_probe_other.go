//go:build !windows

package main

import (
	"os"
	"os/exec"
)

func prepareOpenOMSIProbe(cmd *exec.Cmd) {}

func openLiveBCSLog(path string) (*os.File, error) { return os.Open(path) }
