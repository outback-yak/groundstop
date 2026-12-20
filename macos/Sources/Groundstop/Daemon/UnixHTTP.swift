import Darwin
import Foundation

/// HTTP/1.1 over a Unix socket: what the daemon speaks (SPEC 13). URLSession
/// has no Unix sockets, and the protocol used here is small: one request per
/// connection, answers read to the end, and event streams read as they arrive.
struct UnixHTTP: Sendable {
    let socketPath: String

    struct Response: Sendable {
        var status: Int
        var headers: [String: String]
        var body: Data
    }

    struct ServerEvent: Sendable {
        var event: String
        var data: String
    }

    enum Failure: Error, LocalizedError {
        case notRunning(String)
        case io(String)
        case malformed

        var errorDescription: String? {
            switch self {
            case .notRunning(let why): return "The daemon is not answering (\(why))."
            case .io(let why): return "The connection to the daemon failed: \(why)."
            case .malformed: return "The daemon sent an answer this app could not read."
            }
        }
    }

    private static let queue = DispatchQueue(label: "groundstop.http", qos: .userInitiated, attributes: .concurrent)

    // MARK: - One request, one answer

    func send(
        method: String, path: String, body: Data? = nil, contentType: String = "application/json",
        timeout: TimeInterval = 30
    ) async throws -> Response {
        try await withCheckedThrowingContinuation { cont in
            Self.queue.async {
                do {
                    cont.resume(returning: try self.sendBlocking(
                        method: method, path: path, body: body, contentType: contentType, timeout: timeout))
                } catch {
                    cont.resume(throwing: error)
                }
            }
        }
    }

    private func sendBlocking(
        method: String, path: String, body: Data?, contentType: String, timeout: TimeInterval
    ) throws -> Response {
        let fd = try connect(timeout: timeout)
        defer { close(fd) }
        try writeAll(fd, request(method: method, path: path, body: body, contentType: contentType, accept: "application/json"))
        var raw = Data()
        var buf = [UInt8](repeating: 0, count: 64 * 1024)
        while true {
            let n = read(fd, &buf, buf.count)
            if n > 0 {
                raw.append(buf, count: n)
            } else if n == 0 {
                break
            } else if errno == EINTR {
                continue
            } else if errno == EAGAIN || errno == EWOULDBLOCK {
                throw Failure.io("no answer within \(Int(timeout)) seconds")
            } else {
                throw Failure.io(String(cString: strerror(errno)))
            }
        }
        guard let split = raw.range(of: Data("\r\n\r\n".utf8)) else { throw Failure.malformed }
        let (status, headers) = try Self.parseHead(raw.subdata(in: raw.startIndex..<split.lowerBound))
        var payload = raw.subdata(in: split.upperBound..<raw.endIndex)
        if headers["transfer-encoding"]?.lowercased().contains("chunked") == true {
            var decoder = ChunkedDecoder()
            payload = decoder.feed(payload)
        } else if let len = headers["content-length"].flatMap(Int.init), len < payload.count {
            payload = payload.prefix(len)
        }
        return Response(status: status, headers: headers, body: payload)
    }

    // MARK: - Server-sent events

    /// A stream of server-sent events that ends when the server closes it or the
    /// consumer stops listening. A status other than 200 ends it with an error.
    func events(path: String) -> AsyncThrowingStream<ServerEvent, Error> {
        AsyncThrowingStream(bufferingPolicy: .unbounded) { continuation in
            let handle = SocketHandle()
            continuation.onTermination = { _ in handle.cancel() }
            Thread.detachNewThread {
                // The descriptor is closed here and nowhere else, when this thread
                // is done with it.
                defer { handle.finish() }
                do {
                    let fd = try self.connect(timeout: 0)
                    guard handle.adopt(fd) else { return }
                    try self.writeAll(fd, self.request(method: "GET", path: path, body: nil, contentType: "", accept: "text/event-stream"))
                    var head = Data()
                    var headers: [String: String]?
                    var chunked = false
                    var decoder = ChunkedDecoder()
                    var parser = EventParser()
                    var buf = [UInt8](repeating: 0, count: 32 * 1024)
                    while true {
                        let n = read(fd, &buf, buf.count)
                        if n == 0 { break }
                        if n < 0 {
                            if errno == EINTR { continue }
                            throw Failure.io(String(cString: strerror(errno)))
                        }
                        var chunk = Data(buf[0..<n])
                        if headers == nil {
                            head.append(chunk)
                            guard let split = head.range(of: Data("\r\n\r\n".utf8)) else { continue }
                            let (status, h) = try Self.parseHead(head.subdata(in: head.startIndex..<split.lowerBound))
                            chunk = head.subdata(in: split.upperBound..<head.endIndex)
                            if status != 200 {
                                // The rest of a short error answer follows at once.
                                var rest = chunk
                                while true {
                                    let m = read(fd, &buf, buf.count)
                                    if m <= 0 { break }
                                    rest.append(buf, count: m)
                                }
                                if h["transfer-encoding"]?.lowercased().contains("chunked") == true {
                                    var d = ChunkedDecoder()
                                    rest = d.feed(rest)
                                }
                                throw DaemonError.from(status: status, body: rest)
                            }
                            headers = h
                            chunked = h["transfer-encoding"]?.lowercased().contains("chunked") == true
                        }
                        let payload = chunked ? decoder.feed(chunk) : chunk
                        for event in parser.feed(payload) { continuation.yield(event) }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
        }
    }

    // MARK: - The socket

    private func connect(timeout: TimeInterval) throws -> Int32 {
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw Failure.io(String(cString: strerror(errno))) }
        var one: Int32 = 1
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
        if timeout > 0 {
            var tv = timeval(tv_sec: Int(timeout), tv_usec: 0)
            setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))
            setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))
        }
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(socketPath.utf8)
        let capacity = MemoryLayout.size(ofValue: addr.sun_path)
        guard bytes.count < capacity else {
            close(fd)
            throw Failure.io("the socket's path is longer than a Unix socket allows")
        }
        withUnsafeMutableBytes(of: &addr.sun_path) { raw in
            raw.copyBytes(from: bytes)
            raw[bytes.count] = 0
        }
        let result = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                Darwin.connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        guard result == 0 else {
            let code = errno
            close(fd)
            if code == ENOENT { throw Failure.notRunning("no socket at \(socketPath)") }
            if code == ECONNREFUSED { throw Failure.notRunning("nothing listens on its socket") }
            throw Failure.io(String(cString: strerror(code)))
        }
        return fd
    }

    private func request(method: String, path: String, body: Data?, contentType: String, accept: String) -> Data {
        var head = "\(method) \(path) HTTP/1.1\r\nHost: groundstop\r\nUser-Agent: Groundstop.app\r\nAccept: \(accept)\r\nConnection: close\r\n"
        if let body {
            head += "Content-Type: \(contentType)\r\nContent-Length: \(body.count)\r\n"
        } else if method != "GET" && method != "HEAD" {
            head += "Content-Length: 0\r\n"
        }
        head += "\r\n"
        var data = Data(head.utf8)
        if let body { data.append(body) }
        return data
    }

    private func writeAll(_ fd: Int32, _ data: Data) throws {
        try data.withUnsafeBytes { (raw: UnsafeRawBufferPointer) in
            var offset = 0
            while offset < raw.count {
                let n = write(fd, raw.baseAddress! + offset, raw.count - offset)
                if n > 0 {
                    offset += n
                } else if errno == EINTR {
                    continue
                } else {
                    throw Failure.io(String(cString: strerror(errno)))
                }
            }
        }
    }

    private static func parseHead(_ head: Data) throws -> (Int, [String: String]) {
        guard let text = String(data: head, encoding: .utf8) ?? String(data: head, encoding: .isoLatin1) else {
            throw Failure.malformed
        }
        let lines = text.components(separatedBy: "\r\n")
        let parts = (lines.first ?? "").split(separator: " ", maxSplits: 2)
        guard parts.count >= 2, let status = Int(parts[1]) else { throw Failure.malformed }
        var headers: [String: String] = [:]
        for line in lines.dropFirst() {
            guard let colon = line.firstIndex(of: ":") else { continue }
            let name = line[..<colon].trimmingCharacters(in: .whitespaces).lowercased()
            headers[name] = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
        }
        return (status, headers)
    }
}

/// The file descriptor of a stream. The thread that reads it is the only one
/// that closes it: a consumer that stops listening only wakes that thread. A
/// descriptor closed from another thread could be handed out again, to the next
/// connection, while the old reader still reads from its number, and would then
/// take that connection's bytes.
private final class SocketHandle: @unchecked Sendable {
    private let lock = NSLock()
    private var fd: Int32 = -1
    private var cancelled = false

    /// Takes the descriptor for the reading thread. False when the consumer
    /// has already gone; the thread then has nothing to read.
    func adopt(_ fd: Int32) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        self.fd = fd
        return !cancelled
    }

    /// From the consumer: stop the reader. Its read returns, and it closes up.
    func cancel() {
        lock.lock()
        defer { lock.unlock() }
        cancelled = true
        if fd >= 0 { Darwin.shutdown(fd, SHUT_RDWR) }
    }

    /// From the reading thread, once, when it is done.
    func finish() {
        lock.lock()
        defer { lock.unlock() }
        if fd >= 0 {
            close(fd)
            fd = -1
        }
    }
}

/// Decodes "Transfer-Encoding: chunked" as the bytes arrive.
struct ChunkedDecoder {
    private var buffer = Data()
    private var remaining = 0
    private var finished = false

    mutating func feed(_ data: Data) -> Data {
        buffer.append(data)
        var out = Data()
        while !finished {
            if remaining > 0 {
                guard !buffer.isEmpty else { break }
                let take = min(remaining, buffer.count)
                out.append(buffer.prefix(take))
                buffer.removeFirst(take)
                remaining -= take
                if remaining > 0 { break }
                remaining = -2  // the CRLF that ends the chunk
            }
            if remaining == -2 {
                guard buffer.count >= 2 else { break }
                buffer.removeFirst(2)
                remaining = 0
            }
            guard let eol = buffer.range(of: Data("\r\n".utf8)) else { break }
            let line = String(decoding: buffer[buffer.startIndex..<eol.lowerBound], as: UTF8.self)
            buffer.removeSubrange(buffer.startIndex..<eol.upperBound)
            let hex = line.split(separator: ";").first.map(String.init) ?? ""
            guard let size = Int(hex.trimmingCharacters(in: .whitespaces), radix: 16) else {
                finished = true
                break
            }
            if size == 0 {
                finished = true
                break
            }
            remaining = size
        }
        return out
    }
}

/// Splits a text/event-stream into its events.
struct EventParser {
    private var buffer = Data()

    mutating func feed(_ data: Data) -> [UnixHTTP.ServerEvent] {
        buffer.append(data)
        var events: [UnixHTTP.ServerEvent] = []
        let separator = Data("\n\n".utf8)
        while let end = buffer.range(of: separator) {
            let block = String(decoding: buffer[buffer.startIndex..<end.lowerBound], as: UTF8.self)
            buffer.removeSubrange(buffer.startIndex..<end.upperBound)
            var name = "message"
            var lines: [Substring] = []
            for line in block.split(separator: "\n", omittingEmptySubsequences: false) {
                if line.hasPrefix(":") { continue }
                if line.hasPrefix("event:") {
                    name = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
                } else if line.hasPrefix("data:") {
                    var value = line.dropFirst(5)
                    if value.hasPrefix(" ") { value = value.dropFirst() }
                    lines.append(value)
                }
            }
            if !lines.isEmpty { events.append(.init(event: name, data: lines.joined(separator: "\n"))) }
        }
        return events
    }
}
