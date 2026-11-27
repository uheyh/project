package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ---------- Anti-bruteforce ----------

var (
	failMu sync.Mutex
	fails  = map[string]int{}
	lockTo = map[string]time.Time{}
)

func blocked(ip string) bool {
	failMu.Lock()
	defer failMu.Unlock()
	t, ok := lockTo[ip]
	return ok && time.Now().Before(t)
}

func failed(ip string) {
	failMu.Lock()
	defer failMu.Unlock()
	fails[ip]++
	if fails[ip] >= 6 {
		lockTo[ip] = time.Now().Add(3 * time.Minute)
		fails[ip] = 0
		logf("Trop d'essais depuis %s : bloqué 3 minutes", ip)
	}
}

// ---------- Sessions ----------

type inMsg struct {
	T    string      `json:"t"`
	Code string      `json:"code"`
	X    float64     `json:"x"`
	Y    float64     `json:"y"`
	Dx   float64     `json:"dx"`
	Dy   float64     `json:"dy"`
	B    int         `json:"b"`
	N    int         `json:"n"`
	S    string      `json:"s"`
	K    string      `json:"k"`
	A    string      `json:"a"`
	Keys []string    `json:"keys"`
	Q    int         `json:"q"`
	W    int         `json:"w"`
	Fps  int         `json:"fps"`
	Mon  int         `json:"mon"`
	Ts   float64     `json:"ts"`
	I    int         `json:"i"`
	H    uint64      `json:"h,string"`
	P    [][]float64 `json:"p"`
	G    string      `json:"g"`
	Lvl  int         `json:"lvl"`
	Dev  string      `json:"dev"`
	PB   int         `json:"pb"`
	LT   float64     `json:"lt"`
	RT   float64     `json:"rt"`
	LX   float64     `json:"lx"`
	LY   float64     `json:"ly"`
	RX   float64     `json:"rx"`
	RY   float64     `json:"ry"`
}

type touchInfo struct {
	t     time.Time
	x, y  int
	moved bool
}

type Session struct {
	ws       *WSConn
	ip       string
	remote   bool
	device   string
	since    time.Time
	closed   atomic.Bool
	inflight atomic.Int32
	force    atomic.Bool
	tablet   atomic.Bool
	autoKbd  atomic.Bool

	mu       sync.Mutex
	quality  int
	maxW     int
	fps      int
	mon      int
	touches  map[int]*touchInfo
	heldKeys map[uint16]bool
	heldBtn  map[int]bool
	padHeld  map[string]bool
	pad      PadState
	apps     []AppEntry
}

var (
	sessMu   sync.Mutex
	sessions = map[*Session]bool{}
)

func sessionList() []map[string]any {
	sessMu.Lock()
	defer sessMu.Unlock()
	out := []map[string]any{}
	for s := range sessions {
		out = append(out, map[string]any{"ip": s.ip, "remote": s.remote, "device": s.device, "since": s.since.Format("15:04")})
	}
	return out
}

func (s *Session) send(v any) {
	b, _ := json.Marshal(v)
	if err := s.ws.WriteText(b); err != nil {
		s.closed.Store(true)
	}
}

func (s *Session) monitor() Monitor {
	mons := monitors()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mon < 0 || s.mon >= len(mons) {
		s.mon = 0
	}
	return mons[s.mon]
}

func (s *Session) toPx(x, y float64) (int, int) {
	mo := s.monitor()
	return mo.X + int(clamp01(x)*float64(mo.W-1)), mo.Y + int(clamp01(y)*float64(mo.H-1))
}

func monsJSON() []map[string]any {
	out := []map[string]any{}
	for i, mo := range monitors() {
		out = append(out, map[string]any{"i": i, "w": mo.W, "h": mo.H, "primary": mo.Primary, "virtual": mo.Virtual})
	}
	return out
}

func handleWS(w http.ResponseWriter, r *http.Request) {
	ip, remote := clientIP(r)
	if blocked(ip) {
		http.Error(w, "trop d'essais, réessaie plus tard", http.StatusTooManyRequests)
		return
	}
	ws, err := wsUpgrade(w, r)
	if err != nil {
		return
	}
	defer ws.Close()

	ws.conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	op, data, err := ws.ReadMessage()
	if err != nil || op != opText {
		return
	}
	var m inMsg
	json.Unmarshal(data, &m)
	if m.T != "auth" || !codeOK(m.Code) {
		failed(ip)
		b, _ := json.Marshal(map[string]any{"t": "err", "code": "auth", "m": "Code d'appairage incorrect"})
		ws.WriteText(b)
		time.Sleep(300 * time.Millisecond)
		return
	}
	ws.conn.SetReadDeadline(time.Time{})

	s := &Session{ws: ws, ip: ip, remote: remote, device: m.Dev, since: time.Now(), quality: 70, maxW: 1600, fps: 30,
		touches: map[int]*touchInfo{}, heldKeys: map[uint16]bool{}, heldBtn: map[int]bool{}, padHeld: map[string]bool{}}
	via := "réseau local"
	if remote {
		via = "Internet"
	}
	logf("Connecté : %s (%s, %s)", nonEmpty(s.device, "téléphone"), ip, via)
	sessMu.Lock()
	sessions[s] = true
	first := len(sessions) == 1
	sessMu.Unlock()
	if first {
		keepAwake(true)
	}
	defer func() {
		s.closed.Store(true)
		s.releaseAll()
		sessMu.Lock()
		delete(sessions, s)
		last := len(sessions) == 0
		sessMu.Unlock()
		if last {
			keepAwake(false)
		}
		logf("Déconnecté : %s", nonEmpty(s.device, ip))
	}()

	if i, _, ok := phoneMonitor(); ok {
		s.mon = i
	}
	s.send(map[string]any{"t": "hello", "name": cfg.Name, "version": appVersion, "mons": monsJSON(), "mon": s.mon,
		"vigem": vigemAvailable() && !cfg.ForceKeyboardPad, "touch": touchAvailable(), "remote": remote})
	s.sendSys()

	go s.streamLoop()
	go s.padLoop()
	go s.kbdWatch()
	go func() {
		for !s.closed.Load() {
			time.Sleep(30 * time.Second)
			s.sendSys()
		}
	}()

	for {
		op, data, err := ws.ReadMessage()
		if err != nil {
			break
		}
		if op != opText {
			continue
		}
		var m inMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		s.handle(&m)
	}
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (s *Session) sendSys() {
	pct, ac, has := batteryStatus()
	_, pm, hasPhone := phoneMonitor()
	res := map[string]any{"t": "sys", "batt": pct, "ac": ac, "hasBatt": has, "phoneScreen": hasPhone, "name": cfg.Name}
	if hasPhone {
		res["pw"], res["ph"] = pm.W, pm.H
	}
	s.send(res)
}

func (s *Session) setButton(b int, down bool) {
	s.mu.Lock()
	if down {
		s.heldBtn[b] = true
	} else {
		delete(s.heldBtn, b)
	}
	s.mu.Unlock()
	mouseButton(b, down)
}

func (s *Session) setKey(vk uint16, down bool) {
	s.mu.Lock()
	if down {
		s.heldKeys[vk] = true
	} else {
		delete(s.heldKeys, vk)
	}
	s.mu.Unlock()
	keyVK(vk, down)
}

func (s *Session) releaseAll() {
	s.mu.Lock()
	keys, btns := s.heldKeys, s.heldBtn
	s.heldKeys, s.heldBtn = map[uint16]bool{}, map[int]bool{}
	s.mu.Unlock()
	for vk := range keys {
		keyVK(vk, false)
	}
	for b := range btns {
		mouseButton(b, false)
	}
	s.applyPad(PadState{})
	touchSend([]touchCmd{{kind: 3}})
}

func (s *Session) afterClick() {
	go func() {
		time.Sleep(280 * time.Millisecond)
		if s.closed.Load() {
			return
		}
		if focusIsTextField() {
			s.autoKbd.Store(true)
			s.send(map[string]any{"t": "kbd", "show": true})
		}
	}()
}

func (s *Session) kbdWatch() {
	for !s.closed.Load() {
		time.Sleep(900 * time.Millisecond)
		if s.autoKbd.Load() && !focusIsTextField() {
			s.autoKbd.Store(false)
			s.send(map[string]any{"t": "kbd", "show": false})
		}
	}
}

func pressCombo(names []string) {
	var vks []uint16
	for _, k := range names {
		if vk, isMouse, _, ok := lookupKey(k); ok && !isMouse {
			vks = append(vks, vk)
		}
	}
	for _, vk := range vks {
		keyVK(vk, true)
		time.Sleep(6 * time.Millisecond)
	}
	for i := len(vks) - 1; i >= 0; i-- {
		keyVK(vks[i], false)
	}
}

func gesture(g string) {
	notif := []string{"win", "a"}
	if isWin11() {
		notif = []string{"win", "n"}
	}
	m := map[string][]string{
		"edge_left": {"alt", "left"}, "edge_right": notif, "edge_bottom": {"win"},
		"three_up": {"win", "tab"}, "three_down": {"win", "d"},
		"three_left": {"alt", "tab"}, "three_right": {"alt", "shift", "tab"},
		"bring": {"win", "shift", "right"}, "back": {"alt", "left"}, "start": {"win"},
		"tasks": {"win", "tab"}, "desktop": {"win", "d"}, "close": {"alt", "f4"},
		"search": {"win", "s"}, "snip": {"win", "shift", "s"},
	}
	if k, ok := m[g]; ok {
		pressCombo(k)
	}
}

// phoneScreen : met l'écran virtuel au format du téléphone (paysage ou portrait).
func (s *Session) phoneScreen(pw, ph float64, lvl int) {
	if pw < 100 || ph < 100 {
		return
	}
	idx, vm, ok := phoneMonitor()
	if !ok {
		s.send(map[string]any{"t": "vdisp", "ok": false, "none": true})
		return
	}
	target := map[int]int{0: 720, 1: 600, 2: 480}[lvl]
	if target == 0 {
		target = 600
	}
	w, h, err := setPhoneMode(vm, pw, ph, target)
	time.Sleep(500 * time.Millisecond)
	refreshMonitors()
	for i, mo := range monitors() {
		if mo.Device == vm.Device {
			idx = i
		}
	}
	s.mu.Lock()
	s.mon = idx
	s.mu.Unlock()
	res := map[string]any{"t": "vdisp", "ok": err == nil, "idx": idx, "w": w, "h": h}
	if err != nil {
		res["m"] = err.Error()
		logf("Écran téléphone : %v", err)
	} else {
		logf("Écran téléphone : %dx%d", w, h)
	}
	s.send(map[string]any{"t": "mons", "mons": monsJSON()})
	s.send(res)
	s.force.Store(true)
}

func (s *Session) targetMonitor() *Monitor {
	m := s.monitor()
	return &m
}

func (s *Session) handle(m *inMsg) {
	switch m.T {
	case "ack":
		if s.inflight.Add(-1) < 0 {
			s.inflight.Store(0)
		}
	case "ping":
		s.send(map[string]any{"t": "pong", "ts": m.Ts})
	case "cfg":
		s.mu.Lock()
		if m.Q >= 10 && m.Q <= 95 {
			s.quality = m.Q
		}
		if m.W >= 0 {
			s.maxW = m.W
		}
		if m.Fps >= 5 && m.Fps <= 60 {
			s.fps = m.Fps
		}
		s.mu.Unlock()
		if m.Mon >= 0 && m.Mon < len(monitors()) {
			s.mu.Lock()
			s.mon = m.Mon
			s.mu.Unlock()
		}
		s.force.Store(true)
	case "refresh":
		s.force.Store(true)
	case "mode":
		s.tablet.Store(m.S == "tablet")
		s.force.Store(true)
	case "phone":
		go s.phoneScreen(m.X, m.Y, m.Lvl)
	case "mm":
		setCursorPos(s.toPx(m.X, m.Y))
	case "mr":
		mouseMoveRel(int(m.Dx), int(m.Dy))
	case "md":
		s.setButton(m.B, true)
	case "mu":
		s.setButton(m.B, false)
		if m.B == 0 {
			s.afterClick()
		}
	case "click":
		n := max(1, min(3, m.N))
		for i := 0; i < n; i++ {
			mouseButton(m.B, true)
			time.Sleep(12 * time.Millisecond)
			mouseButton(m.B, false)
			if i < n-1 {
				time.Sleep(40 * time.Millisecond)
			}
		}
		if m.B == 0 {
			s.afterClick()
		}
	case "wh":
		mouseWheel(int(m.Dy), int(m.Dx))
	case "txt":
		if len(m.S) > 0 && len(m.S) < 4096 {
			typeText(m.S)
		}
	case "key":
		vk, isMouse, btn, ok := lookupKey(m.K)
		if !ok {
			return
		}
		switch m.A {
		case "down":
			if isMouse {
				s.setButton(btn, true)
			} else {
				s.setKey(vk, true)
			}
		case "up":
			if isMouse {
				s.setButton(btn, false)
			} else {
				s.setKey(vk, false)
			}
		default:
			if isMouse {
				mouseButton(btn, true)
				mouseButton(btn, false)
			} else {
				keyVK(vk, true)
				time.Sleep(8 * time.Millisecond)
				keyVK(vk, false)
			}
		}
	case "combo":
		pressCombo(m.Keys)
	case "td":
		x, y := s.toPx(m.X, m.Y)
		s.mu.Lock()
		s.touches[m.I] = &touchInfo{t: time.Now(), x: x, y: y}
		s.mu.Unlock()
		touchSend([]touchCmd{{kind: 0, id: m.I, x: x, y: y}})
	case "tm":
		var cmds []touchCmd
		for _, p := range m.P {
			if len(p) >= 3 {
				x, y := s.toPx(p[1], p[2])
				cmds = append(cmds, touchCmd{kind: 1, id: int(p[0]), x: x, y: y})
			}
		}
		s.mu.Lock()
		for _, c := range cmds {
			if ti, ok := s.touches[c.id]; ok && !ti.moved && (abs(float64(c.x-ti.x)) > 12 || abs(float64(c.y-ti.y)) > 12) {
				ti.moved = true
			}
		}
		s.mu.Unlock()
		touchSend(cmds)
	case "tu":
		s.mu.Lock()
		ti := s.touches[m.I]
		delete(s.touches, m.I)
		s.mu.Unlock()
		touchSend([]touchCmd{{kind: 2, id: m.I}})
		if ti != nil && !ti.moved && time.Since(ti.t) < 400*time.Millisecond {
			s.afterClick()
		}
	case "tc":
		s.mu.Lock()
		s.touches = map[int]*touchInfo{}
		s.mu.Unlock()
		touchSend([]touchCmd{{kind: 3}})
	case "gesture":
		go gesture(m.G)
	case "pad":
		s.applyPad(PadState{B: m.PB, LT: m.LT, RT: m.RT, LX: m.LX, LY: m.LY, RX: m.RX, RY: m.RY})
	case "apps":
		go s.sendApps()
	case "launch":
		s.mu.Lock()
		var a *AppEntry
		if m.I >= 0 && m.I < len(s.apps) {
			a = &s.apps[m.I]
		}
		s.mu.Unlock()
		if a != nil {
			logf("Lancement : %s", a.Name)
			if err := launchApp(*a, s.targetMonitor()); err != nil {
				s.send(map[string]any{"t": "toast", "m": "Impossible d'ouvrir " + a.Name})
			}
		}
	case "wins":
		go s.sendWins()
	case "win":
		if m.A == "close" {
			closeWindow(m.H)
			go func() { time.Sleep(400 * time.Millisecond); s.sendWins() }()
		} else {
			activateWindow(m.H, s.targetMonitor())
		}
	case "clip_set":
		if err := clipboardSet(m.S); err == nil && m.A == "paste" {
			time.Sleep(60 * time.Millisecond)
			pressCombo([]string{"ctrl", "v"})
		}
	case "clip_get":
		s.send(map[string]any{"t": "clip", "s": clipboardGet()})
	case "sys":
		s.sendSys()
	case "lock":
		logf("Verrouillage du PC demandé par %s", nonEmpty(s.device, s.ip))
		lockPC()
	case "open_uploads":
		os.MkdirAll(downloadsDir(), 0755)
		launchApp(AppEntry{Name: "Fichiers reçus", Path: downloadsDir()}, s.targetMonitor())
	}
}

func (s *Session) sendApps() {
	apps := listApps()
	s.mu.Lock()
	s.apps = apps
	s.mu.Unlock()
	list := make([]map[string]any, 0, len(apps))
	for i, a := range apps {
		ip := a.Icon
		if ip == "" {
			ip = a.Path
		}
		list = append(list, map[string]any{"i": i, "n": a.Name, "ic": iconID(ip), "k": a.Kind})
	}
	s.send(map[string]any{"t": "apps", "list": list})
}

func (s *Session) sendWins() {
	wins := listWindows()
	list := make([]map[string]any, 0, len(wins))
	for _, w := range wins {
		list = append(list, map[string]any{"h": fmt.Sprint(w.H), "title": w.Title, "ic": iconID(w.Path), "app": strings.TrimSuffix(filepath.Base(w.Path), ".exe")})
	}
	s.send(map[string]any{"t": "wins", "list": list})
}

// ---------- Fichiers envoyés depuis le téléphone ----------

func safeName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, n)
	if n == "" || n == "." || n == ".." {
		n = "fichier"
	}
	return n
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Headers", "X-Nova-Code, Content-Type")
		return
	}
	ip, _ := clientIP(r)
	if r.Method != http.MethodPost || blocked(ip) {
		http.Error(w, "refusé", http.StatusForbidden)
		return
	}
	if !codeOK(requestCode(r)) {
		failed(ip)
		http.Error(w, "code", http.StatusForbidden)
		return
	}
	dir := downloadsDir()
	os.MkdirAll(dir, 0755)
	name := safeName(r.URL.Query().Get("name"))
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	dst := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
	f, err := os.Create(dst)
	if err != nil {
		http.Error(w, "écriture impossible", 500)
		return
	}
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, 4<<30))
	f.Close()
	if err != nil {
		os.Remove(dst)
		http.Error(w, "transfert interrompu", 500)
		return
	}
	logf("Fichier reçu : %s (%.1f Mo)", filepath.Base(dst), float64(n)/1e6)
	addReceived(filepath.Base(dst), n)
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "name": filepath.Base(dst)})
}

var (
	recvMu sync.Mutex
	recv   []map[string]any
)

func addReceived(name string, size int64) {
	recvMu.Lock()
	recv = append([]map[string]any{{"name": name, "size": size, "t": time.Now().Format("15:04")}}, recv...)
	if len(recv) > 20 {
		recv = recv[:20]
	}
	recvMu.Unlock()
}

// ---------- Manette ----------

var padBits = []struct {
	name string
	bit  int
}{
	{"UP", 0x1}, {"DOWN", 0x2}, {"LEFT", 0x4}, {"RIGHT", 0x8}, {"START", 0x10}, {"BACK", 0x20},
	{"LS", 0x40}, {"RS", 0x80}, {"LB", 0x100}, {"RB", 0x200}, {"GUIDE", 0x400},
	{"A", 0x1000}, {"B", 0x2000}, {"X", 0x4000}, {"Y", 0x8000},
}

func (s *Session) applyPad(p PadState) {
	s.mu.Lock()
	s.pad = p
	s.mu.Unlock()
	if vigemAvailable() && !cfg.ForceKeyboardPad {
		vigemUpdate(p)
		return
	}
	want := map[string]bool{}
	for _, pb := range padBits {
		if p.B&pb.bit != 0 {
			want[pb.name] = true
		}
	}
	if p.LT > 0.5 {
		want["LT"] = true
	}
	if p.RT > 0.5 {
		want["RT"] = true
	}
	const dz = 0.4
	if p.LY > dz {
		want["LS_UP"] = true
	}
	if p.LY < -dz {
		want["LS_DOWN"] = true
	}
	if p.LX < -dz {
		want["LS_LEFT"] = true
	}
	if p.LX > dz {
		want["LS_RIGHT"] = true
	}
	s.mu.Lock()
	var downs, ups []string
	for k := range want {
		if !s.padHeld[k] {
			downs = append(downs, k)
			s.padHeld[k] = true
		}
	}
	for k := range s.padHeld {
		if !want[k] {
			ups = append(ups, k)
			delete(s.padHeld, k)
		}
	}
	s.mu.Unlock()
	sort.Strings(ups)
	sort.Strings(downs)
	press := func(name string, down bool) {
		kn := strings.ToLower(strings.TrimSpace(cfg.GamepadKeys[name]))
		if sc, ok := physScan[kn]; ok {
			keyScan(sc, down)
			return
		}
		vk, isMouse, btn, ok := lookupKey(kn)
		if !ok {
			return
		}
		if isMouse {
			mouseButton(btn, down)
		} else {
			keyVK(vk, down)
		}
	}
	for _, k := range ups {
		press(k, false)
	}
	for _, k := range downs {
		press(k, true)
	}
}

func (s *Session) padLoop() {
	t := time.NewTicker(16 * time.Millisecond)
	defer t.Stop()
	var accX, accY float64
	for range t.C {
		if s.closed.Load() {
			return
		}
		if vigemAvailable() && !cfg.ForceKeyboardPad {
			continue
		}
		s.mu.Lock()
		rx, ry := s.pad.RX, s.pad.RY
		s.mu.Unlock()
		const dz = 0.12
		if abs(rx) < dz && abs(ry) < dz {
			accX, accY = 0, 0
			continue
		}
		sp := cfg.MouseStickSpeed
		accX += rx * abs(rx) * sp
		accY += -ry * abs(ry) * sp
		dx, dy := int(accX), int(accY)
		accX -= float64(dx)
		accY -= float64(dy)
		if dx != 0 || dy != 0 {
			mouseMoveRel(dx, dy)
		}
	}
}

// ---------- Vidéo ----------

func (s *Session) streamLoop() {
	cap := newCapturer()
	defer cap.Close()
	var prev []byte
	var lastSent, waitSince time.Time
	buf := new(bytes.Buffer)
	for !s.closed.Load() {
		if s.inflight.Load() >= 2 {
			if waitSince.IsZero() {
				waitSince = time.Now()
			} else if time.Since(waitSince) > 3*time.Second {
				s.inflight.Store(0)
			}
			time.Sleep(4 * time.Millisecond)
			continue
		}
		waitSince = time.Time{}
		s.mu.Lock()
		q, maxW, fps := s.quality, s.maxW, s.fps
		s.mu.Unlock()
		mo := s.monitor()
		start := time.Now()
		outW, outH := mo.W, mo.H
		long := max(outW, outH)
		if maxW > 0 && long > maxW {
			outW = outW * maxW / long
			outH = outH * maxW / long
		}
		outW &^= 1
		outH &^= 1
		img, err := cap.Capture(mo, outW, outH, !s.tablet.Load())
		if err != nil {
			time.Sleep(400 * time.Millisecond)
			continue
		}
		force := s.force.Swap(false)
		if !force && bytes.Equal(img.Pix, prev) && time.Since(lastSent) < 2*time.Second {
			time.Sleep(15 * time.Millisecond)
			continue
		}
		prev = img.Pix
		buf.Reset()
		if jpeg.Encode(buf, img, &jpeg.Options{Quality: q}) != nil {
			continue
		}
		s.inflight.Add(1)
		if err := s.ws.WriteBinary(buf.Bytes()); err != nil {
			s.closed.Store(true)
			return
		}
		lastSent = time.Now()
		if d := time.Since(start); d < time.Second/time.Duration(fps) {
			time.Sleep(time.Second/time.Duration(fps) - d)
		}
	}
}
