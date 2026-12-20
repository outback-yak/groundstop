import Darwin
import Foundation

/// What processes hold in memory, read from the system for this user's own
/// processes. The daemon reports what a model is sized for; this is what it
/// and each sandbox's machine hold right now.
enum ProcessInfoReader {
    struct Usage: Sendable {
        /// What the system charges the process: its own memory, compressed or not.
        var footprint: UInt64 = 0
        /// The pages it has in memory, a mapped model file's among them.
        var resident: UInt64 = 0
        /// Processor time used so far, in nanoseconds.
        var cpuNanos: UInt64 = 0

        /// What it holds, by the larger measure. A model server maps its file,
        /// which only the resident size counts; a virtual machine's memory is
        /// its guest's, which only the footprint counts.
        var held: UInt64 { max(footprint, resident) }
    }

    private static let timebase: (numer: UInt64, denom: UInt64) = {
        var info = mach_timebase_info_data_t()
        mach_timebase_info(&info)
        return (UInt64(info.numer), UInt64(max(info.denom, 1)))
    }()

    static func usage(_ pid: Int32) -> Usage? {
        var info = rusage_info_v4()
        let result = withUnsafeMutablePointer(to: &info) { pointer in
            pointer.withMemoryRebound(to: rusage_info_t?.self, capacity: 1) {
                proc_pid_rusage(pid, RUSAGE_INFO_V4, $0)
            }
        }
        guard result == 0 else { return nil }
        let ticks = info.ri_user_time &+ info.ri_system_time
        return Usage(
            footprint: info.ri_phys_footprint, resident: info.ri_resident_size,
            cpuNanos: ticks &* timebase.numer / timebase.denom)
    }

    static func children(_ pid: Int32) -> [Int32] {
        var buffer = [Int32](repeating: 0, count: 512)
        let bytes = proc_listchildpids(pid, &buffer, Int32(MemoryLayout<Int32>.size * buffer.count))
        guard bytes > 0 else { return [] }
        return Array(buffer.prefix(Int(bytes))).filter { $0 > 0 }
    }

    /// A process and everything it started, the process itself first.
    static func tree(_ pid: Int32) -> [Int32] {
        var out: [Int32] = []
        var queue = [pid]
        var seen = Set<Int32>()
        while let next = queue.popLast() {
            guard seen.insert(next).inserted, seen.count < 2000 else { continue }
            out.append(next)
            queue.append(contentsOf: children(next))
        }
        return out
    }

    static func name(_ pid: Int32) -> String {
        var buffer = [CChar](repeating: 0, count: 256)
        proc_name(pid, &buffer, 256)
        return String(cString: buffer)
    }

    /// The process's arguments, its program first.
    static func arguments(_ pid: Int32) -> [String] {
        var mib: [Int32] = [CTL_KERN, KERN_PROCARGS2, pid]
        var size = 0
        guard sysctl(&mib, 3, nil, &size, nil, 0) == 0, size > 4 else { return [] }
        var buffer = [UInt8](repeating: 0, count: size)
        guard sysctl(&mib, 3, &buffer, &size, nil, 0) == 0 else { return [] }
        let argc = buffer.withUnsafeBytes { $0.load(as: Int32.self) }
        var index = 4
        // The path of the executable, then padding, then the arguments.
        while index < size, buffer[index] != 0 { index += 1 }
        while index < size, buffer[index] == 0 { index += 1 }
        var args: [String] = []
        var start = index
        while index < size, args.count < Int(argc) {
            if buffer[index] == 0 {
                args.append(String(decoding: buffer[start..<index], as: UTF8.self))
                start = index + 1
            }
            index += 1
        }
        return args
    }

    /// Every process of this user: its identifier and its parent's.
    static func all() -> [(pid: Int32, ppid: Int32)] {
        var mib: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_UID, Int32(getuid())]
        var size = 0
        guard sysctl(&mib, 4, nil, &size, nil, 0) == 0 else { return [] }
        let count = size / MemoryLayout<kinfo_proc>.stride
        var procs = [kinfo_proc](repeating: kinfo_proc(), count: count + 16)
        size = procs.count * MemoryLayout<kinfo_proc>.stride
        guard sysctl(&mib, 4, &procs, &size, nil, 0) == 0 else { return [] }
        return procs.prefix(size / MemoryLayout<kinfo_proc>.stride).map {
            ($0.kp_proc.p_pid, $0.kp_eproc.e_ppid)
        }
    }
}

/// The computer's memory as the system counts it.
struct SystemMemory: Sendable {
    var total: UInt64 = 0
    var free: UInt64 = 0
    var wired: UInt64 = 0
    var compressed: UInt64 = 0
    /// Memory of programs that cannot be read back from a file.
    var app: UInt64 = 0
    /// Files kept in memory, which the system gives up when asked.
    var cached: UInt64 = 0
    var swapUsed: UInt64 = 0
    /// 1 normal, 2 warning, 4 critical.
    var pressure: Int = 1

    var used: UInt64 { app + wired + compressed }

    var pressureWords: String {
        switch pressure {
        case 4: return "critical"
        case 2: return "elevated"
        default: return "normal"
        }
    }

    static func read() -> SystemMemory {
        var m = SystemMemory()
        m.total = ProcessInfo.processInfo.physicalMemory
        var stats = vm_statistics64()
        var count = mach_msg_type_number_t(MemoryLayout<vm_statistics64>.size / MemoryLayout<integer_t>.size)
        let result = withUnsafeMutablePointer(to: &stats) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                host_statistics64(mach_host_self(), HOST_VM_INFO64, $0, &count)
            }
        }
        if result == KERN_SUCCESS {
            let page = UInt64(vm_kernel_page_size)
            m.free = (UInt64(stats.free_count) + UInt64(stats.speculative_count)) * page
            m.wired = UInt64(stats.wire_count) * page
            m.compressed = UInt64(stats.compressor_page_count) * page
            let purgeable = UInt64(stats.purgeable_count)
            let internalPages = UInt64(stats.internal_page_count)
            m.app = (internalPages > purgeable ? internalPages - purgeable : 0) * page
            m.cached = (UInt64(stats.external_page_count) + purgeable) * page
        }
        var swap = xsw_usage()
        var size = MemoryLayout<xsw_usage>.size
        if sysctlbyname("vm.swapusage", &swap, &size, nil, 0) == 0 { m.swapUsed = swap.xsu_used }
        var level: Int32 = 1
        var levelSize = MemoryLayout<Int32>.size
        if sysctlbyname("kern.memorystatus_vm_pressure_level", &level, &levelSize, nil, 0) == 0 {
            m.pressure = Int(level)
        }
        return m
    }
}

/// One line of the memory picture: a model server, a sandbox, or a part of
/// Groundstop itself.
struct MemoryEntry: Identifiable, Sendable {
    enum Kind: String, Sendable { case model, sandbox, groundstop }
    var id: String
    var kind: Kind
    var name: String
    var detail: String
    var pids: [Int32]
    var held: UInt64
    var footprint: UInt64
    var resident: UInt64
    /// What it was sized or allowed for: a model's figure, a sandbox's limit.
    var planned: UInt64?
    /// The share of one processor core in use since the last reading.
    var cpu: Double?
}

struct MemorySnapshot: Sendable {
    var system = SystemMemory()
    var entries: [MemoryEntry] = []
    var taken = Date()

    func total(_ kind: MemoryEntry.Kind) -> UInt64 { entries.filter { $0.kind == kind }.reduce(0) { $0 + $1.held } }
    var ours: UInt64 { entries.reduce(0) { $0 + $1.held } }
    /// Everything else in memory: other programs, the system, and files it keeps.
    var other: UInt64 {
        let taken = system.free + ours
        return system.total > taken ? system.total - taken : 0
    }
}

/// Reads the memory picture off the main thread and keeps the last reading of
/// each process's processor time, to turn two readings into a share.
actor MemoryReader {
    private var lastCPU: [Int32: (nanos: UInt64, at: Date)] = [:]

    struct Target: Sendable {
        var id: String
        var kind: MemoryEntry.Kind
        var name: String
        var detail: String
        var pid: Int32
        var planned: UInt64?
    }

    func snapshot(targets: [Target], includeSelf: Bool, speechLoaded: Bool) -> MemorySnapshot {
        var snap = MemorySnapshot()
        snap.system = SystemMemory.read()
        let now = Date()
        var claimed = Set<Int32>()
        var seenNow: [Int32: (UInt64, Date)] = [:]

        func entry(_ t: Target, pids: [Int32]) -> MemoryEntry? {
            var held: UInt64 = 0, foot: UInt64 = 0, res: UInt64 = 0, cpu: Double = 0
            var any = false, cpuKnown = false
            for pid in pids where !claimed.contains(pid) {
                guard let u = ProcessInfoReader.usage(pid) else { continue }
                any = true
                claimed.insert(pid)
                held += u.held
                foot += u.footprint
                res += u.resident
                if let last = lastCPU[pid], now.timeIntervalSince(last.at) > 0.2, u.cpuNanos >= last.nanos {
                    cpu += Double(u.cpuNanos - last.nanos) / 1e9 / now.timeIntervalSince(last.at)
                    cpuKnown = true
                }
                seenNow[pid] = (u.cpuNanos, now)
            }
            guard any else { return nil }
            return MemoryEntry(
                id: t.id, kind: t.kind, name: t.name, detail: t.detail, pids: pids, held: held, footprint: foot,
                resident: res, planned: t.planned, cpu: cpuKnown ? cpu : nil)
        }

        // Sandboxes and models first, so that the daemon's own line counts only
        // what is left of its tree.
        for t in targets {
            if let e = entry(t, pids: ProcessInfoReader.tree(t.pid)) { snap.entries.append(e) }
        }

        // Groundstop's own processes: the daemon, the web app, anything else it runs.
        for (pid, _) in ProcessInfoReader.all() where !claimed.contains(pid) {
            guard ProcessInfoReader.name(pid) == "groundstop" else { continue }
            let args = ProcessInfoReader.arguments(pid)
            let role = args.dropFirst().first ?? ""
            let name: String
            switch role {
            case "daemon": name = "The daemon"
            case "web", "webapp", "web-serve": name = "The web app"
            case "supervisor": continue  // a sandbox's, counted with it or gone
            default: name = "groundstop \(role)"
            }
            let t = Target(id: "gs-\(pid)", kind: .groundstop, name: name, detail: "process \(pid)", pid: pid)
            if let e = entry(t, pids: [pid]) { snap.entries.append(e) }
        }

        if includeSelf {
            let me = getpid()
            let t = Target(
                id: "app", kind: .groundstop, name: "This app",
                detail: speechLoaded ? "with the speech model loaded" : "process \(me)", pid: me)
            if let e = entry(t, pids: [me]) { snap.entries.append(e) }
        }

        lastCPU = seenNow.mapValues { (nanos: $0.0, at: $0.1) }
        snap.taken = now
        return snap
    }
}
