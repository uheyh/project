//go:build !windows

package main

// Implémentation de test (Linux/macOS) : écran factice animé, entrées journalisées.
// Le vrai serveur est la version Windows.

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func platformInit()        { logf("MODE TEST : plateforme non Windows, écran simulé") }
func keepAwake(bool)       {}
func vigemAvailable() bool { return false }
func vigemUpdate(PadState) {}

var fakeW, fakeH = 1920, 1080

func listMonitors() []Monitor {
	return []Monitor{{W: fakeW, H: fakeH, Primary: true, Device: "TEST"}, {X: fakeW, W: virtW, H: virtH, Device: "VIRT", Virtual: true}}
}

func touchAvailable() bool { return true }
func touchSend(cmds []touchCmd) {
	for _, c := range cmds {
		if c.kind != 1 {
			logf("[test] tactile %d doigt %d -> %d,%d", c.kind, c.id, c.x, c.y)
		}
	}
}
func isWin11() bool { return true }
func setPhoneMode(m Monitor, pw, ph float64, target int) (int, int, error) {
	if pw >= ph {
		virtW, virtH = int(float64(target)*pw/ph)/8*8, target
	} else {
		virtW, virtH = target, int(float64(target)*ph/pw)/8*8
	}
	logf("[test] écran virtuel -> %dx%d", virtW, virtH)
	return virtW, virtH, nil
}

var virtW, virtH = 1560, 720

func showError(m string)               { logf("[erreur] %s", m) }
func hideCmd(c *exec.Cmd)              {}
func openDashboard(u string)           { logf("[test] ouvrir %s", u) }
func openFolder(p string)              { logf("[test] dossier %s", p) }
func downloadsDir() string             { return filepath.Join(os.TempDir(), "NovaRemote-recus") }
func lockPC()                          { logf("[test] verrouillage") }
func setAutostart(on bool) error       { fakeAuto = on; return nil }
func autostartEnabled() bool           { return fakeAuto }
func runElevatedScript(string) error   { logf("[test] script admin"); return nil }
func batteryStatus() (int, bool, bool) { return 76, false, true }
func clipboardSet(t string) error      { fakeClip = t; return nil }
func clipboardGet() string             { return fakeClip }
func iconPNG(p string, size int) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	h := 0
	for _, c := range p {
		h = h*31 + int(c)
	}
	col := color.RGBA{uint8(h), uint8(h >> 8), uint8(h >> 16), 255}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, col)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes(), nil
}
func listApps() []AppEntry {
	return []AppEntry{{Name: "Explorateur", Path: "explorer", Kind: "files"}, {Name: "Paramètres", Path: "ms-settings:", Kind: "settings"},
		{Name: "Google Chrome", Path: "chrome"}, {Name: "Discord", Path: "discord"}, {Name: "Spotify", Path: "spotify"},
		{Name: "Steam", Path: "steam"}, {Name: "Visual Studio Code", Path: "code"}, {Name: "Word", Path: "word"}}
}
func listWindows() []WinEntry {
	return []WinEntry{{H: 101, Title: "Google Chrome – Accueil", Path: "chrome.exe"}, {H: 102, Title: "Discord", Path: "discord.exe"}}
}
func activateWindow(h uint64, m *Monitor) { logf("[test] fenêtre %d", h) }
func closeWindow(h uint64)                { logf("[test] fermer %d", h) }
func launchApp(a AppEntry, m *Monitor) error {
	logf("[test] lancer %s", a.Name)
	return nil
}

var fakeAuto bool
var fakeClip = "texte du PC"

type touchCmd struct {
	kind int
	id   int
	x, y int
}

type fakeCapturer struct{ start time.Time }

func newCapturer() Capturer { return &fakeCapturer{time.Now()} }

func (f *fakeCapturer) Capture(m Monitor, w, h int, cursor bool) (*image.RGBA, error) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	t := time.Since(f.start).Seconds()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 120, 255})
		}
	}
	cx := int((0.5 + 0.4*sin(t)) * float64(w))
	for y := h/2 - 40; y < h/2+40; y++ {
		for x := cx - 40; x < cx+40; x++ {
			if x >= 0 && x < w {
				img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	mx, my := int(float64(fakeX)/float64(m.W)*float64(w)), int(float64(fakeY)/float64(m.H)*float64(h))
	for i := 0; i < 12; i++ {
		if mx+i < w && my+i < h && mx >= 0 && my >= 0 {
			img.SetRGBA(mx+i, my+i, color.RGBA{255, 0, 0, 255})
			img.SetRGBA(mx, my+i, color.RGBA{255, 0, 0, 255})
		}
	}
	return img, nil
}
func (f *fakeCapturer) Close() {}

func sin(x float64) float64 {
	// petite approximation pour éviter d'importer math ici
	for x > 3.14159 {
		x -= 6.28318
	}
	return x - x*x*x/6 + x*x*x*x*x/120
}

var fakeX, fakeY = 960, 540

func setCursorPos(x, y int)     { fakeX, fakeY = x, y; logf("[test] curseur -> %d,%d", x, y) }
func mouseMoveRel(dx, dy int)   { fakeX += dx; fakeY += dy }
func mouseButton(b int, d bool) { logf("[test] bouton %d appuyé=%v", b, d) }
func mouseWheel(dy, dx int)     { logf("[test] molette %d %d", dy, dx) }
func keyVK(vk uint16, d bool)   { logf("[test] touche 0x%02X appuyée=%v", vk, d) }
func keyScan(sc uint16, d bool) { logf("[test] scancode 0x%02X appuyé=%v", sc, d) }
func typeText(s string)         { logf("[test] texte %q", s) }
func focusIsTextField() bool    { return true }
