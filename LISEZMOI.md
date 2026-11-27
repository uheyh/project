# NovaRemote 2 📱🖥️

Ton PC Windows dans ton iPhone, comme une tablette : un écran d'accueil avec tes applis, un vrai tactile (pas de souris), un centre de contrôle, et ça marche **partout** (Wi-Fi, 4G, ailleurs) sans rien configurer.

## Installation

### Sur le PC
1. Lance **`NovaRemote-PC.exe`**. Si Windows affiche « Windows a protégé votre ordinateur » : *Informations complémentaires* → *Exécuter quand même*.
2. La fenêtre NovaRemote s'ouvre. Elle affiche ton **code d'appairage** (ex. `8YFZ-QZYC-8KNT`).
3. Au premier lancement, NovaRemote télécharge son module Internet (Cloudflare, gratuit). Quand « Connexion » affiche **en ligne**, ton PC est joignable de partout.
4. Conseillé : coche **Démarrer avec Windows**.

### Sur l'iPhone
1. Installe **`NovaRemote.ipa`** avec Sideloadly (voir plus bas).
2. Ouvre NovaRemote → **Ajouter mon PC** → tape le code → **Rechercher** → **Ajouter**.
3. Touche ton PC. C'est tout : la prochaine fois, un seul toucher suffit, en Wi-Fi comme en 4G.

> Sans l'appli : sur le même Wi-Fi, ouvre `http://ADRESSE-DU-PC:8765` dans Safari et tape le code.

## L'écran téléphone (le vrai « OS sur le téléphone »)
Dans la fenêtre NovaRemote du PC, clique **Installer l'écran téléphone** et accepte la fenêtre administrateur.
Windows crée un 2e écran invisible, **à la taille de ton iPhone** (portrait ou paysage). Le téléphone affiche cet écran-là : il a son bureau, sa barre des tâches, ses fenêtres. **L'écran du PC ne change pas.**
- Les applis lancées depuis l'accueil du téléphone s'ouvrent sur le téléphone.
- *Centre de contrôle → Taille de l'interface* : Compacte, Normale ou Grande (tout grossit, uniquement sur le téléphone).
- Une fenêtre ouverte sur le PC : *Fenêtres* → touche-la, elle vient sur le téléphone.

## Utilisation

**Accueil** : tes applis Windows avec leurs icônes, une recherche, un dock (garde le doigt sur une appli pour l'y ajouter), et un widget : Envoyer, Coller, Fenêtres, Verrouiller.

**Gestes (mode Tablette)**
| Geste | Action |
|---|---|
| 1 doigt | toucher, faire défiler, appui long = clic droit |
| 2 doigts | zoomer / déplacer l'image |
| Balayer depuis le bas | revenir à l'accueil |
| Balayer depuis le bas et garder | fenêtres ouvertes |
| Balayer depuis le haut | centre de contrôle |
| Bord gauche / droit | retour / notifications Windows |
| 3 doigts haut / bas / côtés | toutes les fenêtres / bureau / changer d'appli |

**Centre de contrôle** : modes Tablette, Trackpad, Manette · Clavier · Fenêtres · **Envoyer des photos/fichiers au PC** (dossier Téléchargements\NovaRemote) · **Coller sur le PC** ce que tu as copié sur l'iPhone · **Copier du PC** vers l'iPhone · Bureau · Rechercher · Capture · Verrouiller · musique et volume · taille de l'interface · qualité de l'image.

**Clavier** : il s'ouvre tout seul dans les zones de texte, avec une barre de touches spéciales (Ctrl, Alt, Windows, flèches, F1–F12…).

**Manette** : virtuelle à l'écran, ou une vraie manette Bluetooth connectée à l'iPhone. Par défaut traduite en clavier/souris (ZQSD, souris, clic). Pour une vraie manette Xbox côté PC : installe ViGEmBus et mets `ViGEmClient.dll` (x64) à côté de l'exe.

## Installer le .ipa avec Sideloadly
1. Sur le PC : installe iTunes et iCloud (versions du site Apple), puis Sideloadly.
2. Branche l'iPhone, glisse `NovaRemote.ipa` dans Sideloadly, ton identifiant Apple, **Start**.
3. iPhone : *Réglages → Général → VPN et gestion de l'appareil* → faire confiance. Active le *Mode développeur* si demandé.
4. Avec un identifiant Apple gratuit, Apple demande de réinstaller tous les 7 jours (1 minute avec Sideloadly, ou automatique avec AltStore).

## Sécurité
- Le code d'appairage (12 caractères) est la clé : sans lui, impossible de trouver ou contrôler le PC. Trop d'essais ratés = blocage.
- Par Internet, la connexion est chiffrée (https Cloudflare). Le bouton **Nouveau code** déconnecte tous les téléphones.
- La fenêtre de contrôle du PC n'est accessible que depuis le PC lui-même.

## Problèmes fréquents
- **« PC introuvable »** : NovaRemote est-il lancé ? « Connexion » doit afficher *en ligne*. Vérifie le code.
- **Lent par Internet** : sur le même Wi-Fi, c'est plus rapide (l'appli choisit le Wi-Fi automatiquement). Baisse la qualité dans le centre de contrôle.
- **Écran noir sur une fenêtre administrateur (UAC)** : Windows bloque cet écran de sécurité, réponds-y sur le PC ou lance NovaRemote en administrateur.
- **Le module Internet ne se télécharge pas** : un antivirus peut bloquer `cloudflared.exe`. Autorise-le, ou télécharge-le sur github.com/cloudflare/cloudflared et mets-le à côté de l'exe.

## Pour les développeurs
```
server/   appli PC en Go, sans dépendance (capture GDI, tactile Windows, UI Automation, tunnel, fenêtre de contrôle)
  web/    interface téléphone (intégrée dans l'exe)
  pcui/   fenêtre de contrôle du PC
ios/      appli iPhone SwiftUI (XcodeGen)
.github/workflows/build.yml   compile l'exe et le .ipa à chaque envoi
```
PC : `cd server && GOOS=windows go build -ldflags "-s -w -H windowsgui" -o NovaRemote-PC.exe .`
