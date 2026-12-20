import Foundation
import Observation
import SwiftUI

/// Which model wrote how many tokens.
///
/// The daemon keeps each sandbox's totals but not the model of each call, so
/// this is an attribution, and says so on screen: a sandbox's tokens are
/// counted for the model it started with. That model is the provider its
/// sandbox file names, else the provider the daemon recorded when it asked the
/// model for the sandbox's name (the first `model.call` of its log). A sandbox
/// with neither is "not recorded". What is found is kept, so a log is read once.
@MainActor
@Observable
final class TokenLedger {
    struct Row: Identifiable {
        var id: String
        var title: String
        var output: Int
        var input: Int
        var sandboxes: Int
        var color: Color
        /// Whether a model of this name is still among the models.
        var known: Bool
    }

    static let unknown = ""

    /// Sandbox identifier → provider name. Empty for "looked, and found none".
    private(set) var attribution: [String: String]
    @ObservationIgnored private var lookedAt: [String: Int] = [:]
    private(set) var working = false
    @ObservationIgnored private let defaults = UserDefaults.standard

    init() {
        attribution = (defaults.dictionary(forKey: "tokenLedger") as? [String: String]) ?? [:]
    }

    /// Finds the model of each sandbox that has none yet. Cheap after the first
    /// time: only new sandboxes are looked at.
    func refresh(sandboxes: [Sandbox], client: DaemonClient) async {
        guard !working else { return }
        working = true
        defer { working = false }
        var changed = false
        for sb in sandboxes {
            let seq = sb.last_seq ?? 0
            if let found = attribution[sb.id], !found.isEmpty { continue }
            // Looked before and nothing new has happened: nothing to find.
            if let last = lookedAt[sb.id], last >= min(seq, 400) { continue }
            switch await find(sb, client: client) {
            case .found(let provider):
                attribution[sb.id] = provider
                changed = true
            case .none:
                lookedAt[sb.id] = seq
            case .failed:
                break  // try again next time
            }
        }
        // Forget sandboxes that are gone.
        let ids = Set(sandboxes.map(\.id))
        if attribution.keys.contains(where: { !ids.contains($0) }) {
            attribution = attribution.filter { ids.contains($0.key) }
            changed = true
        }
        if changed { defaults.set(attribution, forKey: "tokenLedger") }
    }

    private enum Found {
        case found(String), none, failed
    }

    private func find(_ sb: Sandbox, client: DaemonClient) async -> Found {
        // The daemon records the provider a sandbox's calls go to (since 2026-12-20).
        if let p = sb.provider, !p.isEmpty { return .found(p) }
        do {
            let detail = try await client.sandbox(sb.id)
            if let named = detail.spec?["model"]?["provider"]?.string, !named.isEmpty { return .found(named) }
            // The first model call the host made for it, near the start of its log.
            let decoder = JSONDecoder()
            for try await message in client.events(sb.id, after: 0, follow: false) {
                guard let data = message.data.data(using: .utf8), let e = try? decoder.decode(LogEvent.self, from: data) else { continue }
                if e.type == "model.call", let provider = e.data?["provider"]?.string, !provider.isEmpty { return .found(provider) }
                if e.seq > 400 { break }
            }
            return .none
        } catch {
            return .failed
        }
    }

    /// The tokens of the sandboxes there are, by model, the most first.
    func rows(sandboxes: [Sandbox], providers: [Provider]) -> [Row] {
        var out: [String: (output: Int, input: Int, count: Int)] = [:]
        for sb in sandboxes {
            let written = sb.usage?.output_tokens ?? 0
            let read = sb.usage?.input_tokens ?? 0
            guard written > 0 || read > 0 else { continue }
            let key = attribution[sb.id] ?? Self.unknown
            let now = out[key] ?? (0, 0, 0)
            out[key] = (now.output + written, now.input + read, now.count + 1)
        }
        let ordered = out.sorted { a, b in
            if a.key.isEmpty != b.key.isEmpty { return !a.key.isEmpty }
            return a.value.output > b.value.output
        }
        return ordered.enumerated().map { i, entry in
            let provider = providers.first { $0.name == entry.key }
            return Row(
                id: entry.key.isEmpty ? "?" : entry.key,
                title: entry.key.isEmpty ? "Model not recorded" : (provider?.title ?? entry.key),
                output: entry.value.output, input: entry.value.input, sandboxes: entry.value.count,
                color: entry.key.isEmpty ? Color.secondary.opacity(0.5) : Theme.series[i % Theme.series.count],
                known: provider != nil)
        }
    }

    /// The tokens one model wrote, for its card on the Models page.
    func output(of provider: String, sandboxes: [Sandbox]) -> Int {
        sandboxes.reduce(0) { $0 + (attribution[$1.id] == provider ? ($1.usage?.output_tokens ?? 0) : 0) }
    }
}
