import Foundation
import Security

/// The Hugging Face token. It is kept in the Keychain, or read from the file
/// Hugging Face's own tools keep it in, and it leaves this app in one place:
/// the request that starts a model's download, which the daemon passes to that
/// download and keeps nowhere.
enum HFToken {
    private static let service = "io.github.outback-yak.groundstop.app"
    private static let account = "huggingface-token"

    /// Where `hf auth login` and huggingface-cli keep a token.
    static var cliFile: String {
        if let home = ProcessInfo.processInfo.environment["HF_HOME"], !home.isEmpty { return home + "/token" }
        return Paths.home + "/.cache/huggingface/token"
    }

    static func fromCLI() -> String? {
        guard let text = try? String(contentsOfFile: cliFile, encoding: .utf8) else { return nil }
        let token = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return token.isEmpty ? nil : token
    }

    static func saved() -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
            kSecAttrAccount as String: account, kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var out: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &out) == errSecSuccess, let data = out as? Data else { return nil }
        let token = String(decoding: data, as: UTF8.self)
        return token.isEmpty ? nil : token
    }

    @discardableResult
    static func save(_ token: String) -> Bool {
        let base: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        SecItemDelete(base as CFDictionary)
        let trimmed = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return true }
        var add = base
        add[kSecValueData as String] = Data(trimmed.utf8)
        add[kSecAttrLabel as String] = "Groundstop: Hugging Face token"
        return SecItemAdd(add as CFDictionary, nil) == errSecSuccess
    }

    static func forget() { save("") }

    /// Where the token in use comes from, for the user to see.
    enum Source: Equatable {
        case none, keychain, cliFile
        var words: String {
            switch self {
            case .none: return "No token"
            case .keychain: return "Saved in your Keychain"
            case .cliFile: return "From Hugging Face's own tools (\(Paths.tilde(HFToken.cliFile)))"
            }
        }
    }
}

/// The token as the app holds it while it runs. Reading the Keychain can ask
/// the user, so it is read once, when a screen that shows it opens, and not on
/// every download.
@MainActor
@Observable
final class HFTokenStore {
    static let shared = HFTokenStore()

    private(set) var source: HFToken.Source = .none
    @ObservationIgnored private var token: String?
    @ObservationIgnored private var loaded = false

    func load() {
        guard !loaded else { return }
        loaded = true
        if let t = HFToken.saved() {
            token = t
            source = .keychain
        } else if let t = HFToken.fromCLI() {
            token = t
            source = .cliFile
        }
    }

    /// The token to send with a download, if the user has one and wants it used.
    func current() -> String? {
        load()
        return Prefs.shared.useHFToken ? token : nil
    }

    /// Its last four characters, to tell which token it is without showing it.
    var hint: String {
        guard let t = token, t.count > 8 else { return "" }
        return "…" + t.suffix(4)
    }

    func set(_ new: String) {
        let trimmed = new.trimmingCharacters(in: .whitespacesAndNewlines)
        HFToken.save(trimmed)
        loaded = true
        if trimmed.isEmpty {
            token = HFToken.fromCLI()
            source = token == nil ? .none : .cliFile
        } else {
            token = trimmed
            source = .keychain
            Prefs.shared.useHFToken = true
        }
    }
}
