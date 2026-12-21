import CryptoKit
import Foundation
import Observation

/// The model catalog (catalog/README.md): the models the Groundstop team ran
/// on real Macs, published as catalog.json on the repository's "catalog"
/// release. The app reads it for the Discover screen, keeps the last copy it
/// read, and carries the copy that was current when it was built.
struct ModelCatalog: Codable, Sendable {
    var schema: Int
    var generated: String?
    var source: String?
    var models: [CatalogEntry]
}

struct CatalogEntry: Codable, Hashable, Identifiable, Sendable {
    struct Check: Codable, Hashable, Sendable {
        var date: String?
        var on: String?
        var runtime: String?
        var decode_tok_s: Double?
        var prefill_tok_s: Double?
        var result: String?
    }

    var id: String
    var status: String
    var name: String
    var variant: String?
    var maker: String
    var summary: String
    var about: String?
    var parameters: String?
    var tags: [String]?
    var license: String?
    var license_url: String?
    var homepage: String?
    var mac_memory_gb: Int?
    var requires: String?
    var requires_url: String?
    var added: String?
    var featured: Bool?
    var check: Check?
    var builtin: Bool?
    var runtime: String?
    var model: String?
    var download_bytes: Int?
    var memory_bytes: Int?
    var context: Int?
    var lanes: Int?
    var pool: Int?
    var images: Bool?
    var thinking: Bool?
    var files: Int?
    var repos: [String]?
    var recipe: String?
    var recipe_sha256: String?

    var isVerified: Bool { status == "verified" }
    var title: String { variant.map { "\(name) · \($0)" } ?? name }
    var allTags: [String] { tags ?? [] }

    /// Whether the recipe's text is the one the catalog vouches for.
    var recipeIntact: Bool {
        guard let recipe, let want = recipe_sha256 else { return false }
        return CatalogStore.sha256(recipe) == want
    }
}

/// Where the catalog came from this time.
enum CatalogOrigin: Equatable {
    case none, bundled, cached, network
}

@Observable @MainActor
final class CatalogStore {
    static let shared = CatalogStore()

    static let defaultURL = "https://github.com/outback-yak/groundstop/releases/download/catalog/catalog.json"
    static let readmeURL = "https://github.com/outback-yak/groundstop/blob/main/catalog/README.md"

    private(set) var catalog: ModelCatalog?
    private(set) var origin: CatalogOrigin = .none
    /// When the copy in use was read from the network, or written to the cache.
    private(set) var fetched: Date?
    private(set) var loading = false
    /// Why the last attempt to read it from the network failed, if it did.
    private(set) var problem: String?
    /// What `groundstop model add` printed for an entry being installed.
    private(set) var logs: [String: String] = [:]
    private(set) var installing: Set<String> = []

    @ObservationIgnored private var lastAttempt = Date.distantPast

    var entries: [CatalogEntry] { catalog?.models ?? [] }

    /// The address it is read from: an environment variable for checks, a
    /// setting, else the release.
    static var url: String {
        if let v = ProcessInfo.processInfo.environment["GROUNDSTOP_CATALOG_URL"], !v.isEmpty { return v }
        if let v = UserDefaults.standard.string(forKey: "catalogURL"), !v.trimmingCharacters(in: .whitespaces).isEmpty { return v }
        return defaultURL
    }

    private var cachePath: String { Paths.appSupport + "/catalog.json" }

    /// Shows what is at hand at once (the cache, else the app's own copy),
    /// then reads the published one unless it was read a minute ago.
    func load(force: Bool = false) async {
        if catalog == nil { loadLocal() }
        guard force || Date().timeIntervalSince(lastAttempt) > 60 else { return }
        lastAttempt = Date()
        await fetch()
    }

    private func loadLocal() {
        if let data = FileManager.default.contents(atPath: cachePath), let c = Self.decode(data) {
            catalog = c
            origin = .cached
            fetched = (try? FileManager.default.attributesOfItem(atPath: cachePath)[.modificationDate]) as? Date
            return
        }
        if let url = Bundle.main.url(forResource: "catalog", withExtension: "json"),
           let data = try? Data(contentsOf: url), let c = Self.decode(data) {
            catalog = c
            origin = .bundled
            fetched = nil
        }
    }

    private func fetch() async {
        guard let url = URL(string: Self.url), ["https", "file"].contains(url.scheme ?? "") else {
            problem = "The catalog's address must start with https://."
            return
        }
        loading = true
        defer { loading = false }
        do {
            var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 20)
            request.setValue("application/json", forHTTPHeaderField: "Accept")
            let (data, response) = try await URLSession.shared.data(for: request)
            if let http = response as? HTTPURLResponse, http.statusCode != 200 {
                throw CLI.Failure.failed("GitHub answered \(http.statusCode).")
            }
            guard let c = Self.decode(data) else {
                throw CLI.Failure.failed("What came back is not a catalog this app can read.")
            }
            catalog = c
            origin = url.isFileURL ? .bundled : .network
            fetched = Date()
            problem = nil
            if !url.isFileURL {
                try? FileManager.default.createDirectory(atPath: Paths.appSupport, withIntermediateDirectories: true)
                try? data.write(to: URL(fileURLWithPath: cachePath), options: .atomic)
            }
        } catch {
            problem = error.localizedDescription
        }
    }

    /// A catalog this app can read, without the entries whose recipe does not
    /// match its checksum: those are not offered at all.
    nonisolated static func decode(_ data: Data) -> ModelCatalog? {
        guard var c = try? JSONDecoder().decode(ModelCatalog.self, from: data), c.schema >= 1, c.schema <= 1 else { return nil }
        c.models = c.models.filter { $0.recipe == nil || $0.recipeIntact }
        return c
    }

    nonisolated static func sha256(_ text: String) -> String {
        SHA256.hash(data: Data(text.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    // MARK: - Installing

    /// The text of an installed recipe of the user's, to tell whether the
    /// catalog has another version of it.
    static func installedText(_ model: Model) -> String? {
        guard let path = model.recipeFile else { return nil }
        return try? String(contentsOfFile: path, encoding: .utf8)
    }

    /// Adds an entry's recipe through the command line, as the daemon
    /// requires, and starts its download. `replace` puts the catalog's
    /// version in place of the user's recipe of the same id.
    func install(_ entry: CatalogEntry, replace: Bool = false, app: AppModel) async {
        guard let text = entry.recipe, entry.recipeIntact else {
            app.toast("The catalog's recipe for \(entry.name) does not match its checksum, so it was not added.", error: true)
            return
        }
        installing.insert(entry.id)
        logs[entry.id] = ""
        defer { installing.remove(entry.id) }
        let dir = Paths.appSupport + "/Recipes"
        let path = dir + "/\(entry.id).toml"
        do {
            try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try Data(text.utf8).write(to: URL(fileURLWithPath: path), options: .atomic)
            var args = ["model", "add", path, "--yes", "--pull"]
            if replace { args.append("--replace") }
            var env: [String: String] = [:]
            if let token = HFTokenStore.shared.current() { env["HF_TOKEN"] = token }
            logs[entry.id] = "$ groundstop " + args.map { $0.contains(" ") ? "'\($0)'" : $0 }.joined(separator: " ") + "\n"
            let id = entry.id
            let r = try await CLI.run(args, extraEnv: env) { line in
                Task { @MainActor in CatalogStore.shared.logs[id, default: ""] += line + "\n" }
            }
            if r.ok {
                app.toast("\(entry.name) is added. Its download is under way.")
            } else {
                app.toast("\(entry.name) was not added: see what the command printed.", error: true)
            }
        } catch {
            logs[entry.id, default: ""] += error.localizedDescription + "\n"
            app.toast(error.localizedDescription, error: true)
        }
        await app.refresh()
    }
}
