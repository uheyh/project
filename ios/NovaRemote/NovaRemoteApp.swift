import SwiftUI
import CryptoKit

@main
struct NovaRemoteApp: App {
    @StateObject private var store = PCStore()

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(store)
                .preferredColorScheme(.dark)
        }
    }
}

// MARK: - Modèle

struct PCEntry: Codable, Identifiable, Hashable {
    var id = UUID()
    var name: String
    var code: String
    var lastBase: String? = nil
    var settings: String? = nil
}

final class PCStore: ObservableObject {
    @Published var pcs: [PCEntry] = [] { didSet { save() } }
    private let key = "nova.pcs.v2"

    init() {
        if let data = UserDefaults.standard.data(forKey: key),
           let list = try? JSONDecoder().decode([PCEntry].self, from: data) {
            pcs = list
        }
    }

    private func save() {
        if let data = try? JSONEncoder().encode(pcs) {
            UserDefaults.standard.set(data, forKey: key)
        }
    }

    func upsert(_ pc: PCEntry) {
        if let i = pcs.firstIndex(where: { $0.id == pc.id || Pairing.norm($0.code) == Pairing.norm(pc.code) }) {
            var p = pc
            p.id = pcs[i].id
            pcs[i] = p
        } else {
            pcs.append(pc)
        }
    }

    func update(_ id: UUID, _ change: (inout PCEntry) -> Void) {
        if let i = pcs.firstIndex(where: { $0.id == id }) { change(&pcs[i]) }
    }
}

// MARK: - Appairage et recherche du PC

struct Announce: Codable {
    var name: String?
    var port: Int?
    var lan: [String]?
    var url: String?
    var t: Double?
}

enum Pairing {
    static func norm(_ s: String) -> String {
        String(s.uppercased().unicodeScalars.filter { CharacterSet.alphanumerics.contains($0) && $0.isASCII }.map(Character.init))
    }

    static func pretty(_ s: String) -> String {
        let c = Array(norm(s))
        guard c.count == 12 else { return String(c) }
        return String(c[0..<4]) + "-" + String(c[4..<8]) + "-" + String(c[8..<12])
    }

    static func topic(_ code: String) -> String {
        let digest = SHA256.hash(data: Data(("novaremote:" + norm(code)).utf8))
        let hex = digest.map { String(format: "%02x", $0) }.joined()
        return "novaremote_" + String(hex.prefix(32))
    }

    /// Lit la dernière annonce du PC sur son canal secret.
    static func announce(code: String) async throws -> Announce {
        guard let url = URL(string: "https://ntfy.sh/\(topic(code))/json?poll=1&since=all") else { throw URLError(.badURL) }
        var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 10)
        req.httpMethod = "GET"
        let (data, _) = try await URLSession.shared.data(for: req)
        var last: Announce?
        for line in String(decoding: data, as: UTF8.self).split(separator: "\n") {
            guard let obj = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
                  (obj["event"] as? String) == "message",
                  let msg = obj["message"] as? String,
                  let a = try? JSONDecoder().decode(Announce.self, from: Data(msg.utf8)) else { continue }
            if last == nil || (a.t ?? 0) >= (last?.t ?? 0) { last = a }
        }
        if let last { return last }
        throw NSError(domain: "Nova", code: 404, userInfo: [NSLocalizedDescriptionKey: "PC introuvable. Vérifie le code et que NovaRemote est lancé sur le PC."])
    }

    static func ping(_ base: String, timeout: TimeInterval) async -> Bool {
        guard let url = URL(string: base + "/api/ping") else { return false }
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = timeout
        cfg.timeoutIntervalForResource = timeout
        let session = URLSession(configuration: cfg)
        do {
            let (data, resp) = try await session.data(from: url)
            guard (resp as? HTTPURLResponse)?.statusCode == 200 else { return false }
            return String(decoding: data, as: UTF8.self).contains("novaremote")
        } catch { return false }
    }

    /// Trouve la meilleure adresse : réseau local d'abord (rapide), sinon Internet.
    static func resolve(code: String, lastBase: String?, status: @escaping (String) -> Void) async throws -> (base: String, name: String?, remote: Bool) {
        status("Recherche de ton PC…")
        var ann: Announce?
        var annError: Error?
        do { ann = try await announce(code: code) } catch { annError = error }

        var local: [String] = []
        if let a = ann, let port = a.port { local = (a.lan ?? []).map { "http://\($0):\(port)" } }
        if let lb = lastBase, lb.hasPrefix("http://"), !local.contains(lb) { local.append(lb) }

        if !local.isEmpty {
            status("Connexion par le Wi-Fi…")
            let found: String? = await withTaskGroup(of: String?.self) { group in
                for b in local { group.addTask { await ping(b, timeout: 1.6) ? b : nil } }
                for await r in group { if let r { group.cancelAll(); return r } }
                return nil
            }
            if let found { return (found, ann?.name, false) }
        }
        if let u = ann?.url, !u.isEmpty {
            status("Connexion par Internet…")
            if await ping(u, timeout: 8) { return (u, ann?.name, true) }
        }
        if let lb = lastBase, lb.hasPrefix("https://"), await ping(lb, timeout: 6) { return (lb, ann?.name, true) }
        if let annError { throw annError }
        throw NSError(domain: "Nova", code: 503, userInfo: [NSLocalizedDescriptionKey: "Ton PC ne répond pas. Vérifie que NovaRemote est lancé et que le PC est allumé."])
    }
}
