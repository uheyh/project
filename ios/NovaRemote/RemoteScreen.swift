import SwiftUI
import UIKit
import WebKit

/// Écran de contrôle : trouve le PC (Wi-Fi ou Internet), puis affiche son interface
/// dans une WebView, avec clavier iOS natif, presse-papiers et retours haptiques.
struct RemoteScreen: View {
    let pc: PCEntry
    let store: PCStore
    var onExit: () -> Void

    @State private var base: String?
    @State private var status = "Recherche de ton PC…"
    @State private var error: String?
    @State private var attempt = 0

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            if let base {
                RemoteWebView(base: base, pc: pc, store: store, onExit: onExit, onError: { e in
                    self.base = nil
                    self.error = e
                })
                .ignoresSafeArea()
            } else if let error {
                VStack(spacing: 16) {
                    Image(systemName: "wifi.exclamationmark").font(.system(size: 46)).foregroundColor(.orange)
                    Text("Impossible de joindre \(pc.name)").font(.title3.bold()).multilineTextAlignment(.center)
                    Text(error).font(.subheadline).foregroundColor(.secondary).multilineTextAlignment(.center)
                    HStack(spacing: 14) {
                        Button("Retour") { onExit() }
                            .padding(.horizontal, 24).padding(.vertical, 12)
                            .background(Color.white.opacity(0.12), in: Capsule())
                        Button("Réessayer") { self.error = nil; attempt += 1 }
                            .padding(.horizontal, 24).padding(.vertical, 12)
                            .background(Color(red: 0.31, green: 0.49, blue: 1.0), in: Capsule()).foregroundColor(.white)
                    }
                }
                .padding(28).frame(maxWidth: 440)
                .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 26))
                .padding()
            } else {
                VStack(spacing: 14) {
                    ProgressView().scaleEffect(1.3).tint(.white)
                    Text(status).foregroundColor(.secondary)
                    Button("Annuler") { onExit() }.padding(.top, 10).foregroundColor(.secondary)
                }
            }
        }
        .statusBarHidden(true)
        .modifier(HideSystemOverlays())
        .task(id: attempt) { await connect() }
    }

    private func connect() async {
        do {
            let r = try await Pairing.resolve(code: pc.code, lastBase: pc.lastBase) { s in
                DispatchQueue.main.async { status = s }
            }
            await MainActor.run {
                store.update(pc.id) {
                    $0.lastBase = r.base
                    if let n = r.name, !n.isEmpty { $0.name = n }
                }
                base = r.base
            }
        } catch {
            await MainActor.run { self.error = error.localizedDescription }
        }
    }
}

struct HideSystemOverlays: ViewModifier {
    func body(content: Content) -> some View {
        if #available(iOS 16.0, *) { content.persistentSystemOverlays(.hidden) } else { content }
    }
}

struct RemoteWebView: UIViewControllerRepresentable {
    let base: String
    let pc: PCEntry
    let store: PCStore
    var onExit: () -> Void
    var onError: (String) -> Void

    func makeUIViewController(context: Context) -> RemoteViewController {
        let vc = RemoteViewController()
        vc.url = URL(string: base + "/?native=1")
        vc.code = pc.code
        vc.settings = pc.settings
        vc.onExit = onExit
        vc.onError = onError
        let id = pc.id
        vc.onSave = { [weak store] s in store?.update(id) { $0.settings = s } }
        return vc
    }

    func updateUIViewController(_ vc: RemoteViewController, context: Context) {}
}

/// Évite le cycle de rétention WKUserContentController -> handler.
final class WeakScriptHandler: NSObject, WKScriptMessageHandler {
    weak var target: WKScriptMessageHandler?
    init(_ t: WKScriptMessageHandler) { target = t }
    func userContentController(_ c: WKUserContentController, didReceive m: WKScriptMessage) {
        target?.userContentController(c, didReceive: m)
    }
}

final class RemoteViewController: UIViewController, WKScriptMessageHandler, WKNavigationDelegate, WKUIDelegate {
    var url: URL?
    var code = ""
    var settings: String?
    var onExit: (() -> Void)?
    var onError: ((String) -> Void)?
    var onSave: ((String) -> Void)?

    private var webView: WKWebView!
    private let keyInput = KeyInputView()

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black

        let cfg = WKWebViewConfiguration()
        cfg.allowsInlineMediaPlayback = true
        cfg.mediaTypesRequiringUserActionForPlayback = []
        cfg.userContentController.add(WeakScriptHandler(self), name: "nova")
        cfg.applicationNameForUserAgent = "NovaRemoteApp/2.0"

        webView = WKWebView(frame: view.bounds, configuration: cfg)
        webView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        webView.isOpaque = false
        webView.backgroundColor = .black
        webView.scrollView.backgroundColor = .black
        webView.scrollView.isScrollEnabled = false
        webView.scrollView.bounces = false
        webView.scrollView.contentInsetAdjustmentBehavior = .never
        webView.allowsLinkPreview = false
        webView.navigationDelegate = self
        webView.uiDelegate = self
        if #available(iOS 16.4, *) { webView.isInspectable = true }
        view.addSubview(webView)

        keyInput.frame = CGRect(x: 0, y: 0, width: 1, height: 1)
        keyInput.onText = { [weak self] s in
            if s == "\n" { self?.js("window.__novaKey && window.__novaKey('enter')") }
            else { self?.js("window.__novaText && window.__novaText(\(Self.jsString(s)))") }
        }
        keyInput.onKey = { [weak self] k in self?.js("window.__novaKey && window.__novaKey('\(k)')") }
        view.addSubview(keyInput)

        let nc = NotificationCenter.default
        nc.addObserver(self, selector: #selector(kbChange(_:)), name: UIResponder.keyboardWillChangeFrameNotification, object: nil)
        nc.addObserver(self, selector: #selector(kbHide(_:)), name: UIResponder.keyboardWillHideNotification, object: nil)

        UIApplication.shared.isIdleTimerDisabled = true
        if let url { webView.load(URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 12)) }
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        UIApplication.shared.isIdleTimerDisabled = false
    }

    deinit { NotificationCenter.default.removeObserver(self) }

    override var prefersStatusBarHidden: Bool { true }
    override var prefersHomeIndicatorAutoHidden: Bool { true }
    override var preferredScreenEdgesDeferringSystemGestures: UIRectEdge { .all }

    private func js(_ code: String) { webView.evaluateJavaScript(code, completionHandler: nil) }

    static func jsString(_ s: String) -> String {
        if let d = try? JSONSerialization.data(withJSONObject: [s]), let str = String(data: d, encoding: .utf8) {
            return String(str.dropFirst().dropLast())
        }
        return "''"
    }

    // MARK: Messages JS -> natif
    func userContentController(_ c: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any], let a = body["a"] as? String else { return }
        switch a {
        case "ready":
            var payload: [String: Any] = ["code": code, "device": UIDevice.current.name]
            if let settings { payload["settings"] = settings }
            if let d = try? JSONSerialization.data(withJSONObject: payload), let s = String(data: d, encoding: .utf8) {
                js("window.__novaInit && window.__novaInit(\(s))")
            }
        case "save":
            if let s = body["s"] as? String { settings = s; onSave?(s) }
        case "kb":
            if (body["show"] as? Bool) == true { keyInput.becomeFirstResponder() } else { keyInput.resignFirstResponder() }
        case "haptic":
            let style: UIImpactFeedbackGenerator.FeedbackStyle = (body["s"] as? String) == "medium" ? .medium : .light
            UIImpactFeedbackGenerator(style: style).impactOccurred()
        case "clip":
            UIPasteboard.general.string = body["s"] as? String ?? ""
            UINotificationFeedbackGenerator().notificationOccurred(.success)
        case "clipget":
            let s = UIPasteboard.general.string ?? ""
            js("window.__novaClip && window.__novaClip(\(Self.jsString(s)))")
        case "badcode":
            keyInput.resignFirstResponder()
            onError?("Le code d'appairage n'est plus valable (un nouveau code a été créé sur le PC). Supprime ce PC et ajoute-le avec le nouveau code.")
        case "exit":
            keyInput.resignFirstResponder()
            onExit?()
        default:
            break
        }
    }

    // MARK: Clavier
    @objc private func kbChange(_ n: Notification) {
        guard let end = n.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect else { return }
        let local = view.convert(end, from: nil)
        let h = max(0, view.bounds.maxY - local.minY)
        js("window.__novaKb && window.__novaKb(\(Int(h)), \(h > 0 && keyInput.isFirstResponder))")
    }

    @objc private func kbHide(_ n: Notification) { js("window.__novaKb && window.__novaKb(0, false)") }

    // MARK: Navigation
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { report(error) }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { report(error) }
    private func report(_ error: Error) {
        let e = error as NSError
        if e.domain == NSURLErrorDomain && e.code == NSURLErrorCancelled { return }
        onError?(e.localizedDescription)
    }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { webView.reload() }

    // confirm()/alert() éventuels
    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let a = UIAlertController(title: nil, message: message, preferredStyle: .alert)
        a.addAction(UIAlertAction(title: "OK", style: .default) { _ in completionHandler() })
        present(a, animated: true)
    }
}

/// Vue invisible qui ouvre le clavier iOS et transmet chaque frappe.
final class KeyInputView: UIView, UIKeyInput {
    var onText: ((String) -> Void)?
    var onKey: ((String) -> Void)?

    override var canBecomeFirstResponder: Bool { true }
    var hasText: Bool { true }
    func insertText(_ text: String) { onText?(text) }
    func deleteBackward() { onKey?("backspace") }

    var autocorrectionType: UITextAutocorrectionType = .no
    var autocapitalizationType: UITextAutocapitalizationType = .none
    var spellCheckingType: UITextSpellCheckingType = .no
    var smartQuotesType: UITextSmartQuotesType = .no
    var smartDashesType: UITextSmartDashesType = .no
    var smartInsertDeleteType: UITextSmartInsertDeleteType = .no
    var keyboardType: UIKeyboardType = .default
    var keyboardAppearance: UIKeyboardAppearance = .dark
    var returnKeyType: UIReturnKeyType = .default

    override var keyCommands: [UIKeyCommand]? {
        let map: [(String, String)] = [
            (UIKeyCommand.inputLeftArrow, "left"), (UIKeyCommand.inputRightArrow, "right"),
            (UIKeyCommand.inputUpArrow, "up"), (UIKeyCommand.inputDownArrow, "down"),
            (UIKeyCommand.inputEscape, "escape"), ("\t", "tab"),
        ]
        return map.map { pair in
            let c = UIKeyCommand(input: pair.0, modifierFlags: [], action: #selector(hwKey(_:)))
            if #available(iOS 15.0, *) { c.wantsPriorityOverSystemBehavior = true }
            return c
        }
    }

    @objc private func hwKey(_ cmd: UIKeyCommand) {
        let names: [String: String] = [
            UIKeyCommand.inputLeftArrow: "left", UIKeyCommand.inputRightArrow: "right",
            UIKeyCommand.inputUpArrow: "up", UIKeyCommand.inputDownArrow: "down",
            UIKeyCommand.inputEscape: "escape", "\t": "tab",
        ]
        if let i = cmd.input, let n = names[i] { onKey?(n) }
    }
}
