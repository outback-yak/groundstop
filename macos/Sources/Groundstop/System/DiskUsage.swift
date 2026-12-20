import Foundation

/// What Groundstop keeps on disk, measured by walking its folders. Sizes are
/// what the files take on the disk, not their lengths, so a sparse disk image
/// counts for what it holds.
enum DiskUsage {
    struct Item: Identifiable, Sendable, Hashable {
        var id: String { path }
        var name: String
        var detail: String = ""
        var path: String
        var bytes: Int64
        var files: Int = 0
        /// A model's or sandbox's identifier, for the actions offered on it.
        var ref: String = ""
    }

    struct Category: Identifiable, Sendable {
        var id: String
        var title: String
        var about: String
        var path: String
        var bytes: Int64
        var items: [Item]
    }

    struct Report: Sendable {
        var categories: [Category] = []
        var taken = Date()
        var diskFree: Int64 = 0
        var diskTotal: Int64 = 0
        var total: Int64 { categories.reduce(0) { $0 + $1.bytes } }
        func category(_ id: String) -> Category? { categories.first { $0.id == id } }
    }

    /// The size of a file or of everything in a folder. A file that has several
    /// names (a hard link) is counted once; links to elsewhere are not followed.
    static func size(of path: String, seen: inout Set<Data>) -> (bytes: Int64, files: Int) {
        let fm = FileManager.default
        let url = URL(fileURLWithPath: path)
        let keys: [URLResourceKey] = [.totalFileAllocatedSizeKey, .isRegularFileKey, .fileResourceIdentifierKey, .isSymbolicLinkKey]
        var bytes: Int64 = 0
        var files = 0

        func add(_ u: URL) {
            guard let v = try? u.resourceValues(forKeys: Set(keys)), v.isRegularFile == true else { return }
            if let ident = v.fileResourceIdentifier as? Data, !seen.insert(ident).inserted { return }
            bytes += Int64(v.totalFileAllocatedSize ?? 0)
            files += 1
        }

        var isDir: ObjCBool = false
        guard fm.fileExists(atPath: path, isDirectory: &isDir) else { return (0, 0) }
        if !isDir.boolValue {
            add(url)
            return (bytes, files)
        }
        guard let walker = fm.enumerator(at: url, includingPropertiesForKeys: keys, options: [], errorHandler: { _, _ in true })
        else { return (0, 0) }
        for case let u as URL in walker { add(u) }
        return (bytes, files)
    }

    static func size(of path: String) -> (bytes: Int64, files: Int) {
        var seen = Set<Data>()
        return size(of: path, seen: &seen)
    }

    private static func children(_ path: String) -> [String] {
        ((try? FileManager.default.contentsOfDirectory(atPath: path)) ?? [])
            .filter { !$0.hasPrefix(".") }.sorted().map { path + "/" + $0 }
    }

    struct Inputs: Sendable {
        var stateDir: String
        var dataDir: String
        var appSupport: String
        var appBundle: String
        var sandboxNames: [String: String]
        /// Each model's files, by model.
        var models: [(id: String, title: String, files: [String])]
    }

    /// Walks everything. Runs off the main thread: tens of gigabytes of model
    /// files are a handful of large files, and a sandbox is mostly one disk.
    static func measure(_ input: Inputs) -> Report {
        var report = Report()
        let fm = FileManager.default
        var seen = Set<Data>()

        // Model files: each model's own files, then whatever else is in the
        // folder that no model names.
        var modelItems: [Item] = []
        var modelBytes: Int64 = 0
        for m in input.models {
            var bytes: Int64 = 0
            var count = 0
            var shared = 0
            for f in m.files where fm.fileExists(atPath: f) {
                let before = seen.count
                let s = size(of: f, seen: &seen)
                if seen.count == before { shared += 1 }
                bytes += s.bytes
                count += s.files
            }
            guard count > 0 || shared > 0 else { continue }
            let folder = m.files.first.map { ($0 as NSString).deletingLastPathComponent } ?? input.dataDir + "/weights"
            var detail = Fmt.plural(count + shared, "file")
            if shared > 0 { detail += ", \(shared) shared with a model above" }
            modelItems.append(Item(name: m.title, detail: detail, path: folder, bytes: bytes, files: count, ref: m.id))
            modelBytes += bytes
        }
        let weights = input.dataDir + "/weights"
        let rest = size(of: weights, seen: &seen)
        if rest.bytes > 0 {
            modelItems.append(Item(
                name: "Other files", detail: "in the models folder, named by no model here: partial downloads, or models removed without their files",
                path: weights, bytes: rest.bytes, files: rest.files))
            modelBytes += rest.bytes
        }
        report.categories.append(Category(
            id: "models", title: "Models", about: "The weights of the models you downloaded. By far the largest part.",
            path: weights, bytes: modelBytes, items: modelItems.sorted { $0.bytes > $1.bytes }))

        // Sandboxes: each one's disk, event log and collected changes.
        var sandboxItems: [Item] = []
        for dir in children(input.stateDir + "/sandboxes") {
            let id = (dir as NSString).lastPathComponent
            let s = size(of: dir)
            sandboxItems.append(Item(name: input.sandboxNames[id] ?? id, detail: id, path: dir, bytes: s.bytes, files: s.files, ref: id))
        }
        report.categories.append(Category(
            id: "sandboxes", title: "Sandboxes",
            about: "Each sandbox's disk, its event log and the changes waiting for you. A disk starts as a copy-on-write clone of the base disk, so the space really used is less than the sum.",
            path: input.stateDir + "/sandboxes", bytes: sandboxItems.reduce(0) { $0 + $1.bytes },
            items: sandboxItems.sorted { $0.bytes > $1.bytes }))

        // Scratch folders: the projects of sandboxes started without a folder.
        var scratchItems: [Item] = []
        for dir in children(input.stateDir + "/scratch") {
            let s = size(of: dir)
            scratchItems.append(Item(name: (dir as NSString).lastPathComponent, path: dir, bytes: s.bytes, files: s.files))
        }
        report.categories.append(Category(
            id: "scratch", title: "Folders Groundstop made",
            about: "The project folders of sandboxes started without one. What you applied from those sandboxes is here; a folder stays when its sandbox is removed.",
            path: input.stateDir + "/scratch", bytes: scratchItems.reduce(0) { $0 + $1.bytes },
            items: scratchItems.sorted { $0.bytes > $1.bytes }))

        // What sandboxes run on.
        var partItems: [Item] = []
        let parts: [(String, String, String)] = [
            ("runtimes", "Model runtimes", "llama.cpp, Splash: the programs that serve models"),
            ("images", "Base disk", "what every sandbox's disk starts from"),
            ("guest", "Guest system", "the kernel and first files of a sandbox's machine"),
            ("agent", "Agent", "the coding agent that runs inside a sandbox"),
            ("agent.previous", "Agent, previous version", "kept from the last update"),
            ("engine", "Engine", "the virtual machine engine"),
        ]
        for (dir, name, about) in parts {
            let path = input.dataDir + "/" + dir
            guard fm.fileExists(atPath: path) else { continue }
            let s = size(of: path)
            partItems.append(Item(name: name, detail: about, path: path, bytes: s.bytes, files: s.files))
        }
        let libexec = Paths.home + "/.local/libexec/groundstop"
        if fm.fileExists(atPath: libexec) {
            let s = size(of: libexec)
            partItems.append(Item(name: "Engine, as installed", detail: "shipped with the groundstop command", path: libexec, bytes: s.bytes, files: s.files))
        }
        report.categories.append(Category(
            id: "parts", title: "What sandboxes run on", about: "Installed once and shared by every sandbox.",
            path: input.dataDir, bytes: partItems.reduce(0) { $0 + $1.bytes }, items: partItems))

        // Configuration, recipes and logs.
        var stateItems: [Item] = []
        for (name, about, rel) in [
            ("Model server logs", "the output of each model server Groundstop started", "models"),
            ("Recipes", "your own models, one file each", "recipes"),
            ("Runtime files", "runtimes you added", "runtimes"),
        ] {
            let path = input.stateDir + "/" + rel
            guard fm.fileExists(atPath: path) else { continue }
            let s = size(of: path)
            stateItems.append(Item(name: name, detail: about, path: path, bytes: s.bytes, files: s.files))
        }
        var loose: Int64 = 0
        var looseCount = 0
        for f in children(input.stateDir) {
            var isDir: ObjCBool = false
            guard fm.fileExists(atPath: f, isDirectory: &isDir), !isDir.boolValue else { continue }
            let s = size(of: f)
            loose += s.bytes
            looseCount += s.files
        }
        stateItems.append(Item(
            name: "Configuration and logs", detail: "config.toml, the daemon's and the web app's logs, what you accepted",
            path: input.stateDir, bytes: loose, files: looseCount))
        report.categories.append(Category(
            id: "state", title: "Configuration and logs", about: "Small files in the state folder.",
            path: input.stateDir, bytes: stateItems.reduce(0) { $0 + $1.bytes }, items: stateItems))

        // The app's own: the speech model and the app itself.
        var appItems: [Item] = []
        let speech = input.appSupport + "/Speech"
        if fm.fileExists(atPath: speech) {
            let s = size(of: speech)
            appItems.append(Item(name: "Speech model", detail: "for dictation, on this Mac only", path: speech, bytes: s.bytes, files: s.files, ref: "speech"))
        }
        if !input.appBundle.isEmpty {
            let s = size(of: input.appBundle)
            appItems.append(Item(name: "The app", detail: "Groundstop.app", path: input.appBundle, bytes: s.bytes, files: s.files))
        }
        report.categories.append(Category(
            id: "app", title: "This app", about: "The Mac app keeps nothing of yours but its preferences and, if you use dictation, its speech model.",
            path: input.appSupport, bytes: appItems.reduce(0) { $0 + $1.bytes }, items: appItems))

        if let attrs = try? fm.attributesOfFileSystem(forPath: fm.fileExists(atPath: input.dataDir) ? input.dataDir : Paths.home) {
            report.diskFree = (attrs[.systemFreeSize] as? NSNumber)?.int64Value ?? 0
            report.diskTotal = (attrs[.systemSize] as? NSNumber)?.int64Value ?? 0
        }
        // The volume's own figure counts space the system can reclaim, as the Finder does.
        if let v = try? URL(fileURLWithPath: Paths.home).resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]),
           let free = v.volumeAvailableCapacityForImportantUsage, free > 0 {
            report.diskFree = free
        }
        report.taken = Date()
        return report
    }
}
