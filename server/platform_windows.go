//go:build windows

package main

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pGetDC                         = user32.NewProc("GetDC")
	pReleaseDC                     = user32.NewProc("ReleaseDC")
	pEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	pSetCursorPos                  = user32.NewProc("SetCursorPos")
	pSendInput                     = user32.NewProc("SendInput")
	pMapVirtualKeyW                = user32.NewProc("MapVirtualKeyW")
	pGetCursorInfo                 = user32.NewProc("GetCursorInfo")
	pGetIconInfo                   = user32.NewProc("GetIconInfo")
	pDrawIconEx                    = user32.NewProc("DrawIconEx")
	pGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	pGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	pGetGUIThreadInfo              = user32.NewProc("GetGUIThreadInfo")
	pCreateCompatibleDC            = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap        = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject                  = gdi32.NewProc("SelectObject")
	pDeleteObject                  = gdi32.NewProc("DeleteObject")
	pDeleteDC                      = gdi32.NewProc("DeleteDC")
	pBitBlt                        = gdi32.NewProc("BitBlt")
	pStretchBlt                    = gdi32.NewProc("StretchBlt")
	pSetStretchBltMode             = gdi32.NewProc("SetStretchBltMode")
	pSetBrushOrgEx                 = gdi32.NewProc("SetBrushOrgEx")
	pGetDIBits                     = gdi32.NewProc("GetDIBits")
	pCoInitializeEx                = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance              = ole32.NewProc("CoCreateInstance")
	pSetThreadExecutionState       = kernel32.NewProc("SetThreadExecutionState")
)

const (
	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000
	halftone   = 4
)

type rect struct{ L, T, R, B int32 }

func platformInit() {
	if pSetProcessDpiAwarenessContext.Find() == nil {
		r, _, _ := pSetProcessDpiAwarenessContext.Call(^uintptr(3)) // -4 = PER_MONITOR_AWARE_V2
		if r != 0 {
			goto done
		}
	}
	pSetProcessDPIAware.Call()
done:
	initVigem()
	go uiaWorker()
}

// Empêche la mise en veille pendant une session.
func keepAwake(on bool) {
	const esContinuous, esSystem, esDisplay = 0x80000000, 0x1, 0x2
	if on {
		pSetThreadExecutionState.Call(esContinuous | esSystem | esDisplay)
	} else {
		pSetThreadExecutionState.Call(esContinuous)
	}
}

// ---------- Écrans ----------

// Un seul rappel créé pour toute la vie du programme (Windows en limite le nombre).
var (
	monEnumMu  sync.Mutex
	monEnumOut []Monitor
	monEnumCB  = syscall.NewCallback(func(hMon, hdc, lprc, lparam uintptr) uintptr {
		var mi struct {
			Size   uint32
			Mon    rect
			Work   rect
			Flags  uint32
			Device [32]uint16
		}
		mi.Size = uint32(unsafe.Sizeof(mi))
		pGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		monEnumOut = append(monEnumOut, Monitor{X: int(mi.Mon.L), Y: int(mi.Mon.T), W: int(mi.Mon.R - mi.Mon.L), H: int(mi.Mon.B - mi.Mon.T),
			Primary: mi.Flags&1 != 0, Device: syscall.UTF16ToString(mi.Device[:])})
		return 1
	})
)

func listMonitors() []Monitor {
	monEnumMu.Lock()
	monEnumOut = nil
	pEnumDisplayMonitors.Call(0, 0, monEnumCB, 0)
	mons := monEnumOut
	monEnumMu.Unlock()
	names := adapterNames()
	for i := range mons {
		n := strings.ToLower(names[mons[i].Device])
		for _, k := range []string{"virtual", "idd", "mttvdd", "parsec", "usbmmidd", "spacedesk"} {
			if strings.Contains(n, k) {
				mons[i].Virtual = true
			}
		}
	}
	// écran principal en premier
	for i, m := range mons {
		if m.Primary && i != 0 {
			mons[0], mons[i] = mons[i], mons[0]
		}
	}
	if len(mons) == 0 {
		w, _, _ := pGetSystemMetrics.Call(0)
		h, _, _ := pGetSystemMetrics.Call(1)
		mons = []Monitor{{W: int(w), H: int(h), Primary: true}}
	}
	return mons
}

// ---------- Capture ----------

type gdiCapturer struct {
	screenDC, memDC, bmp, oldBmp uintptr
	w, h                         int
	buf                          []byte
}

func newCapturer() Capturer { return &gdiCapturer{} }

type bitmapInfoHeader struct {
	Size                   uint32
	Width, Height          int32
	Planes, BitCount       uint16
	Compression, SizeImage uint32
	XPels, YPels           int32
	ClrUsed, ClrImportant  uint32
	Colors                 [4]byte
}

func (c *gdiCapturer) ensure(w, h int) error {
	if c.screenDC == 0 {
		c.screenDC, _, _ = pGetDC.Call(0)
		c.memDC, _, _ = pCreateCompatibleDC.Call(c.screenDC)
		if c.memDC == 0 {
			return errors.New("CreateCompatibleDC a échoué")
		}
	}
	if c.w == w && c.h == h && c.bmp != 0 {
		return nil
	}
	if c.bmp != 0 {
		pSelectObject.Call(c.memDC, c.oldBmp)
		pDeleteObject.Call(c.bmp)
	}
	c.bmp, _, _ = pCreateCompatibleBitmap.Call(c.screenDC, uintptr(w), uintptr(h))
	if c.bmp == 0 {
		return errors.New("CreateCompatibleBitmap a échoué")
	}
	c.oldBmp, _, _ = pSelectObject.Call(c.memDC, c.bmp)
	c.w, c.h = w, h
	c.buf = make([]byte, w*h*4)
	return nil
}

func (c *gdiCapturer) Capture(m Monitor, outW, outH int, cursor bool) (*image.RGBA, error) {
	if err := c.ensure(outW, outH); err != nil {
		return nil, err
	}
	var ok uintptr
	if outW == m.W && outH == m.H {
		ok, _, _ = pBitBlt.Call(c.memDC, 0, 0, uintptr(outW), uintptr(outH), c.screenDC, uintptr(int32(m.X)), uintptr(int32(m.Y)), srcCopy|captureBlt)
	} else {
		pSetStretchBltMode.Call(c.memDC, halftone)
		pSetBrushOrgEx.Call(c.memDC, 0, 0, 0)
		ok, _, _ = pStretchBlt.Call(c.memDC, 0, 0, uintptr(outW), uintptr(outH), c.screenDC, uintptr(int32(m.X)), uintptr(int32(m.Y)), uintptr(m.W), uintptr(m.H), srcCopy|captureBlt)
	}
	if ok == 0 {
		// Peut arriver sur l'écran sécurisé (UAC, verrouillage) : on réinitialise.
		c.Close()
		return nil, errors.New("capture impossible (écran sécurisé ?)")
	}
	if cursor {
		c.drawCursor(m, outW, outH)
	}

	var bi bitmapInfoHeader
	bi.Size = 40
	bi.Width = int32(outW)
	bi.Height = -int32(outH)
	bi.Planes = 1
	bi.BitCount = 32
	pSelectObject.Call(c.memDC, c.oldBmp)
	r, _, _ := pGetDIBits.Call(c.memDC, c.bmp, 0, uintptr(outH), uintptr(unsafe.Pointer(&c.buf[0])), uintptr(unsafe.Pointer(&bi)), 0)
	pSelectObject.Call(c.memDC, c.bmp)
	if r == 0 {
		return nil, errors.New("GetDIBits a échoué")
	}
	img := image.NewRGBA(image.Rect(0, 0, outW, outH))
	src, dst := c.buf, img.Pix
	for i := 0; i+3 < len(src); i += 4 {
		dst[i] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i]
		dst[i+3] = 255
	}
	return img, nil
}

func (c *gdiCapturer) drawCursor(m Monitor, outW, outH int) {
	var ci struct {
		Size   uint32
		Flags  uint32
		Cursor uintptr
		X, Y   int32
	}
	ci.Size = uint32(unsafe.Sizeof(ci))
	if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Flags&1 == 0 || ci.Cursor == 0 {
		return
	}
	var ii struct {
		FIcon       int32
		HotX, HotY  uint32
		Mask, Color uintptr
	}
	hx, hy := int32(0), int32(0)
	if r, _, _ := pGetIconInfo.Call(ci.Cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
		hx, hy = int32(ii.HotX), int32(ii.HotY)
		if ii.Mask != 0 {
			pDeleteObject.Call(ii.Mask)
		}
		if ii.Color != 0 {
			pDeleteObject.Call(ii.Color)
		}
	}
	sx := float64(outW) / float64(m.W)
	sy := float64(outH) / float64(m.H)
	cw, _, _ := pGetSystemMetrics.Call(13) // SM_CXCURSOR
	ch, _, _ := pGetSystemMetrics.Call(14)
	w := int(float64(cw) * sx)
	h := int(float64(ch) * sy)
	if w < 14 {
		w, h = 14, 14
	}
	x := int(float64(ci.X-int32(m.X)-hx) * sx)
	y := int(float64(ci.Y-int32(m.Y)-hy) * sy)
	if x < -w || y < -h || x > outW || y > outH {
		return
	}
	pDrawIconEx.Call(c.memDC, uintptr(int32(x)), uintptr(int32(y)), ci.Cursor, uintptr(w), uintptr(h), 0, 0, 3)
}

func (c *gdiCapturer) Close() {
	if c.bmp != 0 {
		pSelectObject.Call(c.memDC, c.oldBmp)
		pDeleteObject.Call(c.bmp)
		c.bmp = 0
	}
	if c.memDC != 0 {
		pDeleteDC.Call(c.memDC)
		c.memDC = 0
	}
	if c.screenDC != 0 {
		pReleaseDC.Call(0, c.screenDC)
		c.screenDC = 0
	}
	c.w, c.h = 0, 0
}

// ---------- Entrées ----------

type mouseInput struct {
	Type      uint32
	_         uint32
	Dx, Dy    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_         uint32
	Extra     uintptr
}

type keybdInput struct {
	Type  uint32
	_     uint32
	Vk    uint16
	Scan  uint16
	Flags uint32
	Time  uint32
	_     uint32
	Extra uintptr
	_     [8]byte
}

func sendMouse(mi mouseInput) {
	mi.Type = 0
	pSendInput.Call(1, uintptr(unsafe.Pointer(&mi)), unsafe.Sizeof(mi))
}

func sendKeys(ks []keybdInput) {
	if len(ks) == 0 {
		return
	}
	for i := range ks {
		ks[i].Type = 1
	}
	pSendInput.Call(uintptr(len(ks)), uintptr(unsafe.Pointer(&ks[0])), unsafe.Sizeof(ks[0]))
}

func setCursorPos(x, y int) { pSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y))) }

func mouseMoveRel(dx, dy int) { sendMouse(mouseInput{Dx: int32(dx), Dy: int32(dy), Flags: 0x0001}) }

func mouseButton(btn int, down bool) {
	flags := [3][2]uint32{{0x0004, 0x0002}, {0x0010, 0x0008}, {0x0040, 0x0020}}
	if btn < 0 || btn > 2 {
		return
	}
	f := flags[btn][0]
	if down {
		f = flags[btn][1]
	}
	sendMouse(mouseInput{Flags: f})
}

func mouseWheel(dy, dx int) {
	if dy != 0 {
		sendMouse(mouseInput{MouseData: uint32(int32(dy)), Flags: 0x0800})
	}
	if dx != 0 {
		sendMouse(mouseInput{MouseData: uint32(int32(dx)), Flags: 0x1000})
	}
}

func keyVK(vk uint16, down bool) {
	var k keybdInput
	if vkNoScan[vk] {
		k.Vk = vk
		if !down {
			k.Flags |= 0x0002
		}
	} else {
		sc, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0)
		k.Vk = vk
		k.Scan = uint16(sc)
		k.Flags = 0x0008 // SCANCODE (meilleure compatibilité jeux)
		if sc == 0 {
			k.Flags = 0
		}
		if vkExtended[vk] {
			k.Flags |= 0x0001
		}
		if !down {
			k.Flags |= 0x0002
		}
	}
	sendKeys([]keybdInput{k})
}

// keyScan envoie une touche par position physique (scancode).
func keyScan(sc uint16, down bool) {
	k := keybdInput{Scan: sc, Flags: 0x0008}
	if !down {
		k.Flags |= 0x0002
	}
	sendKeys([]keybdInput{k})
}

func typeText(s string) {
	var ks []keybdInput
	for _, u := range utf16Encode(s) {
		if u == '\n' || u == '\r' {
			sendKeys(ks)
			ks = nil
			keyVK(0x0D, true)
			keyVK(0x0D, false)
			continue
		}
		ks = append(ks, keybdInput{Scan: u, Flags: 0x0004}, keybdInput{Scan: u, Flags: 0x0004 | 0x0002})
	}
	sendKeys(ks)
}

// ---------- Détection de zone de texte (UI Automation + caret) ----------

var (
	uiaReq  = make(chan chan bool, 4)
	uiaOnce sync.Once
)

type guid struct {
	D1     uint32
	D2, D3 uint16
	D4     [8]byte
}

var (
	clsidCUIAutomation = guid{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation   = guid{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
)

func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	type comObj struct{ vtbl *[64]uintptr }
	o := *(**comObj)(unsafe.Pointer(&obj))
	fn := o.vtbl[idx]
	a := append([]uintptr{obj}, args...)
	r, _, _ := syscall.SyscallN(fn, a...)
	return r
}

func uiaWorker() {
	runtime.LockOSThread()
	pCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED
	var uia uintptr
	hr, _, _ := pCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, 0x1|0x4,
		uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&uia)))
	if hr != 0 {
		uia = 0
	}
	for resp := range uiaReq {
		resp <- detectTextFocus(uia)
	}
}

func detectTextFocus(uia uintptr) bool {
	// 1) Caret système dans la fenêtre au premier plan
	fg, _, _ := pGetForegroundWindow.Call()
	caret := false
	if fg != 0 {
		tid, _, _ := pGetWindowThreadProcessId.Call(fg, 0)
		var gti struct {
			Size                                               uint32
			Flags                                              uint32
			Active, Focus, Capture, MenuOwner, MoveSize, Caret uintptr
			RcCaret                                            rect
		}
		gti.Size = uint32(unsafe.Sizeof(gti))
		if r, _, _ := pGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&gti))); r != 0 && gti.Caret != 0 {
			caret = true
		}
	}
	// 2) Élément focalisé via UI Automation
	if uia != 0 {
		var el uintptr
		if hr := comCall(uia, 8, uintptr(unsafe.Pointer(&el))); hr == 0 && el != 0 {
			var ct int32
			comCall(el, 21, uintptr(unsafe.Pointer(&ct)))
			comCall(el, 2) // Release
			switch ct {
			case 50004: // Edit
				return true
			case 50003: // ComboBox (souvent éditable)
				return caret
			case 50030: // Document (Word, éditeurs...)
				return caret
			}
			return false
		}
	}
	return caret
}

func focusIsTextField() bool {
	resp := make(chan bool, 1)
	select {
	case uiaReq <- resp:
	default:
		return false
	}
	select {
	case v := <-resp:
		return v
	case <-time.After(800 * time.Millisecond):
		return false
	}
}

// ---------- Manette virtuelle Xbox 360 (optionnel, via ViGEmBus) ----------

var (
	vigemOK     bool
	vigemClient uintptr
	vigemTarget uintptr
	pVigemUpd   *syscall.LazyProc
	vigemMu     sync.Mutex
)

func initVigem() {
	exe, _ := os.Executable()
	path := filepath.Join(filepath.Dir(exe), "ViGEmClient.dll")
	if _, err := os.Stat(path); err != nil {
		return
	}
	dll := syscall.NewLazyDLL(path)
	if dll.Load() != nil {
		logf("ViGEmClient.dll trouvée mais impossible à charger")
		return
	}
	alloc, conn := dll.NewProc("vigem_alloc"), dll.NewProc("vigem_connect")
	talloc, tadd := dll.NewProc("vigem_target_x360_alloc"), dll.NewProc("vigem_target_add")
	pVigemUpd = dll.NewProc("vigem_target_x360_update")
	c, _, _ := alloc.Call()
	if c == 0 {
		return
	}
	if r, _, _ := conn.Call(c); uint32(r) != 0x20000000 {
		logf("ViGEmBus non installé : la manette sera simulée au clavier/souris")
		return
	}
	t, _, _ := talloc.Call()
	if r, _, _ := tadd.Call(c, t); uint32(r) != 0x20000000 {
		logf("Impossible de créer la manette virtuelle ViGEm")
		return
	}
	vigemClient, vigemTarget, vigemOK = c, t, true
	logf("Manette Xbox 360 virtuelle active (ViGEmBus)")
}

func vigemAvailable() bool { return vigemOK }

func vigemUpdate(p PadState) {
	if !vigemOK {
		return
	}
	vigemMu.Lock()
	defer vigemMu.Unlock()
	rep := struct {
		Buttons uint16
		LT, RT  uint8
		LX, LY  int16
		RX, RY  int16
	}{uint16(p.B), toU8(p.LT), toU8(p.RT), toS16(p.LX), toS16(p.LY), toS16(p.RX), toS16(p.RY)}
	pVigemUpd.Call(vigemClient, vigemTarget, uintptr(unsafe.Pointer(&rep)))
}
