//go:build windows

package main

import (
	"context"
	"os/exec"
	"time"
	"syscall"
)

// Both executables use the GUI subsystem. SW_HIDE can suppress the updater's
// first progress window as well as the reopened Setup/changelog. Let each GUI
// show its own window; this does not create a console for either application.
func bridgeUpdateCommand(path, directory string, args ...string) *exec.Cmd {
	cmd := exec.Command(path, args...)
	cmd.Dir = directory
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: false,
	}
	return cmd
}

// A Start() success only means Windows created a child process. It does NOT
// mean the updater parsed the arguments, passed preflight or will install.
// Keep the old Setup visible until the new updater explicitly acknowledges.
func startBridgeUpdateWithAcknowledgment(ctx context.Context, path, directory string, args ...string) error {
	if err := ctx.Err(); err != nil { return err }
	ready, err := newBridgeUpdateHandoffPath()
	if err != nil { return err }
	args = append(args, "--handoff-ready", ready)
	cmd := bridgeUpdateCommand(path, directory, args...)
	if err := cmd.Start(); err != nil { return err }
	accepted := false
	defer func() {
		if !accepted {
			// A delayed child must see cancellation even if its preflight
			// has not yet started. Only remove the marker after child exit.
			_ = writeBridgeUpdateSignal(ready+".canceled", "CANCELED\n")
			go func() {
				_ = cmd.Wait()
				cleanBridgeUpdateHandoff(ready)
			}()
		} else {
			_ = cmd.Process.Release()
		}
	}()
	if err := awaitBridgeUpdateHandoffContext(ctx, ready, 30*time.Second); err != nil { return err }
	if err := ctx.Err(); err != nil { return err }
	if err := acceptBridgeUpdateHandoff(ready); err != nil { return err }
	accepted = true
	return nil
}

func startBridgeUpdateProcess(path, directory string, args ...string) error {
	cmd := bridgeUpdateCommand(path, directory, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
