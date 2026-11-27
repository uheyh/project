package main

// Connexion depuis n'importe où, sans compte ni réglage :
//  - un tunnel Cloudflare gratuit (cloudflared) donne une adresse https publique au PC ;
//  - l'adresse est annoncée sur un canal ntfy.sh secret, dérivé du code d'appairage ;
//  - le téléphone lit ce canal, essaie d'abord le réseau local, sinon passe par Internet.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	netMu       sync.Mutex
	tunnelURL   string
	tunnelState = "arrêté"
	announced   time.Time
	announceErr string
	tunnelCmd   *exec.Cmd
	internetGen int
)

func internetStatus() map[string]any {
	netMu.Lock()
	defer netMu.Unlock()
	a := ""
	if !announced.IsZero() {
		a = announced.Format("15:04")
	}
	return map[string]any{"url": tunnelURL, "state": tunnelState, "announced": a, "announceErr": announceErr, "off": cfg.InternetOff}
}

func setTunnel(state, url string) {
	netMu.Lock()
	tunnelState, tunnelURL = state, url
	netMu.Unlock()
}

func cloudflaredPath() string {
	name := "cloudflared"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(appDir, name)
}

func downloadCloudflared(dst string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("cloudflared absent")
	}
	url := "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-amd64.exe"
	c := &http.Client{Timeout: 5 * time.Minute}
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("téléchargement : HTTP %d", resp.StatusCode)
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	f.Close()
	return os.Rename(tmp, dst)
}

var urlRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

func startInternet() {
	netMu.Lock()
	internetGen++
	gen := internetGen
	off := cfg.InternetOff
	netMu.Unlock()
	go announceLoop(gen)
	if off {
		setTunnel("désactivé", "")
		return
	}
	go tunnelLoop(gen)
}

func stopInternet() {
	netMu.Lock()
	internetGen++
	c := tunnelCmd
	netMu.Unlock()
	if c != nil && c.Process != nil {
		c.Process.Kill()
	}
	setTunnel("désactivé", "")
	go announceLoop(internetGenNow())
}

func internetGenNow() int {
	netMu.Lock()
	defer netMu.Unlock()
	return internetGen
}

func tunnelLoop(gen int) {
	for internetGenNow() == gen {
		path := cloudflaredPath()
		if _, err := os.Stat(path); err != nil {
			setTunnel("téléchargement du module Internet…", "")
			logf("Téléchargement du module Internet (Cloudflare)…")
			if err := downloadCloudflared(path); err != nil {
				setTunnel("échec du téléchargement — nouvel essai dans 1 min", "")
				logf("Module Internet : %v", err)
				time.Sleep(time.Minute)
				continue
			}
		}
		setTunnel("connexion à Internet…", "")
		cmd := exec.Command(path, "tunnel", "--no-autoupdate", "--url", fmt.Sprintf("http://127.0.0.1:%d", cfg.Port))
		hideCmd(cmd)
		stderr, _ := cmd.StderrPipe()
		cmd.Stdout = io.Discard
		if err := cmd.Start(); err != nil {
			setTunnel("erreur au lancement — nouvel essai", "")
			logf("Module Internet : %v", err)
			time.Sleep(30 * time.Second)
			continue
		}
		netMu.Lock()
		tunnelCmd = cmd
		netMu.Unlock()
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if u := urlRe.FindString(sc.Text()); u != "" {
				setTunnel("en ligne", u)
				logf("Accessible par Internet : %s", u)
				go announce()
			}
		}
		cmd.Wait()
		if internetGenNow() != gen {
			return
		}
		setTunnel("coupé — reconnexion…", "")
		logf("Module Internet coupé, reconnexion dans 10 s")
		time.Sleep(10 * time.Second)
	}
}

// announce publie les adresses du PC sur le canal secret.
func announce() {
	lan, ts := localIPs()
	netMu.Lock()
	url := tunnelURL
	netMu.Unlock()
	msg, _ := json.Marshal(map[string]any{"app": "novaremote", "v": appVersion, "name": cfg.Name, "port": cfg.Port,
		"lan": append(lan, ts...), "url": url, "t": time.Now().Unix()})
	req, _ := http.NewRequest("POST", "https://ntfy.sh/"+topicFor(cfg.Code), bytes.NewReader(msg))
	req.Header.Set("Cache", "yes")
	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Do(req)
	netMu.Lock()
	defer netMu.Unlock()
	if err != nil {
		announceErr = err.Error()
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		announceErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return
	}
	announced, announceErr = time.Now(), ""
}

func announceLoop(gen int) {
	last := ""
	tick := 0
	for internetGenNow() == gen {
		lan, _ := localIPs()
		key := strings.Join(lan, ",")
		if key != last || tick%180 == 0 { // au changement de réseau, et toutes les 3 h
			last = key
			announce()
		}
		tick++
		time.Sleep(time.Minute)
	}
}
