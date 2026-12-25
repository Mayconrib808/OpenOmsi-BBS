//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var guiUser = syscall.NewLazyDLL("user32.dll")
var guiGDI = syscall.NewLazyDLL("gdi32.dll")
var guiDialogs = syscall.NewLazyDLL("comdlg32.dll")

const (
	guiWMCommand         = 0x0111
	guiWMComplete        = 0x8001
	guiWMUpdates         = 0x8002
	guiWMServerStatus    = 0x8003
	guiWMTimer           = 0x0113
	guiWMClose           = 0x0010
	guiWMDestroy         = 0x0002
	guiWMDrawItem        = 0x002B
	guiWMColorEdit       = 0x0133
	guiWMColorStatic     = 0x0138
	guiWMColorButton     = 0x0135
	guiWMSetFont         = 0x0030
	guiWSChild           = 0x40000000
	guiWSVisible         = 0x10000000
	guiWSTabStop         = 0x00010000
	guiBMAutoCheck       = 0x0003
	guiBMSetCheck        = 0x00F1
	guiBMGetCheck        = 0x00F0
	guiIDRoot            = 101
	guiIDOpenOMSI        = 102
	guiIDProfile         = 103
	guiIDSave            = 104
	guiIDDeactivate      = 105
	guiIDStatus          = 106
	guiIDLogs            = 107
	guiIDTutorial        = 108
	guiIDHost            = 109
	guiIDCompany         = 110
	guiIDCancel          = 111
	guiIDMultiplayer     = 112
	guiIDLanguage        = 113
	guiIDUpdates         = 114
	guiIDAutoUpdates     = 115
	guiIDAutoStart       = 116
	guiIDBundledCoop     = 117
	guiIDServerStatus    = 118
	guiIDServerLamp      = 119
	guiIDServerTimer     = 120
	guiIDServerPrevious  = 121
	guiIDServerNext      = 122
	guiIDBackup          = 123
	guiIDRestore         = 124
	guiIDSupport         = 125
	guiIDServerCopyFirst = 130
)

type guiPoint struct{ X, Y int32 }
type guiRect struct{ Left, Top, Right, Bottom int32 }
type guiMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          guiPoint
	Private        uint32
}
type guiWindowClass struct {
	Size, Style                        uint32
	Procedure                          uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type guiDrawItem struct {
	Type, ID, ItemID, Action, State uint32
	Window, DC                      uintptr
	Rect                            guiRect
	Data                            uintptr
}
type guiOpenFile struct {
	Size                         uint32
	Owner, Instance              uintptr
	Filter, CustomFilter         *uint16
	MaxCustomFilter, FilterIndex uint32
	File                         *uint16
	MaxFile                      uint32
	FileTitle                    *uint16
	MaxFileTitle                 uint32
	InitialDir, Title            *uint16
	Flags                        uint32
	FileOffset, FileExtension    uint16
	DefaultExtension             *uint16
	CustomData, Hook             uintptr
	Template                     *uint16
	Reserved                     uintptr
	ReservedCount, FlagsEx       uint32
}
type guiBrowseInfo struct {
	Owner, Root        uintptr
	DisplayName, Title *uint16
	Flags              uint32
	Callback, Param    uintptr
	Image              int32
}
type guiResult struct {
	config                      Config
	status, openPath            string
	err                         error
	updateInstaller, updateHash string
}
type guiTranslation struct {
	window uintptr
	key    string
}
type setupGUI struct {
	dir                                                                          string
	config                                                                       Config
	window, root, executable, profile, player, multiplayer, status, cancelButton uintptr
	language, profileButton, guide, banner, icon, smallIcon                      uintptr
	translations                                                                 []guiTranslation
	controls                                                                     []uintptr
	background, fieldBrush, buttonBrush, accentBrush                             uintptr
	font, smallFont, titleFont, sectionFont                                      uintptr
	results                                                                      chan guiResult
	cancel                                                                       context.CancelFunc
	busy, smoke, smokeCompleted, closePending                                                  bool
	updateButton, updateStatus, automaticUpdates                                 uintptr
	backupButton, restoreButton                                                  uintptr
	autoStart                                                                    uintptr
	autoCheckUpdates                                                             bool
	updateResults                                                                chan setupUpdateResult
	updateChecking                                                               bool
	updateState                                                                  string
	updateCancel                                                                 context.CancelFunc
	availableUpdate                                                              *bridgeRelease
	serverLamp, serverLabel, serverButton                                        uintptr
	serverResults                                                                chan setupServerStatus
	serverState                                                                  setupServerStatus
	serverChecking, serverClosing                                                bool
	serverCancel                                                                 context.CancelFunc
	serverMapLabels, serverCopyButtons                                           [3]uintptr
	serverPageLabel, serverPrevious, serverNext                                  uintptr
	serverPage                                                                   int
	scrollLeft, scrollWidth, scrollTop, scrollMax                                                         int
}

// RDW_INVALIDATE | RDW_ERASE | RDW_ALLCHILDREN | RDW_UPDATENOW | RDW_FRAME.
const guiRedrawAll = 0x0585

func (g *setupGUI) scrollTo(top int) {
	g.scrollViewport(g.scrollLeft, top)
}

func (g *setupGUI) scrollViewport(left, top int) {
	left = max(0, min(left, g.scrollWidth))
	dx := g.scrollLeft - left
	g.scrollLeft = left
	if top < 0 {
		top = 0
	}
	if top > g.scrollMax {
		top = g.scrollMax
	}
	delta := g.scrollTop - top
	if delta == 0 && dx == 0 {
		return
	}
	g.scrollTop = top
	// Move every direct child, including controls initially outside the
	// viewport. ScrollWindowEx can leave fully off-screen controls unmoved.
	child, _, _ := guiUser.NewProc("GetWindow").Call(g.window, 5) // GW_CHILD
	for child != 0 {
		var bounds guiRect
		guiUser.NewProc("GetWindowRect").Call(child, uintptr(unsafe.Pointer(&bounds)))
		guiUser.NewProc("MapWindowPoints").Call(0, g.window, uintptr(unsafe.Pointer(&bounds)), 2)
		guiUser.NewProc("SetWindowPos").Call(child, 0, uintptr(int(bounds.Left)+dx), uintptr(int(bounds.Top)+delta), 0, 0, 0x001D)
		child, _, _ = guiUser.NewProc("GetWindow").Call(child, 2) // GW_HWNDNEXT
	}
	guiUser.NewProc("SetScrollPos").Call(g.window, 0, uintptr(left), 1)
	guiUser.NewProc("SetScrollPos").Call(g.window, 1, uintptr(top), 1)
	guiUser.NewProc("RedrawWindow").Call(g.window, 0, 0, guiRedrawAll)
}

func (g *setupGUI) revealFocusedControl() {
	if g.scrollMax == 0 && g.scrollWidth == 0 {
		return
	}
	focused, _, _ := guiUser.NewProc("GetFocus").Call()
	if focused == 0 {
		return
	}
	parent, _, _ := guiUser.NewProc("GetParent").Call(focused)
	if parent != g.window {
		return
	}
	var client, bounds guiRect
	guiUser.NewProc("GetClientRect").Call(g.window, uintptr(unsafe.Pointer(&client)))
	guiUser.NewProc("GetWindowRect").Call(focused, uintptr(unsafe.Pointer(&bounds)))
	guiUser.NewProc("MapWindowPoints").Call(0, g.window, uintptr(unsafe.Pointer(&bounds)), 2)
	if bounds.Left < 0 {
		g.scrollViewport(g.scrollLeft+int(bounds.Left)-8, g.scrollTop)
	} else if bounds.Right > client.Right {
		g.scrollViewport(g.scrollLeft+int(bounds.Right-client.Right)+8, g.scrollTop)
	}
	if bounds.Top < 0 {
		g.scrollTo(g.scrollTop + int(bounds.Top) - 8)
	} else if bounds.Bottom > client.Bottom {
		g.scrollTo(g.scrollTop + int(bounds.Bottom-client.Bottom) + 8)
	}
}

var activeSetupGUI *setupGUI
var guiWindowProcedure = syscall.NewCallback(setupWindowProcedure)

func guiRGB(r, g, b byte) uintptr { return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16 }
func guiText(window uintptr) string {
	n, _, _ := guiUser.NewProc("GetWindowTextLengthW").Call(window)
	if n > 32768 {
		n = 32768
	}
	text := make([]uint16, n+1)
	guiUser.NewProc("GetWindowTextW").Call(window, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))
	return syscall.UTF16ToString(text)
}
func guiSetText(window uintptr, text string) {
	guiUser.NewProc("SetWindowTextW").Call(window, uintptr(unsafe.Pointer(winPtr(text))))
}
func guiMessageBox(owner uintptr, text string, flags uintptr) uintptr {
	result, _, _ := guiUser.NewProc("MessageBoxW").Call(owner, uintptr(unsafe.Pointer(winPtr(text))), uintptr(unsafe.Pointer(winPtr("OpenOmsi - BBS "+bridgeVersion))), flags)
	return result
}
func guiFont(height int32, weight uintptr) uintptr {
	font, _, _ := guiGDI.NewProc("CreateFontW").Call(uintptr(height), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(winPtr("Segoe UI"))))
	return font
}
func (g *setupGUI) control(class, text string, x, y, width, height int, style uintptr, id int) uintptr {
	instance, _, _ := setupKernel.NewProc("GetModuleHandleW").Call(0)
	handle, _, _ := guiUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(winPtr(class))), uintptr(unsafe.Pointer(winPtr(text))), guiWSChild|guiWSVisible|style, uintptr(x), uintptr(y), uintptr(width), uintptr(height), g.window, uintptr(id), instance, 0)
	guiUser.NewProc("SendMessageW").Call(handle, guiWMSetFont, g.font, 1)
	return handle
}
func (g *setupGUI) label(text string, x, y, width, height int) uintptr {
	return g.control("STATIC", text, x, y, width, height, 0, 0)
}
func (g *setupGUI) button(text string, x, y, width, height, id int) uintptr {
	h := g.control("BUTTON", text, x, y, width, height, guiWSTabStop|0xB, id)
	g.controls = append(g.controls, h)
	return h
}
func (g *setupGUI) edit(text string, x, y, width, id int) uintptr {
	h := g.control("EDIT", text, x, y, width, 34, guiWSTabStop|0x80|0x00800000, id)
	guiUser.NewProc("SendMessageW").Call(h, 0x00C5, 32768, 0)
	g.controls = append(g.controls, h)
	return h
}
func (g *setupGUI) text(key string) string { return setupText(g.config.Language, key) }
func (g *setupGUI) translatedLabel(key string, x, y, width, height int) uintptr {
	h := g.label(g.text(key), x, y, width, height)
	g.translations = append(g.translations, guiTranslation{h, key})
	return h
}
func (g *setupGUI) heading(key string, x, y, width int) {
	h := g.translatedLabel(key, x, y, width, 26)
	guiUser.NewProc("SendMessageW").Call(h, guiWMSetFont, g.sectionFont, 1)
}
func (g *setupGUI) translatedButton(key string, x, y, width, height, id int) uintptr {
	h := g.button(g.text(key), x, y, width, height, id)
	g.translations = append(g.translations, guiTranslation{h, key})
	return h
}
func (g *setupGUI) multiplayerChecked() bool {
	checked, _, _ := guiUser.NewProc("SendMessageW").Call(g.multiplayer, guiBMGetCheck, 0, 0)
	return checked == 1
}
func (g *setupGUI) updateMultiplayerControls() {
	checked := g.multiplayerChecked()
	enabled := uintptr(0)
	if checked && !g.busy {
		enabled = 1
	}
	for _, h := range []uintptr{g.profile, g.player, g.profileButton} {
		guiUser.NewProc("EnableWindow").Call(h, enabled)
	}
	key := "optional"
	if checked {
		key = "profile_hint"
	}
	guiSetText(g.guide, g.text(key))
}
func (g *setupGUI) applyLanguage() {
	for _, item := range g.translations {
		guiSetText(item.window, g.text(item.key))
	}
	g.updateMultiplayerControls()
	g.renderUpdateState()
	g.renderServerStatus()
	current := guiText(g.status)
	for _, lang := range setupLanguages {
		if current == "" || current == setupText(lang, "ready") {
			guiSetText(g.status, g.text("ready"))
			break
		}
	}
	guiUser.NewProc("RedrawWindow").Call(g.window, 0, 0, guiRedrawAll)
}
func (g *setupGUI) populate() {
	guiSetText(g.root, g.config.Root)
	guiSetText(g.executable, g.config.OpenOMSI)
	guiSetText(g.profile, setupFormProfileSource(g.config))
	guiSetText(g.player, g.config.PlayerName)
	checked := uintptr(0)
	if g.config.Multiplayer {
		checked = 1
	}
	guiUser.NewProc("SendMessageW").Call(g.multiplayer, guiBMSetCheck, checked, 0)
	checked = 0
	if g.config.AutoStart {
		checked = 1
	}
	guiUser.NewProc("SendMessageW").Call(g.autoStart, guiBMSetCheck, checked, 0)
	guiUser.NewProc("SendMessageW").Call(g.language, 0x014E, uintptr(setupLanguageIndex(g.config.Language)), 0)
	g.applyLanguage()
}
func (g *setupGUI) createControls() {
	// The banner is only artwork; branding and localized information stay
	// native text so they remain sharp, readable and accessible.
	title := g.label("OpenOmsi + BBS", 34, 22, 360, 37)
	guiUser.NewProc("SendMessageW").Call(title, guiWMSetFont, g.titleFont, 1)
	version := g.label("v"+bridgeVersion, 35, 65, 286, 23)
	guiUser.NewProc("SendMessageW").Call(version, guiWMSetFont, g.sectionFont, 1)
	g.translatedLabel("intro", 35, 94, 320, 44)
	g.translatedLabel("language", 386, 58, 172, 23)
	g.language = g.control("COMBOBOX", "", 386, 85, 172, 240, guiWSTabStop|0x0003|0x00200000, guiIDLanguage)
	g.controls = append(g.controls, g.language)
	header := g.control("STATIC", "", 570, 24, 354, 112, 0x000E, 0)
	guiUser.NewProc("SendMessageW").Call(header, 0x0172, 0, g.banner)
	for _, name := range setupLanguageNames {
		guiUser.NewProc("SendMessageW").Call(g.language, 0x0143, 0, uintptr(unsafe.Pointer(winPtr(name))))
	}
	g.heading("games", 34, 153, 860)
	g.translatedLabel("root", 34, 187, 740, 25)
	g.root = g.edit(g.config.Root, 34, 213, 705, 201)
	g.translatedButton("folder", 754, 213, 170, 34, guiIDRoot)
	g.translatedLabel("executable", 34, 260, 740, 25)
	g.executable = g.edit(g.config.OpenOMSI, 34, 286, 460, 202)
	g.translatedButton("file", 510, 286, 170, 34, guiIDOpenOMSI)
	g.translatedButton("bundled_coop", 694, 286, 230, 34, guiIDBundledCoop)
	g.heading("company", 34, 342, 445)
	g.multiplayer = g.control("BUTTON", g.text("enable"), 510, 340, 414, 30, guiWSTabStop|guiBMAutoCheck, guiIDMultiplayer)
	g.translations = append(g.translations, guiTranslation{g.multiplayer, "enable"})
	g.controls = append(g.controls, g.multiplayer)
	syscall.NewLazyDLL("uxtheme.dll").NewProc("SetWindowTheme").Call(g.multiplayer, uintptr(unsafe.Pointer(winPtr(""))), uintptr(unsafe.Pointer(winPtr(""))))
	g.translatedLabel("profile", 34, 376, 740, 25)
	g.profile = g.edit(setupFormProfileSource(g.config), 34, 402, 705, 203)
	g.profileButton = g.translatedButton("file", 754, 402, 170, 34, guiIDProfile)
	g.translatedLabel("player", 34, 446, 880, 25)
	g.player = g.edit(g.config.PlayerName, 34, 472, 420, 204)
	guiUser.NewProc("SendMessageW").Call(g.player, 0x00C5, 32, 0)
	g.guide = g.label("", 34, 510, 420, 42)
	guiUser.NewProc("SendMessageW").Call(g.guide, guiWMSetFont, g.smallFont, 1)
	g.autoStart = g.control("BUTTON", g.text("autostart"), 480, 505, 444, 26, guiWSTabStop|guiBMAutoCheck, guiIDAutoStart)
	g.translations = append(g.translations, guiTranslation{g.autoStart, "autostart"})
	g.controls = append(g.controls, g.autoStart)
	syscall.NewLazyDLL("uxtheme.dll").NewProc("SetWindowTheme").Call(g.autoStart, uintptr(unsafe.Pointer(winPtr(""))), uintptr(unsafe.Pointer(winPtr(""))))
	hint := g.translatedLabel("autostart_hint", 480, 532, 444, 18)
	guiUser.NewProc("SendMessageW").Call(hint, guiWMSetFont, g.smallFont, 1)
	g.translatedButton("save", 34, 562, 260, 46, guiIDSave)
	g.translatedButton("deactivate", 310, 562, 194, 46, guiIDDeactivate)
	g.translatedButton("status", 520, 562, 194, 46, guiIDStatus)
	g.cancelButton = g.translatedButton("cancel", 730, 562, 194, 46, guiIDCancel)
	guiUser.NewProc("EnableWindow").Call(g.cancelButton, 0)
	g.status = g.label(g.text("ready"), 34, 620, 666, 34)
	guiUser.NewProc("SendMessageW").Call(g.status, guiWMSetFont, g.smallFont, 1)
	g.automaticUpdates = g.control("BUTTON", g.text("updates_automatic"), 480, 472, 444, 32, guiWSTabStop|guiBMAutoCheck, guiIDAutoUpdates)
	g.translations = append(g.translations, guiTranslation{g.automaticUpdates, "updates_automatic"})
	g.controls = append(g.controls, g.automaticUpdates)
	syscall.NewLazyDLL("uxtheme.dll").NewProc("SetWindowTheme").Call(g.automaticUpdates, uintptr(unsafe.Pointer(winPtr(""))), uintptr(unsafe.Pointer(winPtr(""))))
	if g.autoCheckUpdates {
		guiUser.NewProc("SendMessageW").Call(g.automaticUpdates, guiBMSetCheck, 1, 0)
	}
	g.updateButton = g.translatedButton("updates_check", 716, 620, 208, 36, guiIDUpdates)
	g.backupButton = g.translatedButton("coop_backup", 34, 658, 250, 30, guiIDBackup)
	g.restoreButton = g.translatedButton("coop_restore", 300, 658, 250, 30, guiIDRestore)
	g.translatedButton("support", 564, 658, 138, 30, guiIDSupport)
	g.updateStatus = g.label(g.text("updates_checking"), 716, 658, 208, 30)
	guiUser.NewProc("SendMessageW").Call(g.updateStatus, guiWMSetFont, g.smallFont, 1)
	g.serverLamp = g.control("STATIC", "", 34, 697, 24, 28, 0x000D, guiIDServerLamp)
	g.serverLabel = g.label("", 66, 700, 500, 32)
	g.serverButton = g.translatedButton("server_check", 584, 696, 340, 36, guiIDServerStatus)
	for i := range g.serverMapLabels {
		y := 742 + i*28
		g.serverMapLabels[i] = g.label("", 34, y+2, 640, 24)
		g.serverCopyButtons[i] = g.button(g.text("server_copy"), 690, y, 150, 25, guiIDServerCopyFirst+i)
	}
	g.serverPrevious = g.button("‹", 860, 742, 64, 25, guiIDServerPrevious)
	g.serverNext = g.button("›", 860, 770, 64, 25, guiIDServerNext)
	g.serverPageLabel = g.label("", 860, 800, 64, 24)
	g.translatedButton("logs", 34, 842, 194, 36, guiIDLogs)
	g.translatedButton("tutorial", 244, 842, 194, 36, guiIDTutorial)
	g.translatedButton("host", 454, 842, 224, 36, guiIDHost)
	g.translatedButton("admin", 694, 842, 230, 36, guiIDCompany)
	g.populate()
}
func (g *setupGUI) busyState(busy bool) {
	g.busy = busy
	for _, h := range g.controls {
		enabled := uintptr(1)
		if busy {
			enabled = 0
		}
		guiUser.NewProc("EnableWindow").Call(h, enabled)
	}
	enabled := uintptr(0)
	if busy {
		enabled = 1
	}
	guiUser.NewProc("EnableWindow").Call(g.cancelButton, enabled)
	g.updateMultiplayerControls()
	if g.updateChecking {
		guiUser.NewProc("EnableWindow").Call(g.updateButton, 0)
	}
}
func (g *setupGUI) work(status string, task func(context.Context) guiResult) {
	g.workFor("",status,task)
}
func (g *setupGUI) workFor(stage,status string, task func(context.Context) guiResult) {
	if g.busy {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	g.cancel = cancel
	g.busyState(true)
	guiSetText(g.status, status)
	go func() {
		result := task(ctx)
		if stage!="" && result.err!=nil && !g.smoke && ctx.Err()==nil {
			d:=playerSupport(g.dir)
			d.fault(g.config.Language,stage,result.err)
			go d.flushFaults(context.Background())
		}
		g.results <- result
		guiUser.NewProc("PostMessageW").Call(g.window, guiWMComplete, 0, 0)
	}()
}
func (g *setupGUI) finish() {
	result := <-g.results
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	g.busyState(false)
	if g.closePending && (result.updateInstaller == "" || result.err != nil) {
		g.closePending = false
		if result.err == nil || errors.Is(result.err, context.Canceled) {
			guiUser.NewProc("PostMessageW").Call(g.window, guiWMClose, 0, 0)
			return
		}
	}
	if errors.Is(result.err, context.Canceled) {
		guiSetText(g.status, g.text("cancelled"))
		return
	}
	if result.err != nil {
		logSetup(g.dir, "graphical-setup", result.err)
		detail := companyDirectoryErrorText(result.err, g.config.Language)
		guiSetText(g.status, g.text("failed")+detail)
		guiMessageBox(g.window, detail, 0x10)
		return
	}
	if result.config.Root != "" {
		g.config = result.config
		g.populate()
	}
	guiSetText(g.status, result.status)
	if result.updateInstaller != "" {
		// Download, validation and startup acknowledgement ran in the worker.
		// Keep the UI responsive and the update button disabled until ready.
		logSetup(g.dir, "update-handoff-acknowledged", nil)
		guiUser.NewProc("DestroyWindow").Call(g.window)
		// The child updater has started and verified its download. Finish this
		// process now: closing only the window can leave COM/UI teardown alive
		// long enough to block replacement of Setup.exe. All work has completed;
		// Windows releases the remaining UI resources when this process exits.
		os.Exit(0)
		return
	}
	if result.openPath != "" {
		_ = openDocument(result.openPath)
	}
	if g.smoke {
		g.smokeCompleted = true
	}
}
func (g *setupGUI) formConfig() (Config, error) {
	checked, _, _ := guiUser.NewProc("SendMessageW").Call(g.multiplayer, guiBMGetCheck, 0, 0)
	c, err := setupFormConfig(g.config, guiText(g.root), guiText(g.executable), guiText(g.player), checked == 1)
	if err == nil {
		checked, _, _ = guiUser.NewProc("SendMessageW").Call(g.autoStart, guiBMGetCheck, 0, 0)
		c.AutoStart = checked == 1
	}
	return c, err
}
func (g *setupGUI) saveAndActivate() {
	c, err := g.formConfig()
	if err != nil {
		guiMessageBox(g.window, err.Error(), 0x10)
		return
	}
	source := strings.TrimSpace(guiText(g.profile))
	if c.Multiplayer && source == "" {
		guiMessageBox(g.window, g.text("need_profile"), 0x10)
		return
	}
	g.workFor("activation",g.text("checking_games"), func(ctx context.Context) (result guiResult) {
		if err := setupChangesAllowed(g.config.Language); err != nil {
			return guiResult{err: err}
		}
		if err := validateConfig(c, g.dir); err != nil {
			return guiResult{err: err}
		}
		if _, err := checkOpenOMSICompatibility(c.OpenOMSI, false, c.Multiplayer); err != nil {
			return guiResult{err: fmt.Errorf(g.text("incompatible"), err)}
		}
		if _, err := verifyPackageForActivationContext(ctx, g.dir); err != nil {
			if ctx.Err() != nil { return guiResult{err: ctx.Err()} }
			return guiResult{err: fmt.Errorf(g.text("package"), err)}
		}
		if c.Multiplayer {
			var err error
			c, _, err = enrollCompany(ctx, g.dir, source, c.PlayerName, c)
			if err != nil {
				return guiResult{err: err}
			}
		}
		if err := ctx.Err(); err != nil {
			return guiResult{err: err}
		}
		undo, saveErr := beginConfigSave(g.dir, c)
		if saveErr != nil { return guiResult{err: saveErr} }
		defer func() {
			if result.err != nil {
				if rollbackErr := undo(); rollbackErr != nil {
					// Do not silently dismiss a failed rollback as a cancellation.
					result.err = fmt.Errorf("%v\r\n%w", result.err, rollbackErr)
				}
			}
		}()
		if err := ctx.Err(); err != nil { return guiResult{err: err} }
		jar, selectionErr := selectedNativeJar(g.dir, c)
		if selectionErr != nil { return guiResult{err: selectionErr} }
		if jar != "" {
			err := prepareVerifiedNativeTrip(g.dir, c)
			if errors.Is(err, os.ErrPermission) && !isElevated() && ctx.Err() == nil {
				err = elevateSetup("native-prepare", c.Language)
			}
			if err != nil { return guiResult{err: err} }
			status, checkErr := setupCurrentState(g.dir, c, newWindowsRegistry())
			if checkErr != nil {
				// The native activation has already committed. Keep its settings.
				logSetup(g.dir, "native-status", checkErr)
				status = g.text("failed") + checkErr.Error()
			}
			return guiResult{config: c, status: status}
		}
		var err error
		if isElevated() {
			err = adminAction(g.dir, "activate")
		} else {
			err = elevateSetup("activate", c.Language)
		}
		if err != nil {
			return guiResult{config: c, err: err}
		}
		status := g.text("activated")
		if c.Multiplayer {
			status += g.text("server_required")
		}
		return guiResult{config: c, status: status}
	})
}
func setupChangesAllowed(language ...string) error {
	lang := "pt"
	if len(language) > 0 {
		lang = language[0]
	}
	running, err := gamesRunning()
	if err != nil {
		return err
	}
	if running {
		return fmt.Errorf("%s", setupText(lang, "close_games"))
	}
	return nil
}

func (g *setupGUI) command(id int) {
	if id == guiIDServerStatus {
		g.checkServerStatus()
		return
	}
	if id >= guiIDServerCopyFirst && id < guiIDServerCopyFirst+len(g.serverCopyButtons) {
		g.copyServerLink(id - guiIDServerCopyFirst)
		return
	}
	if id == guiIDServerPrevious {
		g.serverPage--
		g.renderServerStatus()
		return
	}
	if id == guiIDServerNext {
		g.serverPage++
		g.renderServerStatus()
		return
	}
	if id == guiIDCancel && g.busy {
		g.cancel()
		guiSetText(g.status, g.text("cancelling"))
		guiUser.NewProc("EnableWindow").Call(g.cancelButton, 0)
		return
	}
	if g.busy {
		return
	}
	switch id {
	case guiIDSupport:
		if err := g.openSupport(); err != nil { guiMessageBox(g.window,err.Error(),0x10) }
	case guiIDLanguage:
		index, _, _ := guiUser.NewProc("SendMessageW").Call(g.language, 0x0147, 0, 0)
		if index < uintptr(len(setupLanguages)) {
			g.config.Language = setupLanguages[index]
			g.applyLanguage()
		}
	case guiIDMultiplayer:
		g.updateMultiplayerControls()
	case guiIDRoot:
		if path, err := g.pickFolder(); err != nil {
			guiMessageBox(g.window, err.Error(), 0x10)
		} else if path != "" {
			guiSetText(g.root, path)
		}
	case guiIDOpenOMSI:
		if path, err := g.pickFile(g.text("pick_executable"), g.text("executable_filter")); err != nil {
			guiMessageBox(g.window, err.Error(), 0x10)
		} else if path != "" {
			guiSetText(g.executable, path)
		}
	case guiIDBundledCoop:
		if path := bundledCoopExecutable(g.dir); path != "" {
			guiSetText(g.executable, path)
			guiSetText(g.status, g.text("bundled_coop_selected"))
		} else {
			guiMessageBox(g.window, g.text("bundled_coop_missing"), 0x10)
		}
	case guiIDProfile:
		if path, err := g.pickFile(g.text("pick_profile"), g.text("profile_filter")); err != nil {
			guiMessageBox(g.window, err.Error(), 0x10)
		} else if path != "" {
			guiSetText(g.profile, path)
			guiUser.NewProc("SendMessageW").Call(g.multiplayer, guiBMSetCheck, 1, 0)
			g.updateMultiplayerControls()
		}
	case guiIDSave:
		g.saveAndActivate()
	case guiIDAutoUpdates:
		checked, _, _ := guiUser.NewProc("SendMessageW").Call(g.automaticUpdates, guiBMGetCheck, 0, 0)
		enabled := checked == 1
		if err := saveSetupAutomaticUpdates(g.dir, enabled); err != nil {
			old := uintptr(0)
			if g.autoCheckUpdates {
				old = 1
			}
			guiUser.NewProc("SendMessageW").Call(g.automaticUpdates, guiBMSetCheck, old, 0)
			guiMessageBox(g.window, err.Error(), 0x10)
			return
		}
		g.autoCheckUpdates = enabled
	case guiIDBackup:
		g.coopBackupCommand(false)
	case guiIDRestore:
		g.coopBackupCommand(true)
	case guiIDUpdates:
		g.updateCommand()
	case guiIDDeactivate:
		if guiMessageBox(g.window, g.text("confirm_deactivate"), 0x24) != 6 {
			return
		}
		g.work(g.text("deactivating"), func(ctx context.Context) guiResult {
			if err := setupChangesAllowed(g.config.Language); err != nil {
				return guiResult{err: err}
			}
			if err := ctx.Err(); err != nil { return guiResult{err: err} }
			var err error
			if isElevated() {
				err = adminAction(g.dir, "deactivate")
			} else {
				err = elevateSetup("deactivate", g.config.Language)
			}
			return guiResult{err: err, status: g.text("deactivated")}
		})
	case guiIDStatus:
		c, readErr := readInstallationSettings(g.dir, false)
		if readErr != nil {
			guiMessageBox(g.window, readErr.Error(), 0x10)
			return
		}
		c.Language = g.config.Language
		g.work(g.text("checking_status"), func(ctx context.Context) guiResult {
			if err := ctx.Err(); err != nil { return guiResult{err: err} }
			if !setupRuntimePresent(g.dir, c) {
				return guiResult{status: g.text("repair_needed")}
			}
			status, err := setupCurrentState(g.dir, c, newWindowsRegistry())
			return guiResult{status: status, err: err}
		})
	case guiIDLogs:
		if guiMessageBox(g.window, g.text("confirm_logs"), 0x24) != 6 {
			return
		}
		c, readErr := readInstallationSettings(g.dir, false)
		if readErr != nil {
			guiMessageBox(g.window, readErr.Error(), 0x10)
			return
		}
		c.Language = g.config.Language
		g.work(g.text("collecting"), func(ctx context.Context) guiResult {
			path, err := collectLogsContext(ctx, g.dir, c)
			return guiResult{err: err, status: g.text("zip_created") + path, openPath: filepath.Dir(path)}
		})
	case guiIDTutorial:
		if err := openDocument(filepath.Join(g.dir, "TUTORIAL.html")); err != nil {
			guiMessageBox(g.window, err.Error(), 0x10)
		}
	case guiIDHost, guiIDCompany:
		if err := openDocument(preferredHostAgentExecutable(g.dir)); err != nil {
			guiMessageBox(g.window, err.Error(), 0x10)
		}
	}
}
func (g *setupGUI) pickFile(title, filter string) (string, error) {
	buffer := make([]uint16, 32768)
	filterText := append(utf16.Encode([]rune(filter)), 0)
	info := guiOpenFile{Owner: g.window, Filter: &filterText[0], FilterIndex: 1, File: &buffer[0], MaxFile: uint32(len(buffer)), Title: winPtr(title), Flags: 0x00001000 | 0x00000800 | 0x00000008 | 0x00080000}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := guiDialogs.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&info)))
	if ok != 0 {
		return syscall.UTF16ToString(buffer), nil
	}
	err, _, _ := guiDialogs.NewProc("CommDlgExtendedError").Call()
	if err != 0 {
		return "", fmt.Errorf(g.text("file_dialog_error"), err)
	}
	return "", nil
}
func (g *setupGUI) pickFolder() (string, error) {
	display := make([]uint16, 260)
	info := guiBrowseInfo{Owner: g.window, DisplayName: &display[0], Title: winPtr(g.text("pick_folder")), Flags: 0x0001 | 0x0040}
	pidl, _, _ := setupShell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&info)))
	if pidl == 0 {
		return "", nil
	}
	defer syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree").Call(pidl)
	buffer := make([]uint16, 32768)
	ok, _, _ := setupShell.NewProc("SHGetPathFromIDListEx").Call(pidl, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0)
	if ok == 0 {
		return "", fmt.Errorf("%s", g.text("local_folder"))
	}
	return syscall.UTF16ToString(buffer), nil
}
func setupWindowProcedure(window uintptr, message uint32, wparam, lparam uintptr) uintptr {
	g := activeSetupGUI
	if g == nil {
		result, _, _ := guiUser.NewProc("DefWindowProcW").Call(window, uintptr(message), wparam, lparam)
		return result
	}
	switch message {
	case 0x0114, 0x0115: // WM_HSCROLL, WM_VSCROLL
		top, limit := g.scrollTop, g.scrollMax
		if message == 0x0114 { top, limit = g.scrollLeft, g.scrollWidth }
		switch wparam & 0xFFFF {
		case 0:
			top -= 28
		case 1:
			top += 28
		case 2:
			top -= 160
		case 3:
			top += 160
		case 4, 5:
			top = int((wparam >> 16) & 0xFFFF)
		case 6:
			top = 0
		case 7:
			top = limit
		}
		if message == 0x0114 {
			g.scrollViewport(top, g.scrollTop)
		} else {
			g.scrollTo(top)
		}
		return 0
	case 0x020A: // WM_MOUSEWHEEL
		g.scrollTo(g.scrollTop - int(int16(wparam>>16))*84/120)
		return 0
	case guiWMCommand:
		if int(wparam&0xFFFF) == guiIDLanguage && (wparam>>16)&0xFFFF != 1 {
			return 0
		}
		g.command(int(wparam & 0xFFFF))
		return 0
	case guiWMComplete:
		g.finish()
		return 0
	case guiWMTimer:
		if wparam == guiIDServerTimer {
			g.checkServerStatus()
			return 0
		}
	case guiWMServerStatus:
		g.finishServerStatus()
		return 0
	case guiWMUpdates:
		g.finishUpdateCheck()
		return 0
	case guiWMColorEdit, guiWMColorStatic, guiWMColorButton:
		guiGDI.NewProc("SetTextColor").Call(wparam, guiRGB(237, 240, 243))
		color, brush := guiRGB(22, 25, 30), g.background
		if message == guiWMColorEdit {
			color, brush = guiRGB(35, 40, 48), g.fieldBrush
		}
		guiGDI.NewProc("SetBkColor").Call(wparam, color)
		return brush
	case guiWMDrawItem:
		item := (*guiDrawItem)(unsafe.Pointer(lparam))
		if item.ID == guiIDServerLamp {
			g.drawServerLamp(item)
			return 1
		}
		g.drawSetupButton(item, item.ID == guiIDSave)
		return 1
	case guiWMClose:
		if g.busy {
			g.closePending = true
			g.command(guiIDCancel)
			return 0
		}
		guiUser.NewProc("DestroyWindow").Call(window)
		if !g.smoke {
			// An idle GUI closed by the user or updater must not leave an
			// invisible Setup process holding its executable open.
			os.Exit(0)
		}
		return 0
	case guiWMDestroy:
		g.serverClosing = true
		guiUser.NewProc("KillTimer").Call(window, guiIDServerTimer)
		if g.serverCancel != nil {
			g.serverCancel()
		}
		if g.updateCancel != nil {
			g.updateCancel()
		}
		guiUser.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	result, _, _ := guiUser.NewProc("DefWindowProcW").Call(window, uintptr(message), wparam, lparam)
	return result
}
func runSetupGUI(dir string, smoke bool) error {
	ole := syscall.NewLazyDLL("ole32.dll")
	initialized, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(initialized) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
	}
	// Keep the entire form accessible on smaller desktops as well as at high DPI.
	guiUser.NewProc("SetProcessDPIAware").Call()
	saved, readErr := readInstalledConfigChecked(dir)
	g := &setupGUI{dir: dir, config: saved, results: make(chan guiResult, 1), updateResults: make(chan setupUpdateResult, 1), serverResults: make(chan setupServerStatus, 1), smoke: smoke}
	g.config.Language = initialSetupLanguage(g.config)
	if g.config.OpenOMSI == "" {
		g.config.OpenOMSI = bundledCoopExecutable(dir)
	}
	activeSetupGUI = g
	defer func() { activeSetupGUI = nil }()
	g.background, _, _ = guiGDI.NewProc("CreateSolidBrush").Call(guiRGB(22, 25, 30))
	g.fieldBrush, _, _ = guiGDI.NewProc("CreateSolidBrush").Call(guiRGB(35, 40, 48))
	g.buttonBrush, _, _ = guiGDI.NewProc("CreateSolidBrush").Call(guiRGB(46, 51, 60))
	g.accentBrush, _, _ = guiGDI.NewProc("CreateSolidBrush").Call(guiRGB(239, 179, 99))
	g.font, g.smallFont, g.titleFont, g.sectionFont = guiFont(18, 400), guiFont(16, 400), guiFont(31, 700), guiFont(20, 600)
	defer func() {
		for _, object := range []uintptr{g.background, g.fieldBrush, g.buttonBrush, g.accentBrush, g.font, g.smallFont, g.titleFont, g.sectionFont} {
			if object != 0 {
				guiGDI.NewProc("DeleteObject").Call(object)
			}
		}
	}()
	instance, _, _ := setupKernel.NewProc("GetModuleHandleW").Call(0)
	g.icon, _, _ = guiUser.NewProc("LoadImageW").Call(instance, 101, 1, 32, 32, 0)
	g.smallIcon, _, _ = guiUser.NewProc("LoadImageW").Call(instance, 101, 1, 16, 16, 0)
	g.banner, _, _ = guiUser.NewProc("LoadImageW").Call(instance, 201, 0, 0, 0, 0x2000)
	if g.icon == 0 || g.smallIcon == 0 || g.banner == 0 {
		return fmt.Errorf("Setup branding resources are missing; rebuild the complete package")
	}
	defer guiUser.NewProc("DestroyIcon").Call(g.icon)
	defer guiUser.NewProc("DestroyIcon").Call(g.smallIcon)
	defer guiGDI.NewProc("DeleteObject").Call(g.banner)
	cursor, _, _ := guiUser.NewProc("LoadCursorW").Call(0, 32512)
	class := guiWindowClass{Procedure: guiWindowProcedure, Instance: instance, Icon: g.icon, SmallIcon: g.smallIcon, Cursor: cursor, Background: g.background, Name: winPtr("OpenOmsiBBSSetup")}
	class.Size = uint32(unsafe.Sizeof(class))
	registered, _, err := guiUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	if registered == 0 {
		return fmt.Errorf("Não foi possível criar a interface: %v", err)
	}
	defer guiUser.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(class.Name)), instance)
	style := uintptr(0x00C00000 | 0x00080000 | 0x00020000 | 0x02000000)
	rect := guiRect{Right: 960, Bottom: 894}
	guiUser.NewProc("AdjustWindowRectEx").Call(uintptr(unsafe.Pointer(&rect)), style, 0, 0)
	width, height := int(rect.Right-rect.Left), int(rect.Bottom-rect.Top)
	screenWidth, _, _ := guiUser.NewProc("GetSystemMetrics").Call(0)
	screenHeight, _, _ := guiUser.NewProc("GetSystemMetrics").Call(1)
	workArea := guiRect{Right: int32(screenWidth), Bottom: int32(screenHeight)}
	guiUser.NewProc("SystemParametersInfoW").Call(0x0030, 0, uintptr(unsafe.Pointer(&workArea)), 0)
	available := int(workArea.Bottom-workArea.Top) - 16
	if height > available && available > 300 {
		g.scrollMax = height - available
		height = available
		style |= 0x00200000 // WS_VSCROLL
		width += 18
	}
	if maxWidth := int(workArea.Right-workArea.Left)-16; width > maxWidth && maxWidth > 300 {
		style |= 0x00100000 // WS_HSCROLL
		g.scrollWidth = width - maxWidth
		width = maxWidth
		if g.scrollMax == 0 {
			height += 20
			if height > available {
				height = available
				style |= 0x00200000
				g.scrollMax = 1
			}
		}
	}
	x, y := int(workArea.Left)+(int(workArea.Right-workArea.Left)-width)/2, int(workArea.Top)+(int(workArea.Bottom-workArea.Top)-height)/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	g.window, _, err = guiUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class.Name)), uintptr(unsafe.Pointer(winPtr("OpenOmsi - BBS "+bridgeVersion))), style, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, instance, 0)
	if g.window == 0 {
		return fmt.Errorf("Não foi possível abrir a janela: %v", err)
	}
	if proc := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute"); proc.Find() == nil {
		dark := uint32(1)
		proc.Call(g.window, 20, uintptr(unsafe.Pointer(&dark)), 4)
	}
	g.autoCheckUpdates = readSetupAutomaticUpdates(g.dir)
	g.createControls()
	if readErr != nil && !smoke {
		guiSetText(g.status, g.text("config_error")+" "+readErr.Error())
		guiMessageBox(g.window, guiText(g.status), 0x30)
	}
	if g.scrollWidth > 0 {
		var client guiRect
		guiUser.NewProc("GetClientRect").Call(g.window, uintptr(unsafe.Pointer(&client)))
		g.scrollWidth = max(0, 960-int(client.Right))
		guiUser.NewProc("SetScrollRange").Call(g.window, 0, 0, uintptr(g.scrollWidth), 1)
	}
	if g.scrollMax > 0 {
		var client guiRect
		guiUser.NewProc("GetClientRect").Call(g.window, uintptr(unsafe.Pointer(&client)))
		g.scrollMax = max(0, 894-int(client.Bottom))
		guiUser.NewProc("SetScrollRange").Call(g.window, 1, 0, uintptr(g.scrollMax), 1)
	}
	if g.language == 0 || g.multiplayer == 0 || g.autoStart == 0 || g.root == 0 || g.executable == 0 || g.profile == 0 || g.player == 0 || g.status == 0 {
		guiUser.NewProc("DestroyWindow").Call(g.window)
		return fmt.Errorf("Falha ao criar os campos da interface.")
	}
	if !smoke {
		// Capture the verified custom build after an update reopens Setup. A later
		// stock updater cannot overwrite this version's known-good snapshot.
		go func() {
			cache, e := os.UserCacheDir()
			if e != nil {
				return
			}
			backup := filepath.Join(cache, "OpenOmsi-BBS", "Backups", "Coop-"+bridgeVersion+"-"+bundledCoopDistribution.SHA256+".zip")
			if validateCoopBackup(context.Background(), backup, coopBackupSpec(bundledCoopDistribution), "", nil) == nil {
				return
			}
			release, e := acquireBridgeUpdateLock(dir)
			if e != nil { return }
			defer release()
			if e = createCoopBackup(dir, backup, bundledCoopDistribution); e != nil {
				logSetup(dir, "coop-backup", e)
			}
		}()
	}
	if smoke {
		if g.backupButton == 0 || g.restoreButton == 0 {
			return fmt.Errorf("backup controls were not created")
		}
		for _, busy := range []bool{true, false} {
			g.busyState(busy)
			for _, button := range []uintptr{g.backupButton, g.restoreButton} {
				enabled, _, _ := guiUser.NewProc("IsWindowEnabled").Call(button)
				if (enabled != 0) == busy {
					return fmt.Errorf("backup control busy state is incorrect")
				}
			}
		}
		if bundled := bundledCoopExecutable(g.dir); bundled != "" {
			previous := g.config.OpenOMSI
			g.command(guiIDBundledCoop)
			if guiText(g.executable) != bundled || g.config.OpenOMSI != previous {
				guiUser.NewProc("DestroyWindow").Call(g.window)
				return fmt.Errorf("bundled Coop button must select the real game without saving preferences")
			}
		}
		guiSetText(g.root, `C:\Smoke\OMSI 2`)
		guiSetText(g.executable, `C:\Smoke\openomsi.exe`)
		guiSetText(g.player, "SmokeTest")
		guiSetText(g.status, "Persistent diagnostic")
		guiUser.NewProc("SendMessageW").Call(g.autoStart, guiBMSetCheck, 0, 0)
		for i, lang := range setupLanguages {
			guiUser.NewProc("SendMessageW").Call(g.language, 0x014E, uintptr(i), 0)
			g.command(guiIDLanguage)
			if guiText(g.status) != "Persistent diagnostic" { return fmt.Errorf("changing language discarded a diagnostic") }
			if g.config.Language != lang || guiText(g.root) != `C:\Smoke\OMSI 2` || guiText(g.player) != "SmokeTest" {
				guiUser.NewProc("DestroyWindow").Call(g.window)
				return fmt.Errorf("GUI language switch lost the form")
			}
			form, err := g.formConfig()
			if err != nil || form.AutoStart {
				guiUser.NewProc("DestroyWindow").Call(g.window)
				return fmt.Errorf("GUI language switch lost manual startup preference: %v", err)
			}
			for _, item := range g.translations {
				if guiText(item.window) != setupText(lang, item.key) {
					guiUser.NewProc("DestroyWindow").Call(g.window)
					return fmt.Errorf("GUI translation missing: %s/%s", lang, item.key)
				}
			}
			if previews := os.Getenv("BRIDGE_SETUP_PREVIEWS"); previews != "" {
				guiUser.NewProc("ShowWindow").Call(g.window, 1)
				guiUser.NewProc("RedrawWindow").Call(g.window, 0, 0, guiRedrawAll)
				if err := captureSetupPreview(g.window, filepath.Join(previews, "setup-"+lang+".png")); err != nil {
					guiUser.NewProc("DestroyWindow").Call(g.window)
					return err
				}
				if g.scrollMax > 0 {
					g.scrollTo(g.scrollMax)
					var client, footer guiRect
					guiUser.NewProc("GetClientRect").Call(g.window, uintptr(unsafe.Pointer(&client)))
					for _, id := range []int{guiIDLogs, guiIDTutorial, guiIDHost, guiIDCompany} {
						button, _, _ := guiUser.NewProc("GetDlgItem").Call(g.window, uintptr(id))
						guiUser.NewProc("GetWindowRect").Call(button, uintptr(unsafe.Pointer(&footer)))
						guiUser.NewProc("MapWindowPoints").Call(0, g.window, uintptr(unsafe.Pointer(&footer)), 2)
						if button == 0 || footer.Top < 0 || footer.Bottom > client.Bottom || footer.Right > client.Right {
							return fmt.Errorf("Setup footer control %d is clipped after scrolling: %s", id, lang)
						}
					}
					if err := captureSetupPreview(g.window, filepath.Join(previews, "setup-footer-"+lang+".png")); err != nil {
						return err
					}
					g.scrollTo(0)
				}
				// A user can upgrade directly from any prior release. The
				// changelog tour must include every unseen milestone, but
				// never replay one the user already acknowledged. The new
				// 2.2.3.6.1 chapter precedes the complete prior history.
				for _, tc := range []struct {
					from   string
					want   int
					newest string
				}{
					{"2.2.3.6.1", 1, "2.2.3.6.1"},
					{"2.2.3.6", 1, "2.2.3.6.1"},
					{"2.2.3.5.1", 2, "2.2.3.6.1"},
					{"2.2.3.5", 3, "2.2.3.6.1"},
					{"2.2.3.4-hotfix.2", 4, "2.2.3.6.1"},
					{"2.2.3.4-hotfix.1", 5, "2.2.3.6.1"},
					{"2.2.3.4", 6, "2.2.3.6.1"},
					{"2.2.3.3", 7, "2.2.3.6.1"},
					{"2.2.3.2-hotfix.1", 8, "2.2.3.6.1"},
					{"2.2.3.2", 9, "2.2.3.6.1"},
					{"2.2.3-hotfix.2", 11, "2.2.3.6.1"},
					{"2.2.3-hotfix.1", 12, "2.2.3.6.1"},
					{"2.2.3", 13, "2.2.3.6.1"},
					{"2.2.2.4-hotfix.5", 14, "2.2.3.6.1"},
					{"2.2.2.4-hotfix.4", 15, "2.2.3.6.1"},
					{"2.2.2.4-hotfix.3", 16, "2.2.3.6.1"},
					{"2.2.2.2-test.1", 21, "2.2.3.6.1"},
					{"2.2.2.2-test.2", 20, "2.2.3.6.1"},
					{"2.2.2.2-hotfix.1", 22, "2.2.3.6.1"},
					{"2.2.2.2", 23, "2.2.3.6.1"},
					{"2.2.2.1-hotfix.2", 24, "2.2.3.6.1"},
					{"2.2.2.1-hotfix.1", 25, "2.2.3.6.1"},
					{"2.2.2.1", 26, "2.2.3.6.1"},
					{"2.2.2-hotfix.3", 27, "2.2.3.6.1"},
					{"2.2.2-hotfix.2", 28, "2.2.3.6.1"},
					{"2.2.2-hotfix.1", 29, "2.2.3.6.1"},
					{"2.2.2", 29, "2.2.3.6.1"},
					{"2.2.1.9", 35, "2.2.3.6.1"},
					{"2.2.0.8", 36, "2.2.3.6.1"},
					{"", 36, "2.2.3.6.1"},
					{"2.2.2.3-test.1", 20, "2.2.3.6.1"},
					{"2.2.2.3", 19, "2.2.3.6.1"},
					{"2.2.2.4", 18, "2.2.3.6.1"},
					{"2.2.2.4-hotfix.1", 18, "2.2.3.6.1"},
					{"2.2.2.4-hotfix.2", 17, "2.2.3.6.1"},
				} {
					sections := selectLogSections(tc.from)
					for i, label := range []string{"2.2.3.6.1", "2.2.3.6", "2.2.3.5.1", "2.2.3.5", "2.2.3.4 HOTFIX 2", "2.2.3.4 HOTFIX 1", "2.2.3.4 • OPENOMSI 0.3.60.1", "2.2.3.3 • OPENOMSI 0.3.52", "2.2.3.2 HOTFIX 1", "2.2.3.2 • OPENOMSI 0.3.50", "2.2.3.1 • OPENOMSI 0.3.49", "🚌 2.2.3 HOTFIX 2", "♿ 2.2.3 HOTFIX 1", "♿ 2.2.3 • CADEIRANTES", "2.2.2.4 HOTFIX 5 • EMBARQUE", "2.2.2.4 HOTFIX 4 • ROTA P16"} {
						if i < len(sections) && sections[i].label.pt != label {
							return fmt.Errorf("changelog from %q has wrong release order at %d", tc.from, i)
						}
					}
					if len(sections) != tc.want {
						return fmt.Errorf("changelog from %q expected %d chapters, got %d", tc.from, tc.want, len(sections))
					}
					if tc.want > 0 && (sections[0].label.pt != tc.newest || (tc.from == "2.2.2-hotfix.3" && sections[26].label.pt != "🚌 2.2.2.1 • NOVIDADES")) {
						return fmt.Errorf("changelog from %q has missing or wrong cumulative sections", tc.from)
					}
				}
				notes := g.showReleaseChangelog(true)
				if notes == 0 {
					return fmt.Errorf("changelog window did not open: %s", lang)
				}
				guiUser.NewProc("RedrawWindow").Call(notes, 0, 0, guiRedrawAll)
				if err := captureSetupPreview(notes, filepath.Join(previews, "changelog-"+lang+".png")); err != nil {
					return err
				}
				if changelogState == nil || len(changelogState.buttons) != len(logSections()) {
					return fmt.Errorf("detailed changelog navigation was not created: %s", lang)
				}
				var notesClient guiRect
				guiUser.NewProc("GetClientRect").Call(notes, uintptr(unsafe.Pointer(&notesClient)))
				// Drive every navigation page through the actual native controls.
				state := changelogState
				pages := (len(state.buttons) + state.pageSize - 1) / state.pageSize
				for page := 0; page < pages; page++ {
					if page > 0 {
						guiUser.NewProc("SendMessageW").Call(notes, guiWMCommand, logIDNext, 0)
					}
					if state.page != page {
						return fmt.Errorf("changelog did not open navigation page %d: %s", page, lang)
					}
					lastBottom := int32(114)
					for i, button := range state.buttons {
						visible, _, _ := guiUser.NewProc("IsWindowVisible").Call(button)
						wantVisible := i/state.pageSize == page
						if (visible != 0) != wantVisible {
							return fmt.Errorf("wrong visibility for changelog section %d: %s", i, lang)
						}
						if !wantVisible {
							continue
						}
						var bounds guiRect
						guiUser.NewProc("GetWindowRect").Call(button, uintptr(unsafe.Pointer(&bounds)))
						guiUser.NewProc("MapWindowPoints").Call(0, notes, uintptr(unsafe.Pointer(&bounds)), 2)
						if bounds.Top < lastBottom || bounds.Bottom > notesClient.Bottom-158 || bounds.Bottom-bounds.Top < 40 {
							return fmt.Errorf("changelog navigation %d has clipped or overlapping labels: %s (top=%d bottom=%d)", i, lang, bounds.Top, bounds.Bottom)
						}
						lastBottom = bounds.Bottom
					}
					if lang == "pt" {
						guiUser.NewProc("RedrawWindow").Call(notes, 0, 0, guiRedrawAll)
						if err := captureSetupPreview(notes, filepath.Join(previews, fmt.Sprintf("changelog-pt-page-%d.png", page+1))); err != nil {
							return err
						}
					}
				}
				for page := pages - 1; page > 0; page-- {
					guiUser.NewProc("SendMessageW").Call(notes, guiWMCommand, logIDPrevious, 0)
				}
				if state.page != 0 {
					return fmt.Errorf("changelog could not return to the first navigation page")
				}
				done, _, _ := guiUser.NewProc("GetDlgItem").Call(notes, logIDDone)
				var doneBounds guiRect
				guiUser.NewProc("GetWindowRect").Call(done, uintptr(unsafe.Pointer(&doneBounds)))
				guiUser.NewProc("MapWindowPoints").Call(0, notes, uintptr(unsafe.Pointer(&doneBounds)), 2)
				if done == 0 || doneBounds.Top < notesClient.Bottom-77 || doneBounds.Bottom > notesClient.Bottom || doneBounds.Left < 0 || doneBounds.Right > notesClient.Right {
					return fmt.Errorf("changelog close button is clipped: %s", lang)
				}
				for i := range logSections() {
					guiUser.NewProc("SendMessageW").Call(notes, guiWMCommand, uintptr(logIDSectionBase+i), 0)
					if changelogState.section != i {
						return fmt.Errorf("changelog category %d did not switch: %s", i, lang)
					}
					guiUser.NewProc("RedrawWindow").Call(notes, 0, 0, guiRedrawAll)
					if lang == "pt" {
						if err := captureSetupPreview(notes, filepath.Join(previews, fmt.Sprintf("changelog-pt-section-%d.png", i))); err != nil {
							return err
						}
					}
				}
				guiUser.NewProc("SendMessageW").Call(notes, guiWMCommand, uintptr(logIDSectionBase), 0)
				guiUser.NewProc("SendMessageW").Call(notes, guiWMClose, 0, 0)
				if changelogWindow != 0 {
					return fmt.Errorf("changelog window did not close")
				}
			}
		}
		g.config.Language = "pt"
		g.applyLanguage()
		if err := g.smokeServerLinks(); err != nil {
			return err
		}
		for _, sample := range []setupServerStatus{{Ready: true, Key: "server_standby"}, {Key: "server_agent_offline"}} {
			g.serverChecking = true
			g.serverResults <- sample
			g.finishServerStatus()
			if g.serverChecking || g.serverState.Ready != sample.Ready || guiText(g.serverLabel) != g.text("server_status")+" — "+g.text(sample.Key) {
				return fmt.Errorf("native server status result did not update lamp and label")
			}
			if previews := os.Getenv("BRIDGE_SETUP_PREVIEWS"); previews != "" {
				guiUser.NewProc("RedrawWindow").Call(g.window, 0, 0, guiRedrawAll)
				if err := captureSetupPreview(g.window, filepath.Join(previews, "setup-"+sample.Key+".png")); err != nil {
					return err
				}
			}
		}
		for _, checked := range []uintptr{0, 1, 0} {
			guiUser.NewProc("SendMessageW").Call(g.multiplayer, guiBMSetCheck, checked, 0)
			g.command(guiIDMultiplayer)
			for _, h := range []uintptr{g.profile, g.player, g.profileButton} {
				enabled, _, _ := guiUser.NewProc("IsWindowEnabled").Call(h)
				if (enabled != 0) != (checked != 0) {
					guiUser.NewProc("DestroyWindow").Call(g.window)
					return fmt.Errorf("GUI multiplayer field state incorrect")
				}
			}
		}
		for _, checked := range []uintptr{1, 0, 1} {
			guiUser.NewProc("SendMessageW").Call(g.autoStart, guiBMSetCheck, checked, 0)
			form, err := g.formConfig()
			enabled, _, _ := guiUser.NewProc("IsWindowEnabled").Call(g.autoStart)
			if err != nil || form.AutoStart != (checked == 1) || enabled == 0 {
				guiUser.NewProc("DestroyWindow").Call(g.window)
				return fmt.Errorf("GUI bus startup preference does not follow its checkbox independently of multiplayer: %v", err)
			}
		}
		if err := g.smokeSupport(); err != nil { return err }
		g.results <- guiResult{status: "GUI languages, optional multiplayer and branding smoke completed."}
		guiUser.NewProc("PostMessageW").Call(g.window, guiWMComplete, 0, 0)
		guiUser.NewProc("PostMessageW").Call(g.window, guiWMClose, 0, 0)
	} else {
		guiUser.NewProc("ShowWindow").Call(g.window, 1)
		guiUser.NewProc("UpdateWindow").Call(g.window)
		guiUser.NewProc("SetFocus").Call(g.root)
		go playerSupport(g.dir).flushFaults(context.Background())
		g.showReleaseChangelog(false)
		g.startServerStatus()
		if g.autoCheckUpdates {
			g.checkUpdates()
		} else {
			g.updateState = "updates_manual_only"
			g.renderUpdateState()
		}
	}
	var message guiMessage
	for {
		result, _, err := guiUser.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) == -1 {
			return fmt.Errorf("Falha na interface do Windows: %v", err)
		}
		if result == 0 {
			break
		}
		dialog := uintptr(0)
		if openSupportWindow != nil {
			dialog, _, _ = guiUser.NewProc("IsDialogMessageW").Call(openSupportWindow.window, uintptr(unsafe.Pointer(&message)))
		} else if changelogWindow != 0 {
			dialog, _, _ = guiUser.NewProc("IsDialogMessageW").Call(changelogWindow, uintptr(unsafe.Pointer(&message)))
		}
		if dialog == 0 && openSupportWindow == nil {
			dialog, _, _ = guiUser.NewProc("IsDialogMessageW").Call(g.window, uintptr(unsafe.Pointer(&message)))
		}
		if dialog != 0 && openSupportWindow == nil && changelogWindow == 0 && message.Message == 0x0100 && message.WParam == 9 {
			g.revealFocusedControl()
		}
		if dialog == 0 {
			guiUser.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&message)))
			guiUser.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&message)))
		}
	}
	if smoke && !g.smokeCompleted {
		return fmt.Errorf("A fila de mensagens da interface não foi processada.")
	}
	return nil
}


func (g *setupGUI) drawSetupButton(item *guiDrawItem, accent bool) {
	brush, foreground := g.buttonBrush, guiRGB(237, 240, 243)
	if accent {
		brush, foreground = g.accentBrush, guiRGB(25, 27, 30)
	}
	if item.State&0x0004 != 0 {
		brush = g.fieldBrush
		foreground = guiRGB(136, 143, 151)
	}
	guiUser.NewProc("FillRect").Call(item.DC, uintptr(unsafe.Pointer(&item.Rect)), g.background)
	// Owner-drawn buttons with quiet corners and an inset focus ring.
	pen, _, _ := guiGDI.NewProc("GetStockObject").Call(8) // NULL_PEN
	oldPen, _, _ := guiGDI.NewProc("SelectObject").Call(item.DC, pen)
	oldBrush, _, _ := guiGDI.NewProc("SelectObject").Call(item.DC, brush)
	guiGDI.NewProc("RoundRect").Call(item.DC, uintptr(item.Rect.Left), uintptr(item.Rect.Top), uintptr(item.Rect.Right), uintptr(item.Rect.Bottom), 8, 8)
	guiGDI.NewProc("SelectObject").Call(item.DC, oldBrush)
	guiGDI.NewProc("SelectObject").Call(item.DC, oldPen)
	guiGDI.NewProc("SetTextColor").Call(item.DC, foreground)
	guiGDI.NewProc("SetBkMode").Call(item.DC, 1)
	guiGDI.NewProc("SelectObject").Call(item.DC, g.font)
	rect := item.Rect
	if item.State&0x0001 != 0 {
		rect.Top++
		rect.Left++
	}
	guiUser.NewProc("DrawTextW").Call(item.DC, uintptr(unsafe.Pointer(winPtr(guiText(item.Window)))), ^uintptr(0), uintptr(unsafe.Pointer(&rect)), 0x0001|0x0004|0x0020)
	if item.State&0x0010 != 0 {
		guiUser.NewProc("DrawFocusRect").Call(item.DC, uintptr(unsafe.Pointer(&item.Rect)))
	}
}
