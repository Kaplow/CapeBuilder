package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	u32 = syscall.NewLazyDLL("user32.dll")
	k32 = syscall.NewLazyDLL("kernel32.dll")
	s32 = syscall.NewLazyDLL("shell32.dll")
	c32 = syscall.NewLazyDLL("comdlg32.dll")

	enumWindows   = u32.NewProc("EnumWindows")
	getClass      = u32.NewProc("GetClassNameW")
	getText       = u32.NewProc("GetWindowTextW")
	getWindow     = u32.NewProc("GetWindow")
	isVisible     = u32.NewProc("IsWindowVisible")
	isEnabled     = u32.NewProc("IsWindowEnabled")
	postMessage   = u32.NewProc("PostMessageW")
	foreground    = u32.NewProc("GetForegroundWindow")
	setForeground = u32.NewProc("SetForegroundWindow")
	showWin       = u32.NewProc("ShowWindow")
	isIconic      = u32.NewProc("IsIconic")
	threadOf      = u32.NewProc("GetWindowThreadProcessId")
	attach        = u32.NewProc("AttachThreadInput")
	messageBox    = u32.NewProc("MessageBoxW")
	createWindow  = u32.NewProc("CreateWindowExW")
	destroyWindow = u32.NewProc("DestroyWindow")
	metrics       = u32.NewProc("GetSystemMetrics")
	thisThread    = k32.NewProc("GetCurrentThreadId")
	folderPath    = s32.NewProc("SHGetFolderPathW")
	shellExecute  = s32.NewProc("ShellExecuteW")
	openName      = c32.NewProc("GetOpenFileNameW")
	saveName      = c32.NewProc("GetSaveFileNameW")
	dlgError      = c32.NewProc("CommDlgExtendedError")
)

const wmClose = 0x10

func utf(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}
func ptr(p *uint16) uintptr { return uintptr(unsafe.Pointer(p)) }

func text(f *syscall.LazyProc, w uintptr) string {
	var b [512]uint16
	f.Call(w, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b[:])
}
func isBrowser(w uintptr) bool { return strings.HasPrefix(text(getClass, w), "Chrome_WidgetWin") }

// browserPid is the browser process started for our window (its profile is ours alone).
var browserPid atomic.Uint32

func isMain(w uintptr) bool {
	if w == 0 || !isBrowser(w) {
		return false
	}
	var pid uint32
	threadOf.Call(w, uintptr(unsafe.Pointer(&pid)))
	t := text(getText, w)
	return strings.HasSuffix(t, title) || pid != 0 && pid == browserPid.Load() && strings.Contains(t, title)
}

var found []uintptr
var enumCB = syscall.NewCallback(func(w, _ uintptr) uintptr { found = append(found, w); return 1 })
var enumLock = make(chan struct{}, 1)

func windows() []uintptr {
	enumLock <- struct{}{}
	defer func() { <-enumLock }()
	found = nil
	enumWindows.Call(enumCB, 0)
	return found
}

// keepOpen presses "Cancel" on the browser's own "Leave app?" box, which only
// appears while our window is being closed, so that the planner can ask its own
// "Do you want to save?" question with the window still open.
func keepOpen() {
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(4 * time.Millisecond) {
		for _, w := range windows() {
			o, _, _ := getWindow.Call(w, 4) // GW_OWNER
			if o == 0 || !isBrowser(w) || !isMain(o) {
				continue
			}
			if v, _, _ := isVisible.Call(w); v == 0 {
				continue
			}
			if e, _, _ := isEnabled.Call(o); e != 0 { // only a real question box locks the window behind it
				continue
			}
			postMessage.Call(w, wmClose, 0, 0)
			return
		}
	}
}

// closeWindow closes the planner's window, as its X does.
func closeWindow() {
	if w, _, _ := foreground.Call(); isMain(w) {
		postMessage.Call(w, wmClose, 0, 0)
		return
	}
	for _, w := range windows() {
		o, _, _ := getWindow.Call(w, 4)
		if v, _, _ := isVisible.Call(w); v != 0 && o == 0 && isMain(w) {
			postMessage.Call(w, wmClose, 0, 0)
			return
		}
	}
}

// showWindow brings the planner that is already open to the front.
func showWindow() {
	for _, w := range windows() {
		o, _, _ := getWindow.Call(w, 4)
		if v, _, _ := isVisible.Call(w); v == 0 || o != 0 || !isMain(w) {
			continue
		}
		if m, _, _ := isIconic.Call(w); m != 0 {
			showWin.Call(w, 9) // SW_RESTORE
		}
		setForeground.Call(w)
		return
	}
}

func browsers() (o []string) {
	for _, x := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`, `BraveSoftware\Brave-Browser\Application\brave.exe`} {
		for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "LOCALAPPDATA"} {
			if d := os.Getenv(v); d != "" {
				o = append(o, filepath.Join(d, x))
			}
		}
	}
	return
}

func documents() string {
	b := make([]uint16, 1024)
	r, _, _ := folderPath.Call(0, 5, 0, 0, uintptr(unsafe.Pointer(&b[0])))
	if s := syscall.UTF16ToString(b); r == 0 && s != "" {
		return s
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Documents")
}

func openDefault(u string) {
	shellExecute.Call(0, ptr(utf("open")), ptr(utf(u)), 0, 0, 1)
}

func message(s string) { messageBox.Call(0, ptr(utf(s)), ptr(utf(title)), 0x10030) }

// inFront makes a small unseen window so that a box shown after the planner
// has closed comes up on top.
func inFront() (uintptr, func()) {
	x, _, _ := metrics.Call(0)
	y, _, _ := metrics.Call(1)
	w, _, _ := createWindow.Call(0x80088, ptr(utf("STATIC")), ptr(utf(title)), 0x90000000, x/2, y/2, 0, 0, 0, 0, 0, 0)
	f, _, _ := foreground.Call()
	me, _, _ := thisThread.Call()
	th, _, _ := threadOf.Call(f, 0)
	if th != 0 && th != me {
		attach.Call(me, th, 1)
	}
	setForeground.Call(w)
	if th != 0 && th != me {
		attach.Call(me, th, 0)
	}
	return w, func() { destroyWindow.Call(w) }
}

func askSave(n string) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, end := inFront()
	defer end()
	q := "Do you want to save your changes?"
	if n != "" {
		q += "\n\n\"" + n + "\" has changes that aren't saved yet."
	}
	r, _, _ := messageBox.Call(w, ptr(utf(q+"\n\nYes: save\nNo: exit without saving\nCancel: go back to your build")), ptr(utf(title)), 0x10033)
	switch r {
	case 6:
		return 1
	case 7:
		return 2
	}
	return 0
}

type openFileName struct {
	size                     uint32
	owner, inst              uintptr
	filter, customFilter     *uint16
	maxCustom, filterIndex   uint32
	file                     *uint16
	maxFile                  uint32
	fileTitle                *uint16
	maxTitle                 uint32
	dir, title               *uint16
	flags                    uint32
	fileOffset, extOffset    uint16
	defExt                   *uint16
	custData, hook, template uintptr
	reserved                 uintptr
	reserved2, flagsEx       uint32
}

func list(s string) *uint16 {
	b := syscall.StringToUTF16(strings.ReplaceAll(s, "|", "\n") + "\n")
	for i, c := range b {
		if c == '\n' {
			b[i] = 0
		}
	}
	return &b[0]
}

func pickFile(save bool, cur, name string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, _, _ := foreground.Call()
	if !isBrowser(w) {
		var end func()
		w, end = inFront()
		defer end()
	}
	dir := ""
	if cur != "" {
		if s, e := os.Stat(filepath.Dir(cur)); e == nil && s.IsDir() {
			dir = filepath.Dir(cur)
		}
	}
	if save && dir != "" {
		name = filepath.Base(cur)
	}
	if dir == "" {
		dir = filepath.Join(documents(), title)
		if s, e := os.Stat(dir); e != nil || !s.IsDir() {
			dir = documents()
		}
	}
	buf := make([]uint16, 4096)
	if save {
		if name != "" && !strings.HasSuffix(strings.ToLower(name), ".cape") {
			name += ".cape"
		}
		n, _ := syscall.UTF16FromString(badCh.ReplaceAllString(name, " "))
		if len(n) <= len(buf) {
			copy(buf, n)
		}
	}
	o := openFileName{owner: w, filterIndex: 1, file: &buf[0], maxFile: uint32(len(buf)), dir: utf(dir), defExt: utf("cape"), flags: 0x8080c}
	o.size = uint32(unsafe.Sizeof(o))
	f := openName
	if save { // ask before replacing, folder must exist, no read-only box, keep the working folder
		o.filter, o.title, o.flags = list("Cape Builder build (*.cape)|*.cape|"), utf("Save build"), 0x80000|0x800|0x8|0x4|0x2
		f = saveName
	} else {
		o.filter, o.title, o.flags = list("Cape Builder and Mids builds|*.cape;*.kaplow;*.mbd;*.mxd|All files|*.*|"), utf("Open build"), 0x80000|0x1000|0x800|0x8|0x4
	}
	r, _, _ := f.Call(uintptr(unsafe.Pointer(&o)))
	if r == 0 {
		if c, _, _ := dlgError.Call(); c != 0 {
			return "", fmt.Errorf("Windows could not show the file window (code %d).", c)
		}
		return "", nil
	}
	s := syscall.UTF16ToString(buf)
	if save && filepath.Ext(s) == "" {
		s += ".cape"
	}
	return s, nil
}
