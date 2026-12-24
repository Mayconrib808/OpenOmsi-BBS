package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type peDePeGameOutput struct {
	parent, log io.Writer
}

func (w peDePeGameOutput) Write(b []byte) (int, error) {
	// A GUI parent can lack a console handle. Still retain the actual parser
	// error without making an unavailable output handle stop the child process.
	_, _ = w.log.Write(b)
	_, _ = w.parent.Write(b)
	return len(b), nil
}

func peDePeAdapterLog(path, text string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s %s\r\n", time.Now().Format(time.RFC3339), text)
}

func peDePeAdapterFail(logPath, language, message string) {
	peDePeAdapterLog(logPath, "ERROR: "+message)
	peDePeAdapterShowError(message)
}

func peDePeRealExecutable(c Config, packageDir string) (string, error) {
	real := resolveOpenOMSIExecutable(strings.TrimSpace(c.OpenOMSI))
	if !filepath.IsAbs(real) || !strings.EqualFold(filepath.Base(real), "openomsi.exe") || !fileExists(real) {
		return "", fmt.Errorf("%s", localText6(c.Language,
			"Abra o Setup.exe desta pasta e salve o caminho do jogo OpenOMSI antes de selecionar o adaptador no BCS.",
			"Open Setup.exe in this folder and save the OpenOMSI game path before selecting the adapter in BCS.",
			"Öffne Setup.exe in diesem Ordner und speichere den OpenOMSI-Spielpfad, bevor du den Adapter im BBS auswählst.",
			"Abre Setup.exe en esta carpeta y guarda la ruta de OpenOMSI antes de seleccionar el adaptador en BCS.",
			"Ouvrez Setup.exe dans ce dossier et enregistrez le chemin du jeu OpenOMSI avant de sélectionner l’adaptateur dans BCS.",
			"Запустите Setup.exe в этой папке и сохраните путь к игре OpenOMSI, прежде чем выбирать адаптер в BCS."))
	}
	self, err := os.Executable()
	if err == nil && samePath(self, real) {
		return "", fmt.Errorf("the PeDePe adapter points to itself; choose the real openOMSI executable in Setup")
	}
	adapter := filepath.Join(packageDir, "PeDePeAdapter", "openomsi.exe")
	if samePath(adapter, real) {
		return "", fmt.Errorf("the PeDePe adapter cannot be configured as the real openOMSI executable")
	}
	return real, nil
}

func main() { os.Exit(runPeDePeAdapter()) }

func runPeDePeAdapter() int {
	packageDir := packageRoot()
	logPath := filepath.Join(appDir(packageDir), "pedepe-native-v2.1.log")
	cfg, configErr := readInstallationSettings(packageDir, false)
	if configErr != nil {
		playerSupport(packageDir).fault(cfg.Language, "config", configErr)
		peDePeAdapterFail(logPath, cfg.Language, configErr.Error())
		return 2
	}
	args := append([]string(nil), os.Args[1:]...)
	peDePeAdapterLog(logPath, "PeDePe native adapter v"+bridgeVersion+" argv="+fmt.Sprintf("%q", args))

	real, err := peDePeRealExecutable(cfg, packageDir)
	if err != nil {
		playerSupport(packageDir).fault(cfg.Language, "launch", err)
		peDePeAdapterFail(logPath, cfg.Language, err.Error())
		return 2
	}

	// The BCS version query precedes the trip. Only answer an exact,
	// standalone version request for the release verified by content.
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-V") && verifiedP18Executable(real) {
		fmt.Println("openomsi " + p18GameVersion)
		peDePeAdapterLog(logPath, "verified Coop version: "+p18GameVersion)
		return 0
	}

	weatherArgs, weatherSource, weatherErr := peDePeWeatherArgs(args, cfg.Root, time.Now())
	if weatherErr != nil {
		peDePeAdapterLog(logPath, "BCS weather unavailable; retaining incoming/server weather: "+weatherErr.Error())
	} else if weatherSource != "" {
		weather, _ := pedepeArgValue(weatherArgs, "--weather")
		peDePeAdapterLog(logPath, "BCS weather snapshot: "+weatherSource+" weather="+weather)
	}
	plan, err := peDePeCompanyPlan(context.Background(), cfg, packageDir, weatherArgs)
	if err != nil {
		peDePeAdapterFail(logPath, cfg.Language, localText(cfg.Language,
			"O multiplayer da empresa não ficou pronto. A viagem não será aberta como single-player para evitar um registro incorreto no BBS.\n",
			"Company multiplayer is not ready. The trip will not be opened as single-player to avoid an incorrect BBS record.\n",
			"Der Firmen-Multiplayer ist nicht bereit. Die Fahrt wird nicht als Einzelspieler gestartet, damit BBS keinen falschen Datensatz speichert.\n")+companyDirectoryErrorText(err, cfg.Language))
		return 3
	}
	freshArgs, err := peDePeFreshTripArgs(weatherArgs, cfg.Root)
	if err != nil {
		playerSupport(packageDir).fault(cfg.Language, "trip", err)
		peDePeAdapterFail(logPath, cfg.Language, "BBS fresh-trip conversion: "+err.Error())
		return 6
	}
	launchArgs := peDePeForwardArgs(freshArgs, plan, cfg.AutoStart)
	adapterExecutable, err := os.Executable()
	if err != nil {
		peDePeAdapterFail(logPath, cfg.Language, "BBS adapter path: "+err.Error())
		return 7
	}
	launchArgs, err = peDePeDriverArgs(launchArgs, filepath.Dir(adapterExecutable))
	if err != nil {
		peDePeAdapterFail(logPath, cfg.Language, "BBS driver path: "+err.Error())
		return 7
	}
	var driver *driverSync
	in := parsePeDePeNativeInvocation(launchArgs)
	nativeTrip := in.HasSchedule && in.Line != "" && in.Tour != "" && in.Trip != "" && !in.Probe && !in.Server
	if nativeTrip {
		if nativePath, ok := pedepeArgValue(launchArgs, "--driver"); ok {
			driver, err = prepareDriver(nativePath, filepath.Join(appDir(packageDir), "compat"))
			if err != nil {
				peDePeAdapterFail(logPath, cfg.Language, "BBS driver format: "+err.Error())
				return 8
			}
			for i := range launchArgs {
				if launchArgs[i] == "--driver" && i+1 < len(launchArgs) {
					launchArgs[i+1] = driver.OpenPath
				} else if strings.HasPrefix(launchArgs[i], "--driver=") {
					launchArgs[i] = "--driver=" + driver.OpenPath
				}
			}
			peDePeAdapterLog(logPath, fmt.Sprintf("driver translation: simulator=%s BBS=%s baseline stops=%d", driver.OpenPath, driver.NativePath, driver.Last.Stops[0]))
		}
	}
	peDePeAdapterLog(logPath, "adapter revision=native-live-next-trip-4-fuel outgoing argv="+fmt.Sprintf("%q", launchArgs))
	peDePeAdapterLog(logPath, fmt.Sprintf("automatic bus startup=%t; initial manual preparation when disabled", cfg.AutoStart))
	if fuel, e := peDePeSavedFuel(parsePeDePeNativeInvocation(args), cfg.Root); e == nil && fuel != nil {
		peDePeAdapterLog(logPath, fmt.Sprintf("BCS initial fuel: bus=%s variable=%s litres=%.6f; requested once by native --setvar at spawn", fuel.Bus, fuel.Field, fuel.Litres))
	}
	if plan != nil {
		peDePeAdapterLog(logPath, fmt.Sprintf("company multiplayer: %s / %s / %s", plan.CompanyID, plan.Session.ID, plan.Session.ServerURL))
	} else if cfg.Multiplayer {
		in := parsePeDePeNativeInvocation(args)
		if in.HasLANJoin || in.HasLANHost {
			peDePeAdapterLog(logPath, "incoming launch already selects native BCS multiplayer; company join was not added")
		} else {
			peDePeAdapterLog(logPath, "launch is not a complete PeDePe trip; forwarding without company multiplayer")
		}
	}

	cmd := exec.Command(real, launchArgs...)
	cmd.Dir = cfg.Root
	if root, ok := pedepeArgValue(args, "--root"); ok && filepath.IsAbs(root) {
		if info, statErr := os.Stat(root); statErr == nil && info.IsDir() {
			cmd.Dir = root
		}
	}
	if cmd.Dir == "" {
		cmd.Dir = filepath.Dir(real)
	}
	cmd.Env = os.Environ()
	if !in.Probe && !in.Server {
		hostConfig := cfg
		hostConfig.Root = cmd.Dir
		var host string
		cmd.Env, host, err = peDePePluginEnvironment(hostConfig, packageDir, cmd.Env)
		if err != nil {
			peDePeAdapterFail(logPath, cfg.Language, "BCS 32-bit plugin host: "+err.Error())
			return 9
		}
		peDePeAdapterLog(logPath, "BCS 32-bit plugin host: "+host)
	}
	var contentDir string
	var live *liveTripMonitor
	var vendorSync *liveVendorPlugin
	if plan != nil || nativeTrip {
		contentDir, err = os.MkdirTemp("", "openomsi-bbs-pedepe-")
		if err != nil {
			peDePeAdapterFail(logPath, cfg.Language, err.Error())
			return 4
		}
		defer os.RemoveAll(contentDir)
		if nativeTrip {
			source, size, pluginErr := peDePeNativePlugin(filepath.Dir(adapterExecutable), contentDir)
			if pluginErr != nil {
				peDePeAdapterFail(logPath, cfg.Language, localText(cfg.Language,
					"O plugin de telemetria nativa do BBS não foi preparado. Inicie uma nova viagem pelo BBS usando a pasta PeDePeAdapter deste pacote.\n",
					"BBS native telemetry plugin was not prepared. Start a new trip in BBS using this package's PeDePeAdapter folder.\n",
					"Das native BBS-Telemetrieplugin fehlt. Starte eine neue Fahrt in BBS mit dem PeDePeAdapter-Ordner dieses Pakets.\n")+pluginErr.Error())
				return 10
			}
			peDePeAdapterLog(logPath, fmt.Sprintf("BBS native Lua telemetry: source=%s destination=%s bytes=%d", source, filepath.Join(contentDir, "plugins", "bbs.lua"), size))
			vendorSync = &liveVendorPlugin{source: source, destination: filepath.Join(contentDir, "plugins", "bbs.lua")}
			liveCfg := cfg
			liveCfg.Root = cmd.Dir
			live, err = newLiveTripMonitor(liveCfg, in, contentDir, logPath)
			if err != nil {
				peDePeAdapterLog(logPath, "Live next-trip monitor unavailable; initial trip remains unchanged: "+err.Error())
			}
			if live != nil {
				defer live.cursor.close()
				live.in.Situation = parsePeDePeNativeInvocation(args).Situation
				if err := live.enableReceipts(driver); err != nil {
					live.log("Live trip receipts unavailable; automatic continuation protected, initial trip unchanged: " + err.Error())
				}
			}
		}
		if plan != nil {
			cmd.Env = multiplayerEnvironment(cmd.Env, contentDir, plan.BusTransfers)
		} else {
			cmd.Env = temporaryContentEnvironment(cmd.Env, contentDir)
		}
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	capturing := false
	if gameOutput, e := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); e == nil {
		capturing = true
		defer gameOutput.Close()
		cmd.Stdout = peDePeGameOutput{parent: os.Stdout, log: gameOutput}
		cmd.Stderr = peDePeGameOutput{parent: os.Stderr, log: gameOutput}
	} else {
		peDePeAdapterLog(logPath, "cannot capture real openOMSI output: "+e.Error())
	}
	peDePeAdapterLog(logPath, "forwarding to real openOMSI: "+real)
	if err := confirmCompanyServer(plan); err != nil {
		playerSupport(packageDir).fault(cfg.Language, "multiplayer", err)
		peDePeAdapterFail(logPath, cfg.Language, err.Error())
		return 8
	}
	stopDriver := make(chan struct{})
	driverStopped := make(chan struct{})
	go func() {
		defer close(driverStopped)
		if driver == nil {
			return
		}
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		lastError, telemetryError := "", ""
		repeats := 0
		flushTelemetry := func() {
			if repeats > 0 {
				peDePeAdapterLog(logPath, fmt.Sprintf("BBS telemetry: %d repeated errors", repeats))
				repeats = 0
			}
		}
		defer flushTelemetry()
		poll := func() {
			if vendorSync != nil {
				if e := vendorSync.poll(); e == nil {
					flushTelemetry()
					telemetryError = ""
				} else if e.Error() == telemetryError {
					repeats++
				} else {
					flushTelemetry()
					telemetryError = e.Error()
					peDePeAdapterLog(logPath, "BBS telemetry update: "+telemetryError)
				}
			}
			if live != nil {
				live.poll(time.Now(), driver)
			}
			changed, e := driver.poll()
			if e != nil {
				if e.Error() != lastError {
					peDePeAdapterLog(logPath, "driver translation WARN: "+e.Error())
				}
				lastError = e.Error()
			} else {
				lastError = ""
				if changed {
					peDePeAdapterLog(logPath, fmt.Sprintf("driver published: stops=%d distance=%d tickets=%d", driver.Last.Stops[0], driver.Last.Hectom, driver.Last.Tickets))
				}
			}
		}
		for {
			select {
			case <-ticker.C:
				poll()
			case <-stopDriver:
				poll()
				poll() // complete stable save made while the process exits
				return
			}
		}
	}()
	prepareOpenOMSICommand(cmd, real)
	// The BCS parent owns trip completion. Report a join failure without
	// killing the running game or abandoning the final telemetry flush.
	if st, e := os.Stat(logPath); plan != nil && capturing && e == nil {
		err = cmd.Start()
		if err == nil {
			done := make(chan struct{})
			watch := watchMultiplayerLaunch(logPath, st.Size(), plan, done)
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			select {
			case err = <-exited:
			case <-watch.Ready:
				peDePeAdapterLog(logPath, "company multiplayer world confirmed")
				err = <-exited
			case joinErr := <-watch.Errors:
				playerSupport(packageDir).fault(cfg.Language, "multiplayer", joinErr)
				peDePeAdapterFail(logPath, cfg.Language, joinErr.Error())
				err = <-exited
			}
			close(done)
		}
	} else {
		err = cmd.Run()
	}
	close(stopDriver)
	<-driverStopped
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			playerSupport(packageDir).fault(cfg.Language, "game", err)
			peDePeAdapterLog(logPath, fmt.Sprintf("real openOMSI exit code=%d", exit.ExitCode()))
			return exit.ExitCode()
		}
		playerSupport(packageDir).fault(cfg.Language, "launch", err)
		peDePeAdapterFail(logPath, cfg.Language, "openOMSI: "+err.Error())
		return 5
	}
	peDePeAdapterLog(logPath, "real openOMSI exited normally")
	return 0
}

