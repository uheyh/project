import SwiftUI

private let accent = Color(red: 0.31, green: 0.49, blue: 1.0)
private let accent2 = Color(red: 0.54, green: 0.42, blue: 1.0)

struct Wallpaper: View {
    var body: some View {
        ZStack {
            Color(red: 0.04, green: 0.05, blue: 0.09)
            RadialGradient(colors: [Color(red: 0.16, green: 0.23, blue: 0.54), .clear], center: .topLeading, startRadius: 0, endRadius: 520)
            RadialGradient(colors: [Color(red: 0.29, green: 0.16, blue: 0.53), .clear], center: .bottomTrailing, startRadius: 0, endRadius: 520)
        }
        .ignoresSafeArea()
    }
}

struct ContentView: View {
    @EnvironmentObject var store: PCStore
    @State private var adding = false
    @State private var renaming: PCEntry?
    @State private var active: PCEntry?

    var body: some View {
        ZStack {
            Wallpaper()
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("NovaRemote").font(.system(size: 34, weight: .bold))
                            Text(store.pcs.isEmpty ? "Ton PC dans ta poche" : "Mes PC").foregroundColor(.secondary)
                        }
                        Spacer()
                        Button { adding = true } label: {
                            Image(systemName: "plus").font(.system(size: 20, weight: .semibold))
                                .frame(width: 44, height: 44).background(.ultraThinMaterial, in: Circle())
                        }
                        .accessibilityLabel("Ajouter un PC")
                    }
                    .padding(.top, 8)

                    if store.pcs.isEmpty {
                        EmptyState { adding = true }
                    } else {
                        ForEach(store.pcs) { pc in
                            Button { active = pc } label: { PCCard(pc: pc) }
                                .buttonStyle(.plain)
                                .contextMenu {
                                    Button { renaming = pc } label: { Label("Renommer", systemImage: "pencil") }
                                    Button(role: .destructive) { store.pcs.removeAll { $0.id == pc.id } } label: {
                                        Label("Supprimer", systemImage: "trash")
                                    }
                                }
                        }
                        Text("Garde le doigt appuyé sur un PC pour le renommer ou le supprimer.")
                            .font(.footnote).foregroundColor(.secondary)
                    }
                }
                .padding(20)
                .frame(maxWidth: 640)
                .frame(maxWidth: .infinity)
            }
        }
        .sheet(isPresented: $adding) { AddPCView { store.upsert($0) } }
        .sheet(item: $renaming) { pc in RenameView(pc: pc) { name in store.update(pc.id) { $0.name = name } } }
        .fullScreenCover(item: $active) { pc in
            RemoteScreen(pc: pc, store: store) { active = nil }
        }
    }
}

struct PCCard: View {
    let pc: PCEntry
    var body: some View {
        HStack(spacing: 14) {
            ZStack {
                RoundedRectangle(cornerRadius: 14).fill(LinearGradient(colors: [accent, accent2], startPoint: .topLeading, endPoint: .bottomTrailing))
                Image(systemName: "desktopcomputer").font(.title2).foregroundColor(.white)
            }
            .frame(width: 54, height: 54)
            VStack(alignment: .leading, spacing: 3) {
                Text(pc.name).font(.headline)
                Text(pc.lastBase?.hasPrefix("https") == true ? "Dernière connexion par Internet" : "Prêt — Wi-Fi ou Internet")
                    .font(.subheadline).foregroundColor(.secondary)
            }
            Spacer()
            Image(systemName: "chevron.right").foregroundColor(.secondary)
        }
        .padding(14)
        .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 22))
        .overlay(RoundedRectangle(cornerRadius: 22).stroke(Color.white.opacity(0.08)))
    }
}

struct EmptyState: View {
    var onAdd: () -> Void
    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Image(systemName: "laptopcomputer.and.iphone").font(.system(size: 54, weight: .light))
                .foregroundStyle(LinearGradient(colors: [accent, accent2], startPoint: .leading, endPoint: .trailing))
            Text("Contrôle ton PC comme une tablette, de partout.").font(.title3.weight(.semibold))
            VStack(alignment: .leading, spacing: 10) {
                Label("Lance NovaRemote sur ton PC", systemImage: "1.circle.fill")
                Label("Note le code d'appairage affiché", systemImage: "2.circle.fill")
                Label("Touche « Ajouter mon PC » et tape-le", systemImage: "3.circle.fill")
            }
            .foregroundColor(.secondary)
            Button(action: onAdd) {
                Text("Ajouter mon PC").font(.headline).frame(maxWidth: .infinity).padding(.vertical, 15)
                    .background(accent, in: RoundedRectangle(cornerRadius: 16)).foregroundColor(.white)
            }
        }
        .padding(20)
        .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 26))
    }
}

struct AddPCView: View {
    @Environment(\.dismiss) private var dismiss
    var onSave: (PCEntry) -> Void
    @State private var code = ""
    @State private var searching = false
    @State private var error: String?
    @State private var found: Announce?
    @FocusState private var focused: Bool

    var body: some View {
        NavigationView {
            ZStack {
                Wallpaper()
                VStack(spacing: 18) {
                    Text("Tape le code affiché dans la fenêtre NovaRemote de ton PC.")
                        .multilineTextAlignment(.center).foregroundColor(.secondary)
                    TextField("XXXX-XXXX-XXXX", text: $code)
                        .font(.system(size: 26, weight: .semibold, design: .monospaced))
                        .multilineTextAlignment(.center)
                        .textInputAutocapitalization(.characters)
                        .disableAutocorrection(true)
                        .focused($focused)
                        .padding(.vertical, 16)
                        .background(Color.black.opacity(0.35), in: RoundedRectangle(cornerRadius: 16))
                        .overlay(RoundedRectangle(cornerRadius: 16).stroke(focused ? accent : Color.white.opacity(0.1)))
                        .onChange(of: code) { v in
                            let p = Pairing.pretty(v)
                            if Pairing.norm(v).count == 12 && p != v { code = p }
                            found = nil; error = nil
                        }
                    if let found {
                        HStack(spacing: 12) {
                            Image(systemName: "checkmark.circle.fill").foregroundColor(.green).font(.title2)
                            VStack(alignment: .leading) {
                                Text(found.name ?? "PC").font(.headline)
                                Text((found.url ?? "").isEmpty ? "Trouvé sur le réseau" : "Trouvé — accessible partout").font(.subheadline).foregroundColor(.secondary)
                            }
                            Spacer()
                        }
                        .padding(14).background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 16))
                    }
                    if let error { Text(error).font(.footnote).foregroundColor(.red).multilineTextAlignment(.center) }
                    Button(action: go) {
                        HStack {
                            if searching { ProgressView().tint(.white) }
                            Text(found == nil ? "Rechercher mon PC" : "Ajouter").font(.headline)
                        }
                        .frame(maxWidth: .infinity).padding(.vertical, 15)
                        .background(Pairing.norm(code).count == 12 ? accent : Color.gray.opacity(0.4), in: RoundedRectangle(cornerRadius: 16))
                        .foregroundColor(.white)
                    }
                    .disabled(Pairing.norm(code).count != 12 || searching)
                    Spacer()
                }
                .padding(22)
            }
            .navigationTitle("Ajouter un PC")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Annuler") { dismiss() } } }
            .onAppear { focused = true }
        }
    }

    private func go() {
        if let found {
            onSave(PCEntry(name: found.name ?? "Mon PC", code: Pairing.norm(code)))
            dismiss()
            return
        }
        searching = true
        error = nil
        Task {
            do {
                let a = try await Pairing.announce(code: code)
                await MainActor.run { found = a; searching = false }
            } catch {
                await MainActor.run {
                    self.error = error.localizedDescription
                    searching = false
                }
            }
        }
    }
}

struct RenameView: View {
    @Environment(\.dismiss) private var dismiss
    let pc: PCEntry
    var onSave: (String) -> Void
    @State private var name = ""
    var body: some View {
        NavigationView {
            Form { TextField("Nom", text: $name) }
                .navigationTitle("Renommer").navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Annuler") { dismiss() } }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("OK") { onSave(name); dismiss() }.disabled(name.trimmingCharacters(in: .whitespaces).isEmpty)
                    }
                }
                .onAppear { name = pc.name }
        }
    }
}
