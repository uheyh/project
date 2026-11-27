//go:build windows

package main

// Applis du menu Démarrer, icônes, fenêtres, presse-papiers, batterie, système.

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	shell32  = syscall.NewLazyDLL("shell32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	pShellExecuteW               = shell32.NewProc("ShellExecuteW")
	pSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	pEnumWindows                 = user32.NewProc("EnumWindows")
	pIsWindowVisible             = user32.NewProc("IsWindowVisible")
	pGetWindowTextW              = user32.NewProc("GetWindowTextW")
	pGetWindowTextLengthW        = user32.NewProc("GetWindowTextLengthW")
	pGetWindowLongPtrW           = user32.NewProc("GetWindowLongPtrW")
	pGetWindow                   = user32.NewProc("GetWindow")
	pIsIconic                    = user32.NewProc("IsIconic")
	pShowWindow                  = user32.NewProc("ShowWindow")
	pSetWindowPos                = user32.NewProc("SetWindowPos")
	pSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	pPostMessageW                = user32.NewProc("PostMessageW")
	pMonitorFromWindow           = user32.NewProc("MonitorFromWindow")
	pLockWorkStation             = user32.NewProc("LockWorkStation")
	pMessageBoxW                 = user32.NewProc("MessageBoxW")
	pOpenClipboard               = user32.NewProc("OpenClipboard")
	pCloseClipboard              = user32.NewProc("CloseClipboard")
	pEmptyClipboard              = user32.NewProc("EmptyClipboard")
	pGetClipboardData            = user32.NewProc("GetClipboardData")
	pSetClipboardData            = user32.NewProc("SetClipboardData")
	pGetObjectW                  = gdi32.NewProc("GetObjectW")
	pGlobalAlloc                 = kernel32.NewProc("GlobalAlloc")
	pGlobalLock                  = kernel32.NewProc("GlobalLock")
	pGlobalUnlock                = kernel32.NewProc("GlobalUnlock")
	pGetSystemPowerStatus        = kernel32.NewProc("GetSystemPowerStatus")
	pOpenProcess                 = kernel32.NewProc("OpenProcess")
	pCloseHandle                 = kernel32.NewProc("CloseHandle")
	pQueryFullProcessImageNameW  = kernel32.NewProc("QueryFullProcessImageNameW")
	pGetCurrentProcessId         = kernel32.NewProc("GetCurrentProcessId")
	pRegSetKeyValueW             = advapi32.NewProc("RegSetKeyValueW")
	pRegDeleteKeyValueW          = advapi32.NewProc("RegDeleteKeyValueW")
	pRegGetValueW                = advapi32.NewProc("RegGetValueW")
	pDwmGetWindowAttribute       = dwmapi.NewProc("DwmGetWindowAttribute")
)

func u16(s string) uintptr { return uintptr(unsafe.Pointer(utf16Ptr(s))) }

func shellOpen(verb, file, params string) error {
	var pv, pp uintptr
	if verb != "" {
		pv = u16(verb)
	}
	if params != "" {
		pp = u16(params)
	}
	r, _, _ := pShellExecuteW.Call(0, pv, u16(file), pp, 0, 1)
	if r <= 32 {
		return errors.New("ouverture impossible")
	}
	return nil
}

func showError(msg string) { pMessageBoxW.Call(0, u16(msg), u16("NovaRemote"), 0x10) }

func hideCmd(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func openDashboard(url string) {
	// Edge en mode appli (fenêtre sans barre d'adresse), sinon le navigateur par défaut
	for _, p := range []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\Edge\Application\msedge.exe`),
	} {
		if _, err := os.Stat(p); err == nil {
			if exec.Command(p, "--app="+url, "--window-size=1040,780").Start() == nil {
				return
			}
		}
	}
	if shellOpen("open", url, "") != nil {
		showError("NovaRemote est lancé.\nOuvre " + url + " dans ton navigateur pour voir sa fenêtre.")
	}
}

func openFolder(p string) { shellOpen("open", p, "") }

func downloadsDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Downloads", "NovaRemote")
}

func lockPC() { pLockWorkStation.Call() }

// ---------- Démarrage avec Windows ----------

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const hkcu = 0x80000001

func setAutostart(on bool) error {
	if !on {
		pRegDeleteKeyValueW.Call(hkcu, u16(runKey), u16("NovaRemote"))
		return nil
	}
	exe, _ := os.Executable()
	val := `"` + exe + `" -background`
	data := utf16Encode(val + "\x00")
	r, _, _ := pRegSetKeyValueW.Call(hkcu, u16(runKey), u16("NovaRemote"), 1, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	if r != 0 {
		return errors.New("registre inaccessible")
	}
	return nil
}

func autostartEnabled() bool {
	var size uint32
	r, _, _ := pRegGetValueW.Call(hkcu, u16(runKey), u16("NovaRemote"), 0x2, 0, 0, uintptr(unsafe.Pointer(&size)))
	return r == 0
}

func runElevatedScript(script string) error {
	f := filepath.Join(os.TempDir(), "novaremote-setup.ps1")
	// BOM UTF-8 pour que PowerShell lise bien les accents
	if err := os.WriteFile(f, append([]byte{0xEF, 0xBB, 0xBF}, []byte(script)...), 0644); err != nil {
		return err
	}
	return shellOpen("runas", "powershell.exe", `-NoProfile -ExecutionPolicy Bypass -File "`+f+`"`)
}

// ---------- Batterie ----------

func batteryStatus() (pct int, ac bool, has bool) {
	var s struct {
		AC, Flag, Percent, Saver byte
		Life, FullLife           uint32
	}
	if r, _, _ := pGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return 0, true, false
	}
	return int(s.Percent), s.AC == 1, s.Flag&128 == 0 && s.Percent <= 100
}

// ---------- Presse-papiers ----------

func clipboardSet(text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	data := utf16Encode(text + "\x00")
	for i := 0; i < 10; i++ {
		if r, _, _ := pOpenClipboard.Call(0); r != 0 {
			defer pCloseClipboard.Call()
			pEmptyClipboard.Call()
			h, _, _ := pGlobalAlloc.Call(0x2, uintptr(len(data)*2))
			if h == 0 {
				return errors.New("mémoire")
			}
			p, _, _ := pGlobalLock.Call(h)
			copy(unsafe.Slice((*uint16)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), len(data)), data)
			pGlobalUnlock.Call(h)
			pSetClipboardData.Call(13, h)
			return nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return errors.New("presse-papiers occupé")
}

func clipboardGet() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := pOpenClipboard.Call(0); r == 0 {
		return ""
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipboardData.Call(13)
	if h == 0 {
		return ""
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGlobalUnlock.Call(h)
	var out []uint16
	for i := 0; i < 1<<20; i++ {
		c := *(*uint16)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&p)), i*2))
		if c == 0 {
			break
		}
		out = append(out, c)
	}
	return string(utf16Decode(out))
}

// ---------- Applis du menu Démarrer ----------

func listApps() []AppEntry {
	win := os.Getenv("WINDIR")
	if win == "" {
		win = `C:\Windows`
	}
	apps := []AppEntry{
		{Name: "Explorateur", Path: filepath.Join(win, "explorer.exe"), Kind: "files"},
		{Name: "Paramètres", Path: "ms-settings:", Icon: filepath.Join(win, "ImmersiveControlPanel", "SystemSettings.exe"), Kind: "settings"},
		{Name: "Gestionnaire des tâches", Path: filepath.Join(win, "System32", "Taskmgr.exe")},
		{Name: "Bloc-notes", Path: filepath.Join(win, "System32", "notepad.exe")},
		{Name: "Calculatrice", Path: "calculator:", Icon: filepath.Join(win, "System32", "calc.exe")},
		{Name: "Invite de commandes", Path: filepath.Join(win, "System32", "cmd.exe")},
	}
	seen := map[string]bool{}
	for _, a := range apps {
		seen[strings.ToLower(a.Name)] = true
	}
	skip := []string{"uninstall", "désinstall", "desinstall", "readme", "lisez", "help", "aide", "website", "site web",
		"documentation", "manual", "release notes", "license", "licence", "support", "faq"}
	var found []AppEntry
	for _, root := range []string{
		filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`),
		filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`),
	} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext != ".lnk" && ext != ".url" {
				return nil
			}
			name := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			ln := strings.ToLower(name)
			for _, k := range skip {
				if strings.Contains(ln, k) {
					return nil
				}
			}
			if seen[ln] || strings.Contains(strings.ToLower(p), `\administrative tools\`) || strings.Contains(strings.ToLower(p), `\windows tools\`) {
				return nil
			}
			seen[ln] = true
			found = append(found, AppEntry{Name: name, Path: p})
			return nil
		})
	}
	sort.Slice(found, func(i, j int) bool { return strings.ToLower(found[i].Name) < strings.ToLower(found[j].Name) })
	return append(apps, found...)
}

// ---------- Icônes (IShellItemImageFactory) ----------

type iconReq struct {
	path string
	size int
	resp chan []byte
}

var (
	iconCh    = make(chan iconReq, 64)
	iconOnce  sync.Once
	iidImgFac = guid{0xbcc18b79, 0xba16, 0x442f, [8]byte{0x80, 0xc4, 0x8a, 0x59, 0xc3, 0x0c, 0x46, 0x3b}}
)

func iconPNG(path string, size int) ([]byte, error) {
	iconOnce.Do(func() { go iconWorker() })
	r := iconReq{path, size, make(chan []byte, 1)}
	select {
	case iconCh <- r:
	case <-time.After(2 * time.Second):
		return nil, errors.New("occupé")
	}
	select {
	case b := <-r.resp:
		if b == nil {
			return nil, errors.New("pas d'icône")
		}
		return b, nil
	case <-time.After(5 * time.Second):
		return nil, errors.New("délai")
	}
}

func iconWorker() {
	runtime.LockOSThread()
	pCoInitializeEx.Call(0, 0x2)
	for r := range iconCh {
		r.resp <- shellIcon(r.path, r.size)
	}
}

func shellIcon(path string, size int) []byte {
	var fac uintptr
	hr, _, _ := pSHCreateItemFromParsingName.Call(u16(path), 0, uintptr(unsafe.Pointer(&iidImgFac)), uintptr(unsafe.Pointer(&fac)))
	if hr != 0 || fac == 0 {
		return nil
	}
	defer comCall(fac, 2)
	var hbm uintptr
	sz := uintptr(uint32(size)) | uintptr(uint32(size))<<32
	if comCall(fac, 3, sz, 0x1|0x4, uintptr(unsafe.Pointer(&hbm))) != 0 || hbm == 0 {
		return nil
	}
	defer pDeleteObject.Call(hbm)
	var bm struct {
		Type, Width, Height, WidthBytes int32
		Planes, BitsPixel               uint16
		Bits                            uintptr
	}
	pGetObjectW.Call(hbm, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	w, h := int(bm.Width), int(bm.Height)
	if w <= 0 || h <= 0 || w > 512 || h > 512 {
		return nil
	}
	var bi bitmapInfoHeader
	bi.Size, bi.Width, bi.Height, bi.Planes, bi.BitCount = 40, int32(w), -int32(h), 1, 32
	buf := make([]byte, w*h*4)
	dc, _, _ := pGetDC.Call(0)
	r, _, _ := pGetDIBits.Call(dc, hbm, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0)
	pReleaseDC.Call(0, dc)
	if r == 0 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	anyAlpha := false
	for i := 3; i < len(buf); i += 4 {
		if buf[i] != 0 {
			anyAlpha = true
			break
		}
	}
	for i := 0; i+3 < len(buf); i += 4 {
		b, g, rr, a := buf[i], buf[i+1], buf[i+2], buf[i+3]
		if !anyAlpha {
			a = 255
		} else if a > 0 && a < 255 { // dé-prémultiplication
			rr = byte(min(255, int(rr)*255/int(a)))
			g = byte(min(255, int(g)*255/int(a)))
			b = byte(min(255, int(b)*255/int(a)))
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = rr, g, b, a
	}
	var out bytes.Buffer
	png.Encode(&out, img)
	return out.Bytes()
}

// ---------- Fenêtres ----------

var (
	winEnumMu  sync.Mutex
	winEnumOut []uintptr
	winEnumCB  = syscall.NewCallback(func(h, l uintptr) uintptr {
		winEnumOut = append(winEnumOut, h)
		return 1
	})
)

func topWindows() []uintptr {
	winEnumMu.Lock()
	defer winEnumMu.Unlock()
	winEnumOut = nil
	pEnumWindows.Call(winEnumCB, 0)
	return append([]uintptr(nil), winEnumOut...)
}

func isAppWindow(h uintptr) bool {
	if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
		return false
	}
	if n, _, _ := pGetWindowTextLengthW.Call(h); n == 0 {
		return false
	}
	if o, _, _ := pGetWindow.Call(h, 4); o != 0 { // GW_OWNER
		return false
	}
	ex, _, _ := pGetWindowLongPtrW.Call(h, ^uintptr(19)) // GWL_EXSTYLE = -20
	if ex&0x80 != 0 {                                    // WS_EX_TOOLWINDOW
		return false
	}
	var cloaked uint32
	if pDwmGetWindowAttribute.Find() == nil {
		pDwmGetWindowAttribute.Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4)
	}
	return cloaked == 0
}

func windowTitle(h uintptr) string {
	n, _, _ := pGetWindowTextLengthW.Call(h)
	buf := make([]uint16, n+1)
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func windowExe(h uintptr) string {
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	me, _, _ := pGetCurrentProcessId.Call()
	if uintptr(pid) == me {
		return ""
	}
	ph, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(pid))
	if ph == 0 {
		return ""
	}
	defer pCloseHandle.Call(ph)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := pQueryFullProcessImageNameW.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func listWindows() []WinEntry {
	var out []WinEntry
	for _, h := range topWindows() {
		if !isAppWindow(h) {
			continue
		}
		exe := windowExe(h)
		title := windowTitle(h)
		if title == "Program Manager" || (exe == "" && title == "") {
			continue
		}
		out = append(out, WinEntry{H: uint64(h), Title: title, Path: exe})
	}
	return out
}

func bringForeground(h uintptr) {
	keyVK(0xA4, true) // astuce Alt : autorise SetForegroundWindow
	keyVK(0xA4, false)
	pSetForegroundWindow.Call(h)
}

func moveToMonitor(h uintptr, m Monitor) {
	pShowWindow.Call(h, 9) // SW_RESTORE
	pSetWindowPos.Call(h, 0, uintptr(int32(m.X+20)), uintptr(int32(m.Y+20)), uintptr(m.W-40), uintptr(m.H-40), 0x4|0x40)
	pShowWindow.Call(h, 3) // SW_MAXIMIZE
}

func activateWindow(h uint64, target *Monitor) {
	hw := uintptr(h)
	if r, _, _ := pIsIconic.Call(hw); r != 0 {
		pShowWindow.Call(hw, 9)
	}
	if target != nil && target.Virtual {
		moveToMonitor(hw, *target)
	}
	bringForeground(hw)
}

func closeWindow(h uint64) { pPostMessageW.Call(uintptr(h), 0x10, 0, 0) }

// launchApp lance une appli et, si l'écran du téléphone est virtuel, y déplace sa fenêtre.
func launchApp(a AppEntry, target *Monitor) error {
	before := map[uintptr]bool{}
	for _, h := range topWindows() {
		before[h] = true
	}
	if err := shellOpen("open", a.Path, ""); err != nil {
		return err
	}
	if target == nil || !target.Virtual {
		return nil
	}
	go func() {
		deadline := time.Now().Add(9 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(200 * time.Millisecond)
			for _, h := range topWindows() {
				if !before[h] && isAppWindow(h) {
					time.Sleep(150 * time.Millisecond)
					moveToMonitor(h, *target)
					bringForeground(h)
					return
				}
			}
		}
	}()
	return nil
}
