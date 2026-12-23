import Foundation

/// The sidebar's headings: when a sandbox was last used, by the user's own days.
/// Whether it runs or has ended is said on its row, not by where it is.
enum SandboxDays: String, CaseIterable, Identifiable {
    case today, yesterday, week, older

    var id: String { rawValue }

    var title: String {
        switch self {
        case .today: return "Today"
        case .yesterday: return "Yesterday"
        case .week: return "This week"
        case .older: return "Older"
        }
    }

    /// Where a sandbox belongs. One that runs is of today, whenever it was last
    /// spoken to: nothing at work is to be found under a closed "Older".
    /// "This week" is the seven days before today, so that a Monday's list does
    /// not send all of last week to Older.
    static func of(_ sb: Sandbox, now: Date = Date(), calendar: Calendar = .current) -> SandboxDays {
        if sb.isRunning { return .today }
        switch age(sb, now: now, calendar: calendar) {
        case ...0: return .today
        case 1: return .yesterday
        case 2...7: return .week
        default: return .older
        }
    }

    /// How many of the user's days ago a sandbox was last used.
    static func age(_ sb: Sandbox, now: Date = Date(), calendar: Calendar = .current) -> Int {
        guard let used = Fmt.date(sb.used) else { return .max }
        return calendar.dateComponents([.day], from: calendar.startOfDay(for: used), to: calendar.startOfDay(for: now)).day ?? .max
    }

    /// The sandboxes under their headings, headings with none left out.
    static func grouped(_ list: [Sandbox], now: Date = Date(), calendar: Calendar = .current) -> [(days: SandboxDays, rows: [Sandbox])] {
        let by = Dictionary(grouping: list) { of($0, now: now, calendar: calendar) }
        return allCases.compactMap { d in
            guard let rows = by[d] else { return nil }
            return (d, latestFirst(rows))
        }
    }

    /// Those that run, then the last used first. Those that run are in the order
    /// they were started: agents at work would otherwise change places at every
    /// step they take.
    static func latestFirst(_ list: [Sandbox]) -> [Sandbox] {
        list.sorted { a, b in
            if a.isRunning != b.isRunning { return a.isRunning }
            let x = (a.isRunning ? a.created : a.used) ?? "", y = (b.isRunning ? b.created : b.used) ?? ""
            return x != y ? x > y : a.id < b.id
        }
    }

    /// Whether a sandbox answers to the words typed in the filter: its name, its
    /// folder, its state or its identifier, each word somewhere in them.
    static func matches(_ sb: Sandbox, _ filter: String) -> Bool {
        let text = [sb.name, sb.projectName, sb.stateWord, sb.id].joined(separator: " ")
        return filter.split(whereSeparator: \.isWhitespace).allSatisfy { text.localizedStandardContains($0) }
    }
}
