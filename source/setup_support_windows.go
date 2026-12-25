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
	hubAnswer
)
const hubComplete = 0x8051

var supportProcedure = syscall.NewCallback(supportProc)
var openSupportWindow *supportWindow

type supportWindow struct {
	g          *setupGUI
	desk       supportDesk
	window     uintptr
	strong     uintptr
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
		// Reserve the second line only for titles that actually wrap.
		dc, _, _ := guiUser.NewProc("GetDC").Call(s.window)
		height := logMeasure(dc, s.title(e), hubBox(0, 0, s.w-96, 44), s.g.sectionFont)
		guiUser.NewProc("ReleaseDC").Call(s.window, dc)
		y := 265
		if height > 25 {
			y = 286
		}
		guiUser.NewProc("MoveWindow").Call(s.controls[hubRead], 48, uintptr(y), uintptr(s.w-96), uintptr(max(20, s.split()-y-18)), 1)
		body := p.Body
		if p.Kind == "fault" {
			body = fmt.Sprintf("%s   /   %s   ·   v%s   ·   %s", p.Stage, p.Code, p.Version, p.Locale)
		}
		for id, value := range map[int]string{hubRead: body, hubAnswer: e.Reply.Response} {
			guiSetText(s.controls[id], strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\n", "\r\n"))
			s.fit(id)
		}
	}
	for id, hwnd := range s.controls {
		visible, enabled := true, !s.busy
		switch id {
		case hubSubject, hubBody:
			visible = compose
		case hubRead:
			visible = history
		case hubAnswer:
			visible = history && strings.TrimSpace(e.Reply.Response) != ""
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
			if id == hubBody {
				s.fit(id)
			}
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

var (
	hubBase  = guiRGB(22, 25, 30)
	hubField = guiRGB(35, 40, 48)
	hubCard  = guiRGB(32, 38, 47)
	hubReply = guiRGB(42, 38, 35)
	hubGold  = guiRGB(255, 191, 109)
	hubWhite = guiRGB(243, 246, 252)
	hubGrey  = guiRGB(169, 182, 200)
	hubMint  = guiRGB(98, 222, 170)
	hubRose  = guiRGB(255, 139, 152)
)

func hubBox(x, y, r, b int) guiRect {
	return guiRect{Left: int32(x), Top: int32(y), Right: int32(r), Bottom: int32(b)}
}

// Use stock GDI objects so repainting on each keystroke never allocates a handle.
func hubRound(dc uintptr, x, y, r, b, radius int, fill uintptr) {
	brush, _, _ := guiGDI.NewProc("GetStockObject").Call(18)
	pen, _, _ := guiGDI.NewProc("GetStockObject").Call(8)
	selectObj := guiGDI.NewProc("SelectObject")
	oldPen, _, _ := selectObj.Call(dc, pen)
	oldBrush, _, _ := selectObj.Call(dc, brush)
	oldColor, _, _ := guiGDI.NewProc("SetDCBrushColor").Call(dc, fill)
	guiGDI.NewProc("RoundRect").Call(dc, uintptr(x), uintptr(y), uintptr(r), uintptr(b), uintptr(radius), uintptr(radius))
	guiGDI.NewProc("SetDCBrushColor").Call(dc, oldColor)
	selectObj.Call(dc, oldBrush)
	selectObj.Call(dc, oldPen)
}

func hubWidth(dc, font uintptr, text string) int {
	var r guiRect
	old, _, _ := guiGDI.NewProc("SelectObject").Call(dc, font)
	guiUser.NewProc("DrawTextW").Call(dc, uintptr(unsafe.Pointer(winPtr(text))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x0420|0x0800)
	guiGDI.NewProc("SelectObject").Call(dc, old)
	return int(r.Right)
}

func hubTint(c uintptr) uintptr {
	return guiRGB(22+byte(c)/8, 25+byte(c>>8)/8, 30+byte(c>>16)/8)
}

func hubState(label string) uintptr {
	switch label {
	case "planned":
		return guiRGB(117, 193, 255)
	case "doing":
		return guiRGB(197, 160, 255)
	case "shipped", "on":
		return hubMint
	case "declined":
		return hubRose
	case "review":
		return hubGold
	default:
		return hubGrey
	}
}

func (s *supportWindow) badge(dc uintptr, key, version string, x, y, limit int) {
	text := strings.TrimSpace(s.label(key) + " " + version)
	color := hubState(key)
	font := s.strong
	if hubWidth(dc, font, text)+44 > limit {
		font = s.g.smallFont
	}
	width := min(limit, hubWidth(dc, font, text)+44)
	if x < 0 {
		x = s.w - 28 - width
	}
	hubRound(dc, x, y, x+width, y+34, 34, hubTint(color))
	hubRound(dc, x+10, y+9, x+26, y+25, 16, guiRGB(34+byte(color)/4, 37+byte(color>>8)/4, 42+byte(color>>16)/4))
	hubRound(dc, x+14, y+13, x+22, y+21, 8, color)
	logTextDraw(dc, text, hubBox(x+31, y, x+width-8, y+33), font, color, 0x8024)
}

func (s *supportWindow) drawTab(item *guiDrawItem) {
	r, dc := item.Rect, item.DC
	active := int(item.ID) == s.tab
	color := hubGrey
	logFill(dc, r, hubBase)
	if active || item.State&1 != 0 {
		color = hubGold
		hubRound(dc, 2, 0, int(r.Right)-2, int(r.Bottom)-4, 13, guiRGB(46, 39, 33))
		logFill(dc, hubBox(16, int(r.Bottom)-3, int(r.Right)-16, int(r.Bottom)), color)
	}
	r.Bottom -= 4
	logTextDraw(dc, guiText(item.Window), r, s.strong, color, 0x8025)
	if item.State&16 != 0 {
		guiUser.NewProc("DrawFocusRect").Call(dc, uintptr(unsafe.Pointer(&r)))
	}
}

func (s *supportWindow) title(e *supportEntry) string {
	if e.Payload.Kind == "fault" {
		return s.label("fault")
	}
	return e.Payload.Title
}

func (s *supportWindow) split() int {
	return (194 + s.h - 82) / 2
}

// Keep text selectable. A vertical scrollbar appears only when the text overflows.
func (s *supportWindow) fit(id int) {
	hwnd := s.controls[id]
	show := guiUser.NewProc("ShowScrollBar")
	show.Call(hwnd, 1, 0)
	var r guiRect
	guiUser.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
	lines, _, _ := guiUser.NewProc("SendMessageW").Call(hwnd, 0xba, 0, 0)
	dc, _, _ := guiUser.NewProc("GetDC").Call(hwnd)
	if dc != 0 {
		height := logMeasure(dc, "Ag", r, s.g.font)
		guiUser.NewProc("ReleaseDC").Call(hwnd, dc)
		if int32(lines)*height > r.Bottom {
			show.Call(hwnd, 1, 1)
		}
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
	line := func(str string, x, y, r, b int, font, color uintptr) {
		logTextDraw(dc, str, hubBox(x, y, r, b), font, color, 0x8024)
	}
	right := func(str string, y, b int, font, color uintptr) {
		logTextDraw(dc, str, hubBox(28, y, w-28, b), font, color, 0x8026)
	}
	logFill(dc, hubBox(0, 0, w, h), hubBase)
	// A pair of route markers ties the header to the simulator.
	hubRound(dc, 28, 21, 72, 65, 14, guiRGB(58, 46, 35))
	logFill(dc, hubBox(39, 33, 61, 47), hubGold)
	logFill(dc, hubBox(42, 36, 58, 43), guiRGB(58, 46, 35))
	hubRound(dc, 39, 46, 61, 53, 5, hubGold)
	for _, x := range []int{42, 54} {
		logFill(dc, hubBox(x, 51, x+4, 56), hubGold)
		logFill(dc, hubBox(x, 47, x+4, 50), hubBase)
	}
	line(s.label("title"), 86, 17, w-194, 67, g.titleFont, hubWhite)
	right("OpenOmsi  /  BBS", 18, 42, s.strong, hubGold)
	right("v"+bridgeVersion, 42, 64, g.smallFont, hubGrey)
	logFill(dc, hubBox(28, 124, w-28, 125), guiRGB(58, 64, 74))
	logFill(dc, hubBox(28, h-65, w-28, h-64), guiRGB(53, 60, 70))
	note := s.note
	switch s.tab {
	case hubCompose:
		focus, _, _ := guiUser.NewProc("GetFocus").Call()
		field := func(id, y, b, limit int, key string) {
			line(s.label(key), 28, y, w-148, y+30, g.sectionFont, hubWhite)
			right(fmt.Sprintf("%d / %d", utf8.RuneCountInString(guiText(s.controls[id])), limit), y, y+30, g.smallFont, hubGrey)
			edge := guiRGB(64, 73, 85)
			if focus == s.controls[id] {
				edge = hubGold
			}
			hubRound(dc, 28, y+36, w-28, b, 16, edge)
			hubRound(dc, 29, y+37, w-29, b-1, 15, hubField)
		}
		field(hubSubject, 141, 225, 80, "subject")
		field(hubBody, 240, h-83, 2000, "detail")
		if note == "" {
			note = "hint"
		}
	case hubPrivacy:
		state := "off"
		if s.desk.enabled() {
			state = "on"
		}
		line(s.label("auto"), 28, 138, w-190, 178, g.sectionFont, hubWhite)
		s.badge(dc, state, "", -1, 141, 170)
		hubRound(dc, 28, 190, w-28, 284, 18, hubCard)
		logTextDraw(dc, s.label("privacyText"), hubBox(46, 202, w-46, 279), g.font, hubWhite, 0x0010)
		hubRound(dc, 28, 296, w-28, 374, 18, hubTint(hubGold))
		line(s.label("example"), 46, 305, w-46, 333, s.strong, hubGold)
		line(fmt.Sprintf("v%s    ·    %s    ·    multiplayer    /    connection", bridgeVersion, s.g.config.Language), 46, 334, w-46, 361, g.font, hubWhite)
		logTextDraw(dc, s.label("retention"), hubBox(30, 391, w-30, h-116), g.font, hubGrey, 0x0010)
		origin := s.desk.origin

		line(origin, 30, h-113, w-30, h-81, g.smallFont, hubGrey)
	case hubHistory:
		e := s.selected()
		if e == nil {
			hubRound(dc, 28, 154, w-28, h-90, 20, hubCard)
			logTextDraw(dc, s.label("empty"), hubBox(40, 154, w-40, h-90), g.sectionFont, hubGrey, 0x8025)
			break
		}
		status := e.Reply.Status
		if status == "" {
			status = "pending"
		}
		s.badge(dc, status, e.Reply.Release, 28, 143, w-405)
		n := fmt.Sprintf("%d / %d", s.index+1, len(s.rows))
		logTextDraw(dc, n, hubBox(w-140, 139, w-65, 181), g.smallFont, hubWhite, 0x0025)
		split := s.split()
		hubRound(dc, 28, 194, w-28, split-6, 20, hubCard)
		line(s.label("yours"), 48, 202, w-295, 232, s.strong, hubGrey)
		meta := fmt.Sprintf("#%.8s    ·    %s", strings.ToUpper(e.Payload.ID), time.Unix(e.Created, 0).Format("02/01/2006"))
		logTextDraw(dc, meta, hubBox(w-295, 202, w-48, 232), g.smallFont, hubGrey, 0x8026)
		logTextDraw(dc, s.title(e), hubBox(48, 235, w-48, 279), g.sectionFont, hubWhite, 0x8010)
		hubRound(dc, 28, split+6, w-28, h-81, 20, hubReply)
		hubRound(dc, 28, split+23, 32, h-98, 4, hubGold)
		hubRound(dc, 49, split+24, 68, split+37, 6, hubGold)
		logFill(dc, hubBox(52, split+35, 56, split+40), hubGold)
		logFill(dc, hubBox(53, split+29, 64, split+31), hubReply)
		line(s.label("answer"), 79, split+13, w-48, split+48, g.sectionFont, hubGold)
		if strings.TrimSpace(e.Reply.Response) == "" {
			logTextDraw(dc, s.label("unanswered"), hubBox(49, split+56, w-48, h-90), g.font, hubGrey, 0x0010)
		}
	}
	if !s.desk.configured() && (note == "" || note == "hint") {
		note = "offline"
	}
	if note != "" {
		color := hubGrey
		switch note {
		case "good", "cleared", "received":
			color = hubMint
		case "error", "partial", "invalid", "storage":
			color = hubRose
		}
		r := w - 246
		if s.tab == hubHistory && s.selected() != nil {
			r -= 130
		}
		rect := hubBox(28, h-62, r, h-2)
		dy := max(0, (60-int(logMeasure(dc, s.label(note), rect, g.smallFont)))/2)
		rect.Top += int32(dy)
		logTextDraw(dc, s.label(note), rect, g.smallFont, color, 0x8010)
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
			if int(item.ID) >= hubCompose && int(item.ID) <= hubPrivacy {
				s.drawTab(item)
			} else {
				s.g.drawSetupButton(item, int(item.ID) == hubAction)
			}
			return 1
		case guiWMColorEdit, guiWMColorStatic:
			fill := hubField
			if l == s.controls[hubRead] {
				fill = hubCard
			}
			if l == s.controls[hubAnswer] {
				fill = hubReply
			}
			guiGDI.NewProc("SetTextColor").Call(w, hubWhite)
			guiGDI.NewProc("SetBkColor").Call(w, fill)
			guiGDI.NewProc("SetDCBrushColor").Call(w, fill)
			brush, _, _ := guiGDI.NewProc("GetStockObject").Call(18)
			return brush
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
			guiGDI.NewProc("DeleteObject").Call(s.strong)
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
	width, height := min(832, sw), min(674, sh)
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
	if proc := syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute"); proc.Find() == nil {
		dark := int32(1)
		proc.Call(window, 20, uintptr(unsafe.Pointer(&dark)), 4)
	}
	tabWidth := (w - 56) / 3
	for i, name := range []string{"compose", "history", "privacy"} {
		s.controls[hubCompose+i] = host.button(s.label(name), 28+i*tabWidth, 80, tabWidth, 44, hubCompose+i)
	}
	s.controls[hubSubject] = host.control("EDIT", "", 44, 191, w-88, 23, guiWSTabStop|0x80, hubSubject)
	multi := uintptr(guiWSTabStop | 0x00200000 | 0x0004 | 0x0040)
	s.controls[hubBody] = host.control("EDIT", "", 44, 290, w-88, max(30, h-386), multi|0x1000, hubBody)
	split := s.split()
	s.controls[hubRead] = host.control("EDIT", "", 48, 286, w-96, max(20, split-304), multi|0x0800, hubRead)
	s.controls[hubAnswer] = host.control("EDIT", "", 49, split+56, w-97, max(20, h-split-151), multi|0x0800, hubAnswer)
	for _, id := range []int{hubBody, hubRead, hubAnswer} {
		syscall.NewLazyDLL("uxtheme.dll").NewProc("SetWindowTheme").Call(s.controls[id], uintptr(unsafe.Pointer(winPtr("DarkMode_Explorer"))), 0)
		guiUser.NewProc("ShowScrollBar").Call(s.controls[id], 1, 0)
	}
	guiUser.NewProc("SendMessageW").Call(s.controls[hubSubject], 0x00C5, 80, 0)
	guiUser.NewProc("SendMessageW").Call(s.controls[hubBody], 0x00C5, 2000, 0)
	s.controls[hubClear] = host.button(s.label("clear"), w-386, 142, 198, 36, hubClear)
	s.controls[hubPrevious] = host.button("‹", w-177, 142, 37, 36, hubPrevious)
	s.controls[hubNext] = host.button("›", w-65, 142, 37, 36, hubNext)
	s.controls[hubDelete] = host.button(s.label("forget"), w-356, h-54, 116, 42, hubDelete)
	s.controls[hubAction] = host.button(s.label("send"), w-228, h-54, 200, 42, hubAction)
	for _, ctrl := range s.controls {
		if ctrl == 0 {
			guiUser.NewProc("DestroyWindow").Call(window)
			return fmt.Errorf("support controls unavailable")
		}
	}
	s.strong = guiFont(18, 600)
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
		// Smoke previews only use local, synthetic requests.
		s.desk.dir = filepath.Join(g.dir, "preview-support")
		for key := range supportCopy {
			if s.label(key) == "" {
				return fmt.Errorf("missing support translation %s/%s", lang, key)
			}
		}
		for i, name := range []string{"compose", "history", "privacy"} {
			s.command(hubCompose + i)
			if s.tab == hubHistory {
				s.rows = []supportEntry{{Payload: supportPayload{ID: "41ce9468a3c347c1945d801712744f15", Kind: "idea", Title: "Aviso de rampa no painel", Body: "Seria possível mostrar no painel quando a rampa do MAN NL/NG ainda estiver aberta?"}, Reply: supportReply{Status: "planned", Response: "Gostamos da ideia! Vamos incluir um aviso no painel para o motorista saber quando já pode sair do ponto."}, Created: 1798070400}}
				s.note = "good"
				switch lang {
				case "fr":
					s.rows[0].Reply = supportReply{Status: "review"}
				case "de":
					s.rows[0].Reply.Status = "doing"
				case "es":
					s.rows[0].Reply = supportReply{Status: "shipped", Release: bridgeVersion, Response: "¡Gracias!"}
				case "ru":
					s.rows[0].Reply.Status = "declined"
				case "en":
					s.rows[0].Reply = supportReply{}
					s.note = ""
				}
				s.refresh()
			}
			if folder := os.Getenv("BRIDGE_SETUP_PREVIEWS"); folder != "" {
				if err := captureSetupPreview(s.window, filepath.Join(folder, "support-"+lang+"-"+name+".png")); err != nil {
					return err
				}
				if s.tab == hubHistory && lang == "pt" {
					for _, key := range []string{"doing", "review"} {
						e := &s.rows[0]
						e.Reply.Status = key
						if key == "review" {
							e.Reply.Response = ""
						}
						s.refresh()
						if err := captureSetupPreview(s.window, filepath.Join(folder, "support-pt-"+key+".png")); err != nil {
							return err
						}
					}
					e := &s.rows[0]
					e.Payload.Title = strings.Repeat("W", 80)
					e.Payload.Body = strings.Repeat("Descrição longa. ", 112)
					e.Reply.Response = strings.Repeat("Resposta longa. ", 90)
					s.refresh()
					for _, id := range []int{hubRead, hubAnswer} {
						style, _, _ := guiUser.NewProc("GetWindowLongW").Call(s.controls[id], ^uintptr(15))
						if style&0x00200000 == 0 {
							return fmt.Errorf("long support message without scrollbar: %d", id)
						}
					}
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
