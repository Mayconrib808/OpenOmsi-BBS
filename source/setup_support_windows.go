//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

const (
	hubCompose = 401 + iota
	hubHistory
	hubPrivacy
	hubPrevious
	hubNext
	hubAction
	hubDelete
	hubSubject
	hubBody
	hubRead
	hubClear
)
const hubComplete = 0x8051

var supportProcedure = syscall.NewCallback(supportProc)
var openSupportWindow *supportWindow

type supportWindow struct {
	g          *setupGUI
	desk       supportDesk
	window     uintptr
	w, h       int
	tab, index int
	controls   map[int]uintptr
	rows       []supportEntry
	note       string
	busy       bool
	cancel     context.CancelFunc
	result     chan string
}

func (s *supportWindow) label(key string) string {
	return logL(s.g.config.Language, supportCopy[key])
}

func (s *supportWindow) selected() *supportEntry {
	if s.index < 0 || s.index >= len(s.rows) {
		return nil
	}
	return &s.rows[s.index]
}

func (s *supportWindow) reload(id string) {
	s.rows = s.desk.entries()
	s.index = 0
	for i, e := range s.rows {
		if e.Payload.ID == id {
			s.index = i
			break
		}
	}
}

func (s *supportWindow) action() string {
	if s.busy {
		return "busy"
	}
	switch s.tab {
	case hubCompose:
		if !s.desk.configured() {
			return "save"
		}
		return "send"
	case hubHistory:
		if e := s.selected(); e != nil && e.Reply.Status == "" {
			return "retry"
		}
		return "refresh"
	default:
		if s.desk.enabled() {
			return "disable"
		}
		return "enable"
	}
}

func (s *supportWindow) refresh() {
	e := s.selected()
	history := s.tab == hubHistory && e != nil
	compose := s.tab == hubCompose
	action := s.action()
	guiSetText(s.controls[hubAction], s.label(action))
	if history {
		p := e.Payload
		content := p.Title + "\r\n\r\n" + p.Body
		if p.Kind == "fault" {
			content = fmt.Sprintf("%s   ·   %s\r\n\r\n%s  /  %s   ·   v%s   ·   %s", s.label("fault"), p.ID[:8], p.Stage, p.Code, p.Version, p.Locale)
		}
		if e.Reply.Response != "" {
			content += "\r\n\r\n" + strings.ToUpper(s.label("answer")) + "\r\n" + e.Reply.Response
		}
		guiSetText(s.controls[hubRead], strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\n", "\r\n"))
	} else if s.tab == hubPrivacy {
		origin := s.desk.origin
		if origin == "" {
			origin = s.label("offline")
		}
		guiSetText(s.controls[hubRead], s.label("privacyText")+"\r\n\r\n"+s.label("example")+
			"\r\n"+fmt.Sprintf("v%s   ·   %s   ·   multiplayer   /   connection", bridgeVersion, s.g.config.Language)+
			"\r\n\r\n"+s.label("retention")+"\r\n\r\n"+origin)
	}
	for id, hwnd := range s.controls {
		visible, enabled := true, !s.busy
		switch id {
		case hubSubject, hubBody:
			visible = compose
		case hubRead:
			visible = s.tab == hubPrivacy || history
		case hubPrevious:
			visible = history
			enabled = enabled && s.index > 0
		case hubNext:
			visible = history
			enabled = enabled && s.index+1 < len(s.rows)
		case hubClear:
			visible = history
			enabled = enabled && len(completedRequests(s.rows)) > 0
		case hubDelete:
			visible = history
		case hubAction:
			visible = compose || history || s.tab == hubPrivacy
			enabled = enabled && (compose || s.desk.configured())
		}
		show, enable := uintptr(0), uintptr(0)
		if visible {
			show = 5
		}
		if enabled {
			enable = 1
		}
		guiUser.NewProc("ShowWindow").Call(hwnd, show)
		guiUser.NewProc("EnableWindow").Call(hwnd, enable)
		guiUser.NewProc("InvalidateRect").Call(hwnd, 0, 1)
	}
	guiUser.NewProc("InvalidateRect").Call(s.window, 0, 1)
}

func (s *supportWindow) run(e supportEntry, remove bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	s.cancel = cancel
	s.busy = true
	s.note = "busy"
	s.refresh()
	desk, window, done := s.desk, s.window, s.result
	go func() {
		var err error
		note := "good"
		if remove {
			err = desk.remove(ctx, e)
			note = ""
		} else {
			err = desk.sync(ctx, e)
			if e.Reply.Status == "" {
				note = "received"
			}
		}
		if err != nil {
			note = "error"
		}
		done <- note
		guiUser.NewProc("PostMessageW").Call(window, hubComplete, 0, 0)
	}()
}

func (s *supportWindow) command(id int) {
	if id == 2 {
		guiUser.NewProc("SendMessageW").Call(s.window, guiWMClose, 0, 0)
		return
	}
	if id == hubBody || id == hubSubject {
		if s.tab == hubCompose {
			guiUser.NewProc("InvalidateRect").Call(s.window, 0, 0)
		}
		return
	}
	if s.busy {
		return
	}
	switch id {
	case hubCompose, hubHistory, hubPrivacy:
		s.tab = id
		s.note = ""
		if id == hubHistory {
			s.reload("")
			// A visit may refresh a receipt. Sending a saved draft always needs a click.
			if e := s.selected(); e != nil && e.Reply.Status != "" && e.Origin == s.desk.origin && s.desk.configured() {
				s.run(*e, false)
				return
			}
		}
	case hubPrevious, hubNext:
		if id == hubPrevious {
			s.index = max(0, s.index-1)
		} else {
			s.index = min(len(s.rows)-1, s.index+1)
		}
		s.note = ""
	case hubClear:
		rows := completedRequests(s.rows)
		if s.tab != hubHistory || len(rows) == 0 || guiMessageBox(s.window, fmt.Sprintf(s.label("clearConfirm"), len(rows)), 0x124) != 6 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		s.cancel, s.busy, s.note = cancel, true, "busy"
		s.refresh()
		desk, window, done := s.desk, s.window, s.result
		go func() {
			note := "cleared"
			if desk.clearCompleted(ctx, rows) != nil {
				note = "partial"
			}
			done <- note
			guiUser.NewProc("PostMessageW").Call(window, hubComplete, 0, 0)
		}()
		return
	case hubDelete:
		if e := s.selected(); e != nil && guiMessageBox(s.window, s.label("confirm"), 0x124) == 6 {
			s.run(*e, true)
			return
		}
	case hubAction:
		switch s.tab {
		case hubCompose:
			p := supportPayload{Kind: "idea", Locale: s.g.config.Language, Title: strings.TrimSpace(guiText(s.controls[hubSubject])), Body: strings.TrimSpace(guiText(s.controls[hubBody]))}
			if utf8.RuneCountInString(p.Title) < 3 || utf8.RuneCountInString(p.Body) < 8 {
				s.note = "invalid"
				break
			}
			e, err := s.desk.create(p)
			if err != nil {
				s.note = "storage"
				break
			}
			guiSetText(s.controls[hubSubject], "")
			guiSetText(s.controls[hubBody], "")
			s.tab = hubHistory
			s.reload(e.Payload.ID)
			if s.desk.configured() {
				s.run(e, false)
				return
			}
			s.note = "offline"
		case hubHistory:
			if e := s.selected(); e != nil {
				s.run(*e, false)
				return
			}
		case hubPrivacy:
			on := !s.desk.enabled()
			if on && guiMessageBox(s.window, s.label("privacyText")+"\r\n\r\n"+s.desk.origin, 0x124) != 6 {
				return
			}
			if err := s.desk.consent(on); err != nil {
				s.note = "storage"
			} else {
				s.note = ""
			}
		}
	default:
		return
	}
	s.refresh()
	if s.tab == hubCompose {
		guiUser.NewProc("SetFocus").Call(s.controls[hubSubject])
	}
}

func (s *supportWindow) paint() {
	var ps logPaintStruct
	dc, _, _ := guiUser.NewProc("BeginPaint").Call(s.window, uintptr(unsafe.Pointer(&ps)))
	defer guiUser.NewProc("EndPaint").Call(s.window, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	w, h, g := s.w, s.h, s.g
	amber, white, muted := guiRGB(239, 179, 99), guiRGB(239, 242, 247), guiRGB(175, 184, 198)
	mint, rose, slate := guiRGB(112, 219, 164), guiRGB(255, 153, 149), guiRGB(35, 40, 48)
	rect := func(x, y, r, b int) guiRect {
		return guiRect{Left: int32(x), Top: int32(y), Right: int32(r), Bottom: int32(b)}
	}
	line := func(str string, x, y, r, b int, font, color uintptr) {
		logTextDraw(dc, str, rect(x, y, r, b), font, color, 0x0020|0x0004|0x8000)
	}
	logFill(dc, rect(0, 0, w, h), guiRGB(22, 25, 30))
	logFill(dc, rect(0, 0, w, 3), amber)
	line("OPENOMSI   /   BBS     ·     "+bridgeVersion, 28, 15, w-28, 34, g.smallFont, amber)
	line(s.label("title"), 26, 34, w-28, 74, g.titleFont, white)
	logFill(dc, rect(28, 137, w-28, 138), guiRGB(60, 66, 76))
	note := s.note
	if s.tab == hubCompose {
		line(s.label("subject"), 28, 146, w-116, 175, g.sectionFont, white)
		line(fmt.Sprintf("%d / 80", utf8.RuneCountInString(guiText(s.controls[hubSubject]))), w-104, 146, w-25, 175, g.smallFont, muted)
		logFill(dc, rect(28, 180, w-28, 220), slate)
		line(s.label("detail"), 28, 230, w-140, 260, g.sectionFont, white)
		line(fmt.Sprintf("%d / 2000", utf8.RuneCountInString(guiText(s.controls[hubBody]))), w-124, 230, w-25, 260, g.smallFont, muted)
		logFill(dc, rect(28, 266, w-28, h-98), slate)
		if note == "" {
			note = "hint"
		}
	} else if s.tab == hubPrivacy {
		line(s.label("auto"), 28, 151, w-172, 189, g.sectionFont, white)
		state, color := "off", muted
		if s.desk.enabled() {
			state, color = "on", mint
		}
		line(s.label(state), w-158, 151, w-25, 189, g.sectionFont, color)
		logFill(dc, rect(28, 202, w-28, h-98), slate)
	} else if e := s.selected(); e != nil {
		label := e.Reply.Status
		if label == "" {
			label = "pending"
		}
		color := amber
		if label == "shipped" || label == "planned" {
			color = mint
		}
		if label == "declined" {
			color = rose
		}
		line(s.label(label)+"  "+e.Reply.Release, 28, 146, w-368, 177, g.sectionFont, color)
		line(fmt.Sprintf("#%s   ·   %s   ·   %d / %d", strings.ToUpper(e.Payload.ID[:8]), time.Unix(e.Created, 0).Format("02/01/2006"), s.index+1, len(s.rows)), 28, 177, w-368, 199, g.smallFont, muted)
		logFill(dc, rect(28, 202, w-28, h-98), slate)
	} else {
		line(s.label("empty"), 28, 155, w-28, 206, g.sectionFont, muted)
	}
	if !s.desk.configured() && (note == "" || note == "hint") {
		note = "offline"
	}
	if note != "" {
		color := muted
		if note == "received" || note == "good" || note == "cleared" {
			color = mint
		}
		if note == "partial" || note == "error" || note == "storage" || note == "invalid" {
			color = rose
		}
		r := w - 246
		if s.tab == hubHistory && s.selected() != nil {
			r -= 130
		}
		logTextDraw(dc, s.label(note), rect(28, h-79, r, h-7), g.smallFont, color, 0x0010|0x8000)
	}
}

func supportProc(window uintptr, message uint32, w, l uintptr) uintptr {
	s := openSupportWindow
	if s != nil && window == s.window {
		switch message {
		case 0x000F:
			s.paint()
			return 0
		case guiWMDrawItem:
			item := (*guiDrawItem)(unsafe.Pointer(l))
			s.g.drawSetupButton(item, int(item.ID) == s.tab || int(item.ID) == hubAction)
			return 1
		case guiWMColorEdit, guiWMColorStatic:
			guiGDI.NewProc("SetTextColor").Call(w, guiRGB(237, 240, 243))
			guiGDI.NewProc("SetBkColor").Call(w, guiRGB(35, 40, 48))
			return s.g.fieldBrush
		case guiWMCommand:
			s.command(int(w & 0xffff))
			return 0
		case hubComplete:
			select {
			case note := <-s.result:
				var id string
				if e := s.selected(); e != nil {
					id = e.Payload.ID
				}
				s.cancel()
				s.busy = false
				s.note = note
				s.reload(id)
				s.refresh()
			default:
			}
			return 0
		case guiWMClose:
			if s.cancel != nil {
				s.cancel()
			}
			guiUser.NewProc("EnableWindow").Call(s.g.window, 1)
			guiUser.NewProc("DestroyWindow").Call(window)
			return 0
		case guiWMDestroy:
			if s.cancel != nil {
				s.cancel()
			}
			openSupportWindow = nil
			return 0
		}
	}
	r, _, _ := guiUser.NewProc("DefWindowProcW").Call(window, uintptr(message), w, l)
	return r
}

func (g *setupGUI) openSupport() error {
	if openSupportWindow != nil {
		return nil
	}
	instance, _, _ := setupKernel.NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := guiUser.NewProc("LoadCursorW").Call(0, 32512)
	class := guiWindowClass{Procedure: supportProcedure, Instance: instance, Icon: g.icon, SmallIcon: g.smallIcon, Cursor: cursor, Background: g.background, Name: winPtr("OpenOmsiPlayerSupport")}
	class.Size = uint32(unsafe.Sizeof(class))
	guiUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	var work guiRect
	guiUser.NewProc("SystemParametersInfoW").Call(0x0030, 0, uintptr(unsafe.Pointer(&work)), 0)
	sw, sh := int(work.Right-work.Left), int(work.Bottom-work.Top)
	if sw <= 0 || sh <= 0 {
		sw, sh = 800, 600
	}
	width, height := min(788, sw), min(610, sh)
	s := &supportWindow{g: g, desk: playerSupport(g.dir), controls: map[int]uintptr{}, tab: hubCompose, result: make(chan string, 1)}
	window, _, err := guiUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class.Name)), uintptr(unsafe.Pointer(winPtr(s.label("title")+" · OpenOmsi"))), 0x02C80000,
		uintptr(int(work.Left)+(sw-width)/2), uintptr(int(work.Top)+(sh-height)/2), uintptr(width), uintptr(height), g.window, 0, instance, 0)
	if window == 0 {
		return err
	}
	s.window = window
	var client guiRect
	guiUser.NewProc("GetClientRect").Call(window, uintptr(unsafe.Pointer(&client)))
	w, h := int(client.Right), int(client.Bottom)
	s.w, s.h = w, h
	host := &setupGUI{window: window, font: g.font}
	tabWidth := (w - 76) / 3
	for i, name := range []string{"compose", "history", "privacy"} {
		s.controls[hubCompose+i] = host.button(s.label(name), 28+i*(tabWidth+10), 85, tabWidth, 39, hubCompose+i)
	}
	s.controls[hubSubject] = host.edit("", 40, 188, w-80, hubSubject)
	s.controls[hubBody] = host.control("EDIT", "", 40, 278, w-80, max(30, h-388), guiWSTabStop|0x00200000|0x0004|0x0040|0x1000, hubBody)
	s.controls[hubRead] = host.control("EDIT", "", 40, 214, w-80, max(30, h-324), guiWSTabStop|0x00200000|0x0004|0x0040|0x0800, hubRead)
	guiUser.NewProc("SendMessageW").Call(s.controls[hubSubject], 0x00C5, 80, 0)
	guiUser.NewProc("SendMessageW").Call(s.controls[hubBody], 0x00C5, 2000, 0)
	s.controls[hubClear] = host.button(s.label("clear"), w-356, 150, 192, 38, hubClear)
	s.controls[hubPrevious] = host.button("‹", w-152, 150, 56, 38, hubPrevious)
	s.controls[hubNext] = host.button("›", w-84, 150, 56, 38, hubNext)
	s.controls[hubDelete] = host.button(s.label("forget"), w-356, h-74, 116, 44, hubDelete)
	s.controls[hubAction] = host.button(s.label("send"), w-228, h-74, 200, 44, hubAction)
	for _, ctrl := range s.controls {
		if ctrl == 0 {
			guiUser.NewProc("DestroyWindow").Call(window)
			return fmt.Errorf("support controls unavailable")
		}
	}
	openSupportWindow = s
	guiUser.NewProc("EnableWindow").Call(g.window, 0)
	s.refresh()
	guiUser.NewProc("ShowWindow").Call(window, 1)
	guiUser.NewProc("SetFocus").Call(s.controls[hubSubject])
	return nil
}

func (g *setupGUI) smokeSupport() error {
	original := g.config.Language
	defer func() { g.config.Language = original }()
	for _, lang := range setupLanguages {
		g.config.Language = lang
		if err := g.openSupport(); err != nil {
			return err
		}
		s := openSupportWindow
		for key := range supportCopy {
			if s.label(key) == "" {
				return fmt.Errorf("missing support translation %s/%s", lang, key)
			}
		}
		for i, name := range []string{"compose", "history", "privacy"} {
			s.command(hubCompose + i)
			if s.tab == hubHistory {
				s.rows = []supportEntry{{Payload: supportPayload{ID: "41ce9468a3c347c1945d801712744f15", Kind: "idea", Title: "MAN NL/NG", Body: "Rampa / Rampe / Ramp"}, Reply: supportReply{Status: "shipped", Release: "2.2.3.6", Response: "MAN NL/NG"}, Created: 1798070400}}
				s.refresh()
			}
			if folder := os.Getenv("BRIDGE_SETUP_PREVIEWS"); folder != "" {
				if err := captureSetupPreview(s.window, filepath.Join(folder, "support-"+lang+"-"+name+".png")); err != nil {
					return err
				}
			}
		}
		guiUser.NewProc("SendMessageW").Call(s.window, guiWMClose, 0, 0)
		if openSupportWindow != nil {
			return fmt.Errorf("support window did not close")
		}
	}
	return nil
}
