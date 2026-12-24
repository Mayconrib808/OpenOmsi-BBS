//go:build windows

package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// The seven Bridge executables are embedded. The approved Coop archive is
// downloaded and verified against the immutable hashes compiled into this EXE.
//
//go:embed bridge_update_payload.zip
var automaticBridgePayload []byte

func automaticUpdateMessage(text string, failed bool) {
	// Bring fatal updater errors to the foreground even when Setup has exited.
	flags := uintptr(0x40 | 0x10000 | 0x40000) // MB_ICONINFORMATION | MB_SETFOREGROUND | MB_TOPMOST
	if failed {
		flags = 0x10 | 0x10000 | 0x40000
	}
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(winPtr(text))), uintptr(unsafe.Pointer(winPtr("OpenOMSI BCS Bridge " + bridgeVersion))), flags)
}

func elevateAutomaticUpdate() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	info := shellExecuteInfo{Mask: 0x40 | 0x100 | 0x400, Verb: winPtr("runas"), File: winPtr(exe), Parameters: winPtr(automaticUpdateElevationArguments()), Directory: winPtr(filepath.Dir(exe)), Show: 1}
	info.Size = uint32(unsafe.Sizeof(info))
	ole := syscall.NewLazyDLL("ole32.dll")
	initialized, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(initialized) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
	}
	ok, _, err := setupShell.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return err
	}
	if info.Process == 0 {
		return fmt.Errorf("não foi possível iniciar o atualizador")
	}
	defer syscall.CloseHandle(syscall.Handle(info.Process))
	status, err := syscall.WaitForSingleObject(syscall.Handle(info.Process), syscall.INFINITE)
	if err != nil {
		return err
	}
	if status != syscall.WAIT_OBJECT_0 {
		return fmt.Errorf("elevated updater did not complete (wait status %d)", status)
	}
	var code uint32
	ok, _, last := setupKernel.NewProc("GetExitCodeProcess").Call(info.Process, uintptr(unsafe.Pointer(&code)))
	if ok == 0 {
		return fmt.Errorf("cannot read elevated updater result: %v", last)
	}
	if code != 0 {
		return fmt.Errorf("o atualizador elevado falhou (código %d). Consulte app/setup-v1.1.3.log", code)
	}
	return nil
}

// Updater builds do not include setup_main.go; keep their stage logger local.
func logAutomaticUpdate(dir, action string, e error) {
	if dir == "" {
		return
	}
	_ = os.MkdirAll(appDir(dir), 0755)
	f, err := os.OpenFile(filepath.Join(appDir(dir), "setup-v1.1.3.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err == nil {
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		fmt.Fprintf(f, "%s v%s automatic-update %s: %v arch=%s heap_mib=%d sys_mib=%d\r\n", time.Now().Format(time.RFC3339), bridgeVersion, action, e, runtime.GOARCH, mem.HeapAlloc>>20, mem.Sys>>20)
		f.Close()
	}
}

func main() {
	debug.SetMemoryLimit(768 << 20)
	automaticUpdateTrace = logAutomaticUpdate
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if len(os.Args) == 2 && os.Args[1] == "--coop-progress-smoke" {
		_, err := withCoopUpdateProgress("pt", func(ctx context.Context, progress func(int64, int64)) (map[string][]byte, error) {
			for i := int64(0); i <= 4; i++ {
				progress(i, 4)
				time.Sleep(100 * time.Millisecond)
			}
			return nil, nil
		})
		if err != nil {
			os.Exit(1)
		}
		return
	}
	opts, err := parseBridgeUpdateOptions(os.Args[1:])
	if err != nil {
		automaticUpdateMessage(err.Error(), true)
		os.Exit(1)
	}
	var dir string
	var c Config
	if opts.target != "" {
		// When Setup hands the updater its own directory, that directory is the
		// recovery target. Do not demand that the old installation is already
		// complete: missing adapter/config/binaries are exactly what an updater
		// must be able to repair.
		dir = filepath.Clean(opts.target)
		if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
			err = fmt.Errorf("pasta de atualização inválida")
		} else {
			// Never prepare another installation's BCS during a targeted repair.
			var readErr error
			c, readErr = readInstallationSettings(dir, false)
			if readErr != nil {
				logAutomaticUpdate(dir, "automatic-update-config", readErr)
				c = defaultConfig()
			}
		}
	} else {
		saved := readConfig(filepath.Join(managedDataDir(exeDir()), "bridge.ini"))
		dir, c, err = automaticBridgeUpdateTarget(newWindowsRegistry(), saved.Root, steamRootsForBridgeUpdate())
	}
	c.Language = initialSetupLanguage(c)
	// The parent Setup must receive a concrete startup/preflight result before
	// it exits. This avoids the observed download -> vanished Setup -> no update.
	if opts.handoff != "" {
		defer cleanBridgeUpdateHandoff(opts.handoff)
		preflight := err
		if preflight == nil {
			preflight = checkUpdateHostClosed(dir)
		}
		if preflight == nil {
			running, e := gamesRunning()
			if e != nil {
				preflight = e
			} else if running {
				preflight = fmt.Errorf("feche BCS, OMSI e openOMSI antes de atualizar")
			}
		}
		if preflight == nil && filepath.IsAbs(c.Root) {
			jar, e := installedBCSJar(c.Root)
			if e != nil {
				preflight = e
			} else if jar != "" {
				preflight = checkBCSClosedForUpdate(jar)
			}
		}
		if ackErr := announceBridgeUpdateHandoff(opts.handoff, preflight); ackErr != nil {
			preflight = fmt.Errorf("não foi possível confirmar o início do atualizador: %w", ackErr)
			automaticUpdateMessage(preflight.Error(), true)
		}
		if dir != "" {
			logAutomaticUpdate(dir, "automatic-update-preflight", preflight)
		}
		if preflight != nil {
			// The parent owns the error file until it reads it. os.Exit
			// deliberately bypasses the deferred success cleanup.
			os.Exit(1)
		}
		if err = awaitBridgeUpdateAcceptance(opts.handoff, 35*time.Second); err != nil {
			logAutomaticUpdate(dir, "handoff-not-accepted", err)
			cleanBridgeUpdateHandoff(opts.handoff)
			os.Exit(1)
		}
		cleanBridgeUpdateHandoff(opts.handoff)
	}
	if dir != "" {
		// Capture runtime fatal/OOM output from the GUI subsystem, where stderr
		// would otherwise be invisible. Included in the normal Setup log export.
		_ = os.MkdirAll(appDir(dir), 0755)
		if crash, e := os.OpenFile(filepath.Join(appDir(dir), "setup-v1.1.3.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); e == nil {
			_ = debug.SetCrashOutput(crash, debug.CrashOptions{})
			crash.Close()
		}
		logAutomaticUpdate(dir, "automatic-update-start", err)
	}
	if err == nil {
		err = waitForSetupUpdate(uint32(opts.wait), dir)
		logAutomaticUpdate(dir, "automatic-update-setup-exited", err)
	}
	if err == nil {
		err = checkUpdateHostClosed(dir)
		logAutomaticUpdate(dir, "automatic-update-host-check", err)
	}
	if err == nil {
		var running bool
		running, err = gamesRunning()
		if err == nil && running {
			err = fmt.Errorf("feche BCS, OMSI e openOMSI antes de atualizar. Depois, execute este mesmo atualizador novamente")
		}
	}
	if err == nil {
		err = checkBridgeSetupClosedForUpdate(dir)
	}
	var release func()
	if err == nil {
		release, err = acquireBridgeUpdateLock(dir)
	}
	if release != nil {
		defer func() {
			if release != nil {
				release()
			}
		}()
	}
	if err == nil {
		err = recoverPendingBridgeUpdates(dir, bundledCoopDistribution)
		logAutomaticUpdate(dir, "automatic-update-recover", err)
	}
	var payload map[string][]byte
	if err == nil {
		payload, err = readAutomaticBridgePayload(automaticBridgePayload)
		logAutomaticUpdate(dir, "automatic-update-payload-read", err)
	}
	var state bcsNextTripPreparation
	if err == nil {
		_, err = withCoopUpdateProgress(c.Language, func(ctx context.Context, progress func(int64, int64)) (map[string][]byte, error) {
			coop, cleanup, e := loadBundledCoopUpdate(ctx, dir, progress)
			logAutomaticUpdate(dir, "automatic-update-coop-download", e)
			if e != nil {
				return nil, e
			}
			defer cleanup()
			staged := memoryUpdatePayload(payload)
			for name, data := range coop {
				staged[name] = data
			}
			coop = nil
			if e = ctx.Err(); e != nil {
				return nil, e
			}
			runtime.GC() // release compressed archive/read buffers before old-file inspection
			if e = checkUpdateHostClosed(dir); e != nil {
				return nil, e
			}
			if running, checkErr := gamesRunning(); checkErr != nil {
				return nil, checkErr
			} else if running {
				return nil, fmt.Errorf("feche OMSI e openOMSI antes de instalar a atualização")
			}
			if e = checkBridgeSetupClosedForUpdate(dir); e != nil {
				return nil, e
			}
			progress(-1, 0) // same window throughout the atomic installation
			if e = ctx.Err(); e != nil { return nil, e }
			logAutomaticUpdate(dir, "automatic-update-install-start", nil)
			state, e = installStagedBridgeUpdate(dir, c, staged, checkBCSClosedForUpdate)
			logAutomaticUpdate(dir, "automatic-update-install", e)
			return nil, e
		})
	}

	if dir != "" {
		if f, e := os.OpenFile(filepath.Join(appDir(dir), "setup-v1.1.3.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); e == nil {
			fmt.Fprintf(f, "%s automatic-next-trip-update BCS=%s changed=%t result=%v\r\n", time.Now().Format(time.RFC3339), state.Path, state.Changed, err)
			f.Close()
		}
	}
	if release != nil {
		release()
		release = nil
	}
	if errors.Is(err, context.Canceled) {
		logAutomaticUpdate(dir, "automatic-update-cancelled", err)
		if opts.reopen {
			if e := startBridgeUpdateProcess(filepath.Join(dir, "Setup.exe"), dir); e != nil {
				automaticUpdateMessage(e.Error(), true)
			}
		}
		os.Exit(1)
	}
	// Most Steam libraries are writable by their owner. Ask Windows for UAC
	// only when filesystem permissions actually require it; no registry writes
	// or company setup are part of this update.
	if err != nil && (errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ERROR_ACCESS_DENIED)) && !isElevated() && !opts.apply {
		payload = nil
		runtime.GC()
		if elevationErr := elevateAutomaticUpdate(); elevationErr != nil {
			logAutomaticUpdate(dir, "automatic-update-elevation", elevationErr)
			automaticUpdateMessage(elevationErr.Error(), true)
			os.Exit(1)
		}
		return
	}
	if err != nil {
		if dir != "" {
			logAutomaticUpdate(dir, "automatic-update-failed", err)
		}
		if errors.Is(err, errBridgeSetupStillOpen) {
			err = fmt.Errorf("%s", localText(c.Language,
				"O Setup desta instalação ainda está concluindo uma operação. Aguarde ou cancele essa operação e execute a atualização novamente.",
				"This installation's Setup is still completing an operation. Wait or cancel that operation, then run the update again.",
				"Das Setup dieser Installation führt noch einen Vorgang aus. Den Vorgang abwarten oder abbrechen und das Update erneut starten."))
		}
		if errors.Is(err, errBridgeSetupCloseFailed) {
			err = fmt.Errorf("%s", localText(c.Language,
				"Não foi possível solicitar o fechamento do Setup. Feche o Setup desta instalação e execute a atualização novamente.",
				"Could not request Setup to close. Close this installation's Setup and run the update again.",
				"Das Setup konnte nicht zum Schließen aufgefordert werden. Das Setup dieser Installation schließen und das Update erneut starten."))
		}
		automaticUpdateMessage(localText6(c.Language, "Não foi possível concluir a atualização:\r\n", "Could not complete the update:\r\n", "Update fehlgeschlagen:\r\n",
			"No se pudo completar la actualización.\r\n", "La mise à jour a échoué.\r\n", "Не удалось завершить обновление.\r\n")+strings.TrimSpace(err.Error()), true)
		os.Exit(1)
	}
	if state.Warning != "" {
		automaticUpdateMessage(state.Warning, false)
		if !opts.reopen { return }
	}
	if opts.reopen || bridgeVersion == "2.2.2" {
		if e := startBridgeUpdateProcess(filepath.Join(dir, "Setup.exe"), dir); e != nil {
			logAutomaticUpdate(dir, "automatic-update-reopen-failed", e)
			automaticUpdateMessage(e.Error(), true)
		} else {
			logAutomaticUpdate(dir, "automatic-update-reopen", nil)
		}
		return
	}
	automaticUpdateMessage(localText6(c.Language,
		"Bridge atualizada. Abra o Setup para conferir suas configurações.",
		"Bridge updated. Open Setup to review your settings.",
		"Bridge aktualisiert. Öffne das Setup, um deine Einstellungen zu prüfen.",
		"Bridge actualizado. Abre el instalador para revisar la configuración.",
		"Bridge mis à jour. Ouvrez le programme d’installation pour vérifier vos paramètres.",
		"Bridge обновлён. Откройте программу установки и проверьте настройки."), false)
}

func automaticUpdateElevationArguments() string {
	args := []string{"--apply"}
	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		if arg == "--apply" {
			continue
		}
		// The Setup parent already received this acknowledgement. The
		// elevated helper must not reuse its deleted one-time marker.
		if arg == "--handoff-ready" {
			i++
			continue
		}
		args = append(args, arg)
	}
	for i, arg := range args {
		args[i] = syscall.EscapeArg(arg)
	}
	return strings.Join(args, " ")
}

