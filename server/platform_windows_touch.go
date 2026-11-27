//go:build windows

package main

// Vrai tactile Windows (InjectTouchInput) et mode « mini-PC » (résolution réduite temporaire).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	pInitializeTouchInjection = user32.NewProc("InitializeTouchInjection")
	pInjectTouchInput         = user32.NewProc("InjectTouchInput")
	pEnumDisplaySettingsW     = user32.NewProc("EnumDisplaySettingsW")
	pChangeDisplaySettingsExW = user32.NewProc("ChangeDisplaySettingsExW")
	pRtlGetVersion            = syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
)

// ---------- Tactile ----------

type point32 struct{ X, Y int32 }

type pointerInfo struct {
	PointerType      uint32
	PointerID        uint32
	FrameID          uint32
	PointerFlags     uint32
	SourceDevice     uintptr
	HwndTarget       uintptr
	PtPixel          point32
	PtHimetric       point32
	PtPixelRaw       point32
	PtHimetricRaw    point32
	Time             uint32
	HistoryCount     uint32
	InputData        int32
	KeyStates        uint32
	PerformanceCount uint64
	ButtonChangeType int32
}

type pointerTouchInfo struct {
	Info        pointerInfo
	TouchFlags  uint32
	TouchMask   uint32
	Contact     rect
	ContactRaw  rect
	Orientation uint32
	Pressure    uint32
}

const (
	pfNew       = 0x00000001
	pfInRange   = 0x00000002
	pfInContact = 0x00000004
	pfPrimary   = 0x00002000
	pfCanceled  = 0x00008000
	pfDown      = 0x00010000
	pfUpdate    = 0x00020000
	pfUp        = 0x00040000
)

type touchCmd struct {
	kind int // 0 down, 1 move, 2 up, 3 annuler tout
	id   int
	x, y int
}

type contact struct {
	x, y    int
	state   int // 0 nouveau, 1 appuyé, 2 relâché, 3 annulé
	primary bool
}

var (
	touchCh   = make(chan []touchCmd, 256)
	touchOnce sync.Once
	touchOK   bool
)

func touchStart() {
	touchOnce.Do(func() {
		ready := make(chan bool)
		go touchWorker(ready)
		touchOK = <-ready
		if !touchOK {
			logf("Tactile Windows indisponible (Windows 8 ou plus requis) : repli sur la souris")
		}
	})
}

func touchAvailable() bool { touchStart(); return touchOK }

func touchSend(cmds []touchCmd) {
	if !touchAvailable() {
		touchFallback(cmds)
		return
	}
	select {
	case touchCh <- cmds:
	default:
	}
}

// Repli souris si l'injection tactile est impossible
var fbDown = map[int]bool{}

func touchFallback(cmds []touchCmd) {
	for _, c := range cmds {
		switch c.kind {
		case 0:
			if len(fbDown) == 0 {
				setCursorPos(c.x, c.y)
				mouseButton(0, true)
			}
			fbDown[c.id] = true
		case 1:
			if len(fbDown) == 1 && fbDown[c.id] {
				setCursorPos(c.x, c.y)
			}
		case 2, 3:
			delete(fbDown, c.id)
			if len(fbDown) == 0 || c.kind == 3 {
				fbDown = map[int]bool{}
				mouseButton(0, false)
			}
		}
	}
}

func touchWorker(ready chan bool) {
	runtime.LockOSThread()
	if pInitializeTouchInjection.Find() != nil {
		ready <- false
		return
	}
	if r, _, _ := pInitializeTouchInjection.Call(10, 3); r == 0 { // 10 doigts, sans retour visuel
		ready <- false
		return
	}
	ready <- true
	contacts := map[int]*contact{}
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	errShown := false

	inject := func() {
		if len(contacts) == 0 {
			return
		}
		frame := make([]pointerTouchInfo, 0, len(contacts))
		for id, c := range contacts {
			var t pointerTouchInfo
			t.Info.PointerType = 2 // PT_TOUCH
			t.Info.PointerID = uint32(id)
			t.Info.PtPixel = point32{int32(c.x), int32(c.y)}
			t.TouchMask = 0x7
			t.Contact = rect{int32(c.x - 3), int32(c.y - 3), int32(c.x + 3), int32(c.y + 3)}
			t.Orientation = 90
			t.Pressure = 32000
			switch c.state {
			case 0:
				t.Info.PointerFlags = pfDown | pfInRange | pfInContact
			case 1:
				t.Info.PointerFlags = pfUpdate | pfInRange | pfInContact
			case 2:
				t.Info.PointerFlags = pfUp
			case 3:
				t.Info.PointerFlags = pfUp | pfCanceled
			}
			if c.primary {
				t.Info.PointerFlags |= pfPrimary
			}
			frame = append(frame, t)
		}
		r, _, err := pInjectTouchInput.Call(uintptr(len(frame)), uintptr(unsafe.Pointer(&frame[0])))
		if r == 0 && !errShown {
			errShown = true
			logf("Injection tactile refusée (%v) — une fenêtre administrateur est peut-être au premier plan", err)
		}
		for id, c := range contacts {
			if c.state >= 2 {
				delete(contacts, id)
			} else {
				c.state = 1
			}
		}
	}

	for {
		select {
		case cmds := <-touchCh:
			for _, c := range cmds {
				switch c.kind {
				case 0:
					if old, ok := contacts[c.id]; ok && old.state < 2 {
						old.state = 2
						inject()
					}
					contacts[c.id] = &contact{x: c.x, y: c.y, state: 0, primary: len(contacts) == 0}
				case 1:
					if k, ok := contacts[c.id]; ok && k.state < 2 {
						k.x, k.y = c.x, c.y
					}
				case 2:
					if k, ok := contacts[c.id]; ok {
						k.state = 2
					}
				case 3:
					for _, k := range contacts {
						k.state = 3
					}
				}
				// un contact nouveau doit être envoyé seul avant d'être relâché
				if c.kind == 0 || c.kind == 2 || c.kind == 3 {
					inject()
				}
			}
			inject()
		case <-tick.C:
			inject() // maintient les doigts immobiles actifs
		}
	}
}

// ---------- Mode mini-PC : résolution réduite temporaire ----------

const devmodeSize = 220

type devmode [devmodeSize]byte

func (d *devmode) u32(off int) uint32 { return binary.LittleEndian.Uint32(d[off:]) }
func (d *devmode) w() int             { return int(d.u32(172)) }
func (d *devmode) h() int             { return int(d.u32(176)) }
func (d *devmode) bpp() int           { return int(d.u32(168)) }
func (d *devmode) hz() int            { return int(d.u32(184)) }
func (d *devmode) orient() int        { return int(d.u32(84)) }
func newDevmode() *devmode {
	d := &devmode{}
	binary.LittleEndian.PutUint16(d[68:], devmodeSize)
	return d
}
func utf16Ptr(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func enumMode(dev string, i int) (*devmode, bool) {
	d := newDevmode()
	r, _, _ := pEnumDisplaySettingsW.Call(uintptr(unsafe.Pointer(utf16Ptr(dev))), uintptr(uint32(i)), uintptr(unsafe.Pointer(d)))
	return d, r != 0
}

func isWin11() bool {
	var v struct {
		Size, Major, Minor, Build, Platform uint32
		CSD                                 [128]uint16
	}
	v.Size = uint32(unsafe.Sizeof(v))
	pRtlGetVersion.Call(uintptr(unsafe.Pointer(&v)))
	return v.Build >= 22000
}

// ---------- Écran virtuel au format du téléphone ----------

var pEnumDisplayDevicesW = user32.NewProc("EnumDisplayDevicesW")

// adapterNames : \\.\DISPLAYn -> nom de la carte (ex. « Virtual Display Driver »)
func adapterNames() map[string]string {
	out := map[string]string{}
	for i := 0; i < 32; i++ {
		var dd struct {
			Cb           uint32
			DeviceName   [32]uint16
			DeviceString [128]uint16
			StateFlags   uint32
			DeviceID     [128]uint16
			DeviceKey    [128]uint16
		}
		dd.Cb = uint32(unsafe.Sizeof(dd))
		if r, _, _ := pEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0); r == 0 {
			break
		}
		out[syscall.UTF16ToString(dd.DeviceName[:])] = syscall.UTF16ToString(dd.DeviceString[:]) + " " + syscall.UTF16ToString(dd.DeviceID[:])
	}
	return out
}

// setPhoneMode choisit, sur l'écran virtuel, la définition la plus proche du format du téléphone
// (portrait ou paysage), avec un petit côté proche de targetShort (plus petit = interface plus grosse).
func setPhoneMode(m Monitor, pw, ph float64, targetShort int) (int, int, error) {
	aspect := pw / ph
	var best *devmode
	bestScore := 0.0
	for i := 0; ; i++ {
		d, ok := enumMode(m.Device, i)
		if !ok {
			break
		}
		if d.bpp() != 32 || d.w() < 400 || d.h() < 400 {
			continue
		}
		short := d.h()
		if d.w() < short {
			short = d.w()
		}
		sc := abs(float64(d.w())/float64(d.h())-aspect)*10000 + abs(float64(short-targetShort))
		if best == nil || sc < bestScore {
			best, bestScore = d, sc
		}
	}
	if best == nil {
		return 0, 0, errors.New("aucune définition disponible sur l'écran virtuel")
	}
	if best.w() == m.W && best.h() == m.H {
		return m.W, m.H, nil
	}
	r, _, _ := pChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(utf16Ptr(m.Device))), uintptr(unsafe.Pointer(best)), 0, 0x1 /*CDS_UPDATEREGISTRY*/, 0)
	if int32(r) != 0 {
		return m.W, m.H, fmt.Errorf("changement refusé (code %d)", int32(r))
	}
	return best.w(), best.h(), nil
}
