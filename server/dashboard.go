package main

// Fenêtre de contrôle du PC : servie uniquement sur 127.0.0.1, ouverte dans Edge en mode appli.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func dashboardMux() *http.ServeMux {
	sub, _ := fs.Sub(pcFS, "pcui")
	files := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	local := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			// protège contre les sites web qui essaieraient d'appeler la fenêtre de contrôle
			host := strings.Split(r.Host, ":")[0]
			if host != "127.0.0.1" && host != "localhost" {
				http.Error(w, "interdit", http.StatusForbidden)
				return
			}
			if r.Method == http.MethodPost && r.Header.Get("X-Nova-Local") != "1" {
				http.Error(w, "interdit", http.StatusForbidden)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			h(w, r)
		}
	}
	mux.HandleFunc("/api/hello", local(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	mux.HandleFunc("/api/status", local(func(w http.ResponseWriter, r *http.Request) {
		lan, ts := localIPs()
		_, pm, hasPhone := phoneMonitor()
		recvMu.Lock()
		rc := append([]map[string]any(nil), recv...)
		recvMu.Unlock()
		cfgMu.Lock()
		code, name, port := cfg.Code, cfg.Name, cfg.Port
		cfgMu.Unlock()
		pct, ac, has := batteryStatus()
		json.NewEncoder(w).Encode(map[string]any{
			"version": appVersion, "name": name, "code": prettyCode(code), "port": port,
			"lan": lan, "tailscale": ts, "internet": internetStatus(), "sessions": sessionList(),
			"phoneScreen": hasPhone, "phoneW": pm.W, "phoneH": pm.H, "monitors": monsJSON(),
			"autostart": autostartEnabled(), "received": rc, "uploads": downloadsDir(),
			"vigem": vigemAvailable(), "touch": touchAvailable(), "batt": pct, "ac": ac, "hasBatt": has,
		})
	}))
	mux.HandleFunc("/api/logs", local(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("since"))
		json.NewEncoder(w).Encode(logsSince(n))
	}))
	mux.HandleFunc("/api/action", local(func(w http.ResponseWriter, r *http.Request) {
		var a struct {
			A string `json:"a"`
			V string `json:"v"`
		}
		json.NewDecoder(r.Body).Decode(&a)
		res := map[string]any{"ok": true}
		switch a.A {
		case "newcode":
			cfgMu.Lock()
			cfg.Code = newCode()
			cfgMu.Unlock()
			saveConfig()
			logf("Nouveau code d'appairage : %s (les téléphones devront le saisir à nouveau)", prettyCode(cfg.Code))
			kickAll()
			go announce()
		case "rename":
			if v := strings.TrimSpace(a.V); v != "" && len(v) < 60 {
				cfgMu.Lock()
				cfg.Name = v
				cfgMu.Unlock()
				saveConfig()
				go announce()
			}
		case "autostart":
			if err := setAutostart(a.V == "on"); err != nil {
				res["ok"], res["m"] = false, err.Error()
			}
		case "internet":
			cfgMu.Lock()
			cfg.InternetOff = a.V != "on"
			cfgMu.Unlock()
			saveConfig()
			if a.V == "on" {
				startInternet()
			} else {
				stopInternet()
			}
		case "phone_setup":
			if err := runElevatedScript(vddScript); err != nil {
				res["ok"], res["m"] = false, err.Error()
			} else {
				logf("Installation de l'écran téléphone lancée (fenêtre PowerShell)")
				go func() {
					for i := 0; i < 60; i++ {
						time.Sleep(5 * time.Second)
						refreshMonitors()
						if _, m, ok := phoneMonitor(); ok {
							logf("Écran téléphone prêt (%dx%d)", m.W, m.H)
							return
						}
					}
				}()
			}
		case "open_uploads":
			os.MkdirAll(downloadsDir(), 0755)
			openFolder(downloadsDir())
		case "open_folder":
			openFolder(appDir)
		case "disconnect":
			kickAll()
		case "quit":
			logf("Fermeture de NovaRemote")
			kickAll()
			go func() {
				time.Sleep(300 * time.Millisecond)
				netMu.Lock()
				c := tunnelCmd
				netMu.Unlock()
				if c != nil && c.Process != nil {
					c.Process.Kill()
				}
				os.Exit(0)
			}()
		default:
			res["ok"], res["m"] = false, fmt.Sprintf("action inconnue %q", a.A)
		}
		json.NewEncoder(w).Encode(res)
	}))
	mux.Handle("/", local(func(w http.ResponseWriter, r *http.Request) { files.ServeHTTP(w, r) }))
	return mux
}

func kickAll() {
	sessMu.Lock()
	for s := range sessions {
		s.ws.Close()
	}
	sessMu.Unlock()
}

// Script d'installation de l'écran virtuel (lancé en administrateur).
const vddScript = `$Host.UI.RawUI.WindowTitle = 'NovaRemote - écran téléphone'
Write-Host ''
Write-Host '  NovaRemote : installation de l''écran téléphone' -ForegroundColor Cyan
Write-Host '  ------------------------------------------------'
$x = 'C:\VirtualDisplayDriver\vdd_settings.xml'
if (-not (Test-Path $x)) {
  Write-Host '  1/3 Installation du pilote Virtual Display Driver (gratuit)...'
  winget install --id=VirtualDrivers.Virtual-Display-Driver -e --accept-source-agreements --accept-package-agreements
} else { Write-Host '  1/3 Pilote déjà installé.' }
if (Test-Path $x) {
  Write-Host '  2/3 Ajout des résolutions pour téléphone...'
  Copy-Item $x "$x.avant-novaremote" -Force
  [xml]$doc = Get-Content $x -Raw
  $res = $doc.SelectSingleNode('//resolutions')
  if ($res -ne $null) {
    $list = @(@(1560,720),@(1300,600),@(1040,480),@(720,1560),@(600,1300),@(480,1040),
              @(1280,720),@(1066,600),@(854,480),@(720,1280),@(600,1066),@(480,854),
              @(960,720),@(800,600),@(720,960),@(600,800),@(1792,828),@(828,1792))
    foreach ($r in $list) {
      $w = [string]$r[0]; $h = [string]$r[1]; $found = $false
      foreach ($n in $res.SelectNodes('resolution')) {
        $nw = $n.SelectSingleNode('width'); $nh = $n.SelectSingleNode('height')
        if ($nw -ne $null -and $nh -ne $null -and $nw.InnerText -eq $w -and $nh.InnerText -eq $h) { $found = $true }
      }
      if (-not $found) {
        $e = $doc.CreateElement('resolution')
        foreach ($p in @(@('width',$w),@('height',$h),@('refresh_rate','60'))) {
          $c = $doc.CreateElement($p[0]); $c.InnerText = $p[1]; $e.AppendChild($c) | Out-Null
        }
        $res.AppendChild($e) | Out-Null
      }
    }
    $doc.Save($x)
  } else { Write-Host '  (section <resolutions> introuvable, résolutions par défaut gardées)' -ForegroundColor Yellow }
  Write-Host '  3/3 Redémarrage du pilote...'
  Get-PnpDevice -Class Display -ErrorAction SilentlyContinue | Where-Object { $_.FriendlyName -match 'Virtual Display|MttVDD|IddSample' } | ForEach-Object {
    Disable-PnpDevice -InstanceId $_.InstanceId -Confirm:$false -ErrorAction SilentlyContinue
    Start-Sleep -Seconds 2
    Enable-PnpDevice -InstanceId $_.InstanceId -Confirm:$false -ErrorAction SilentlyContinue
  }
  Write-Host ''
  Write-Host '  Terminé ! L''écran téléphone est prêt. Cette fenêtre se ferme toute seule.' -ForegroundColor Green
} else {
  Write-Host ''
  Write-Host '  L''installation n''a pas abouti. Vérifie ta connexion Internet et réessaie.' -ForegroundColor Red
}
Start-Sleep -Seconds 6
`
