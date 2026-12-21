import SwiftUI

// Agents on this computer (SPEC 14.1): a sandbox may run its agent on this Mac
// itself, with the user's rights, in the real folder, live. Off until the user
// turns it on in Settings after a warning, chosen per sandbox and never
// remembered, and every start asks again, naming the folder. These are the
// pieces every screen that lists or shows one shares.

enum HostWords {
    /// What a daemon that sent no warning of its own is shown with.
    static let warning =
        "The agent will run on this computer, not in a sandbox. It acts with your user's rights: it can read and change any of your files, "
        + "use your accounts and keys, and reach any address on the internet or your network. It works in the folder itself, so its changes land at once, "
        + "with no review. Groundstop does not limit or record what it does; the agent is only asked to stay in its folder."

    /// The mark's help text, wherever a sandbox is listed.
    static let mark = "On this computer, not a sandbox"

    /// The banner over such a sandbox's conversation.
    static func banner(_ sb: Sandbox) -> String {
        let folder = sb.project.map { Paths.tilde($0) } ?? "its folder"
        return "Runs on this computer, not in a sandbox — changes land in \(folder) at once."
    }
}

/// The small warning sign beside the name of a sandbox whose agent runs on
/// this computer.
struct HostMark: View {
    var size: CGFloat = 11

    var body: some View {
        Image(systemName: "exclamationmark.triangle.fill")
            .font(.system(size: size, weight: .semibold))
            .foregroundStyle(Theme.warn)
            .help(HostWords.mark)
            .accessibilityLabel(HostWords.mark)
    }
}

/// Over the conversation of such a sandbox, for as long as it is shown: it is
/// not a sandbox, and what it does lands in the folder at once.
struct HostBanner: View {
    var sandbox: Sandbox

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(Theme.warn)
            Text(HostWords.banner(sandbox))
                .font(.callout.weight(.medium))
                .lineLimit(2)
                .truncationMode(.middle)
                .textSelection(.enabled)
                .help(sandbox.project ?? "")
            Spacer(minLength: 6)
            if let p = sandbox.project {
                Button("Show in Finder") { Finder.reveal(p) }
                    .buttonStyle(.link)
                    .font(.caption)
            }
        }
        .padding(10)
        .background(Theme.warn.opacity(0.14), in: RoundedRectangle(cornerRadius: 9, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(Theme.warn.opacity(0.5)))
    }
}
