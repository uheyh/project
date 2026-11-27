package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

const appVersion = "2.0.0"

//go:embed web
var webFS embed.FS

//go:embed pcui
var pcFS embed.FS

type Monitor struct {
	X, Y, W, H int
	Primary    bool
	Device     string
	Virtual    bool
}

type Capturer interface {
	Capture(m Monitor, outW, outH int, cursor bool) (*image.RGBA, error)
	Close()
}

type PadState struct {
	B                      int
	LT, RT, LX, LY, RX, RY float64
}

type AppEntry struct {
	Name, Path, Icon, Kind string
}

type WinEntry struct {
	H     uint64
	Title string
	Path  string
}

// ---------- Écrans (cache) ----------

var (
	monMu    sync.Mutex
	monCache []Monitor
	monTime  time.Time
)

func monitors() []Monitor {
	monMu.Lock()
	defer monMu.Unlock()
	if monCache == nil || time.Since(monTime) > 3*time.Second {
		monCache, monTime = listMonitors(), time.Now()
	}
	return append([]Monitor(nil), monCache...)
}

func refreshMonitors() {
	monMu.Lock()
	monCache = nil
	monMu.Unlock()
}

func phoneMonitor() (int, Monitor, bool) {
	for i, m := range monitors() {
		if m.Virtual {
			return i, m, true
		}
	}
	return -1, Monitor{}, false
}

// ---------- Configuration ----------

type Config struct {
	Port             int               `json:"port"`
	Code             string            `json:"code"`
	Name             string            `json:"name"`
	InternetOff      bool              `json:"internet_off"`
	MouseStickSpeed  float64           `json:"right_stick_mouse_speed"`
	ForceKeyboardPad bool              `json:"force_keyboard_gamepad"`
	GamepadKeys      map[string]string `json:"gamepad_keys"`
}

func defaultGamepadKeys() map[string]string {
	return map[string]string{
		"A": "space", "B": "c", "X": "r", "Y": "e",
		"LB": "q", "RB": "f", "LT": "mouse2", "RT": "mouse1",
		"START": "escape", "BACK": "tab", "LS": "shift", "RS": "v", "GUIDE": "win",
		"UP": "1", "DOWN": "2", "LEFT": "3", "RIGHT": "4",
		"LS_UP": "w", "LS_DOWN": "s", "LS_LEFT": "a", "LS_RIGHT": "d",
	}
}

var (
	cfg     Config
	cfgMu   sync.Mutex
	cfgPath string
	appDir  string
)

const codeAlphabet = "ABCDEFGHJKMNPQRSTVWXYZ23456789"

func newCode() string {
	b := make([]byte, 12)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		b[i] = codeAlphabet[n.Int64()]
	}
	return string(b)
}

func normCode(s string) string {
	var out []byte
	for _, c := range strings.ToUpper(s) {
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			out = append(out, byte(c))
		}
	}
	return string(out)
}

func prettyCode(c string) string {
	c = normCode(c)
	if len(c) != 12 {
		return c
	}
	return c[:4] + "-" + c[4:8] + "-" + c[8:]
}

func codeOK(s string) bool {
	cfgMu.Lock()
	want := normCode(cfg.Code)
	cfgMu.Unlock()
	got := normCode(s)
	return len(got) == len(want) && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// Canal d'annonce : dérivé du code, donc introuvable sans lui.
func topicFor(code string) string {
	h := sha256.Sum256([]byte("novaremote:" + normCode(code)))
	return "novaremote_" + hex.EncodeToString(h[:])[:32]
}

func loadConfig() {
	exe, _ := os.Executable()
	appDir = filepath.Dir(exe)
	cfgPath = filepath.Join(appDir, "novaremote-config.json")
	host, _ := os.Hostname()
	cfg = Config{Port: 8765, Name: host, MouseStickSpeed: 18, GamepadKeys: defaultGamepadKeys()}
	if b, err := os.ReadFile(cfgPath); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			logf("Réglages illisibles (%v), valeurs par défaut utilisées", err)
		}
	}
	def := defaultGamepadKeys()
	if cfg.GamepadKeys == nil {
		cfg.GamepadKeys = def
	}
	for k, v := range def {
		if _, ok := cfg.GamepadKeys[k]; !ok {
			cfg.GamepadKeys[k] = v
		}
	}
	if len(normCode(cfg.Code)) != 12 {
		cfg.Code = newCode()
	}
	if cfg.Port == 0 {
		cfg.Port = 8765
	}
	if cfg.MouseStickSpeed == 0 {
		cfg.MouseStickSpeed = 18
	}
	if cfg.Name == "" {
		cfg.Name = "Mon PC"
	}
	saveConfig()
}

func saveConfig() {
	cfgMu.Lock()
	b, _ := json.MarshalIndent(cfg, "", "  ")
	cfgMu.Unlock()
	os.WriteFile(cfgPath, b, 0600)
}

// ---------- Journal ----------

type logLine struct {
	N int    `json:"n"`
	T string `json:"t"`
	M string `json:"m"`
}

var (
	logMu   sync.Mutex
	logBuf  []logLine
	logN    int
	logFile *os.File
)

func logf(f string, a ...any) {
	msg := fmt.Sprintf(f, a...)
	t := time.Now().Format("15:04:05")
	logMu.Lock()
	logN++
	logBuf = append(logBuf, logLine{logN, t, msg})
	if len(logBuf) > 400 {
		logBuf = logBuf[len(logBuf)-400:]
	}
	if logFile != nil {
		fmt.Fprintf(logFile, "[%s] %s\n", t, msg)
	}
	logMu.Unlock()
	fmt.Printf("[%s] %s\n", t, msg)
}

func logsSince(n int) []logLine {
	logMu.Lock()
	defer logMu.Unlock()
	var out []logLine
	for _, l := range logBuf {
		if l.N > n {
			out = append(out, l)
		}
	}
	return out
}

// ---------- Utilitaires ----------

func utf16Encode(s string) []uint16 { return utf16.Encode([]rune(s)) }
func utf16Decode(u []uint16) []rune { return utf16.Decode(u) }
func clamp01(v float64) float64     { return max(0, min(1, v)) }
func abs(v float64) float64         { return max(v, -v) }
func toU8(v float64) uint8          { return uint8(clamp01(v) * 255) }
func toS16(v float64) int16         { return int16(max(-1, min(1, v)) * 32767) }

func localIPs() (lan, tailscale []string) {
	_, ts, _ := net.ParseCIDR("100.64.0.0/10")
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			if ts.Contains(ipn.IP) {
				tailscale = append(tailscale, ipn.IP.String())
			} else if !ipn.IP.IsLinkLocalUnicast() {
				lan = append(lan, ipn.IP.String())
			}
		}
	}
	return
}

// IP réelle du client (derrière le tunnel Cloudflare, l'adresse est locale)
func clientIP(r *http.Request) (string, bool) {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		if cf := r.Header.Get("Cf-Connecting-Ip"); cf != "" {
			return cf, true
		}
	}
	return h, r.Header.Get("Cf-Ray") != ""
}

func requestCode(r *http.Request) string {
	if c := r.Header.Get("X-Nova-Code"); c != "" {
		return c
	}
	return r.URL.Query().Get("k")
}

// ---------- HTTP public (téléphone) ----------

func publicMux() *http.ServeMux {
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", handleWS)
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"app": "novaremote", "v": appVersion})
	})
	mux.HandleFunc("/icon/", handleIcon)
	mux.HandleFunc("/upload", handleUpload)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	return mux
}

func handleIcon(w http.ResponseWriter, r *http.Request) {
	if !codeOK(requestCode(r)) {
		http.Error(w, "code", http.StatusForbidden)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/icon/")
	path, ok := iconPath(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	b, err := cachedIcon(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(b)
}

var (
	iconMu    sync.Mutex
	iconIDs   = map[string]string{} // id -> chemin
	iconByP   = map[string]string{} // chemin -> id
	iconCache = map[string][]byte{}
)

func iconID(path string) string {
	if path == "" {
		return ""
	}
	iconMu.Lock()
	defer iconMu.Unlock()
	if id, ok := iconByP[strings.ToLower(path)]; ok {
		return id
	}
	h := sha256.Sum256([]byte(strings.ToLower(path)))
	id := hex.EncodeToString(h[:6])
	iconIDs[id] = path
	iconByP[strings.ToLower(path)] = id
	return id
}

func iconPath(id string) (string, bool) {
	iconMu.Lock()
	defer iconMu.Unlock()
	p, ok := iconIDs[id]
	return p, ok
}

func cachedIcon(path string) ([]byte, error) {
	iconMu.Lock()
	b, ok := iconCache[path]
	iconMu.Unlock()
	if ok {
		return b, nil
	}
	b, err := iconPNG(path, 128)
	if err != nil {
		return nil, err
	}
	iconMu.Lock()
	iconCache[path] = b
	iconMu.Unlock()
	return b, nil
}

// ---------- Démarrage ----------

func main() {
	defer func() {
		if r := recover(); r != nil {
			logf("ERREUR FATALE : %v", r)
			showError(fmt.Sprintf("NovaRemote a rencontré une erreur au démarrage :\n\n%v\n\nEnvoie ce message à ton assistant.", r))
			os.Exit(1)
		}
	}()
	background := flag.Bool("background", false, "démarrer sans ouvrir la fenêtre")
	port := flag.Int("port", 0, "port d'écoute (défaut 8765)")
	flag.Parse()

	loadConfig()
	if lf, err := os.OpenFile(filepath.Join(appDir, "novaremote.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644); err == nil {
		logFile = lf
	}
	if *port != 0 {
		cfg.Port = *port
		saveConfig()
	}
	dashURL := fmt.Sprintf("http://127.0.0.1:%d/", cfg.Port+1)

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		// Déjà lancé : on ouvre simplement sa fenêtre
		if resp, e := http.Get(dashURL + "api/hello"); e == nil {
			resp.Body.Close()
			openDashboard(dashURL)
			return
		}
		showError(fmt.Sprintf("Impossible d'utiliser le port %d.\nUn autre programme l'utilise peut-être.", cfg.Port))
		os.Exit(1)
	}
	dl, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Port+1))
	if err != nil {
		showError(fmt.Sprintf("Impossible d'ouvrir la fenêtre de contrôle (port %d).", cfg.Port+1))
	}

	platformInit()
	logf("NovaRemote %s démarré — code d'appairage %s", appVersion, prettyCode(cfg.Code))
	lan, _ := localIPs()
	logf("Réseau local : %s (port %d)", strings.Join(lan, ", "), cfg.Port)
	if _, m, ok := phoneMonitor(); ok {
		logf("Écran téléphone virtuel détecté (%dx%d)", m.W, m.H)
	}

	if dl != nil {
		go (&http.Server{Handler: dashboardMux(), ReadHeaderTimeout: 10 * time.Second}).Serve(dl)
		if !*background {
			go func() { time.Sleep(300 * time.Millisecond); openDashboard(dashURL) }()
		}
	}
	startInternet()

	srv := &http.Server{Handler: publicMux(), ReadHeaderTimeout: 15 * time.Second}
	if err := srv.Serve(ln); err != nil {
		showError(err.Error())
	}
}
