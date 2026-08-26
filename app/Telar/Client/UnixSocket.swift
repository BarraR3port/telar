import Darwin
import Foundation

/// A blocking unix-domain socket, thin enough to see through. Network.framework has no public
/// unix-socket endpoint, and the daemon's protocol is small enough that POSIX is less code than any
/// wrapper would be: connect, write one JSON request, read until the peer stops talking.
///
/// Every call blocks, so every caller runs on a detached task. That is deliberate — the alternative
/// is a non-blocking state machine for a socket that answers in microseconds.
final class UnixSocket: @unchecked Sendable {
    enum Failure: Error, LocalizedError {
        case noDaemon(path: String)
        case connectFailed(String)
        case writeFailed(String)
        case closed

        var errorDescription: String? {
            switch self {
            case .noDaemon(let path): "No daemon is listening at \(path)"
            case .connectFailed(let why): "Could not reach the daemon: \(why)"
            case .writeFailed(let why): "Could not talk to the daemon: \(why)"
            case .closed: "The daemon closed the connection"
            }
        }
    }

    private var fd: Int32 = -1
    private let lock = NSLock()

    init(path: String) throws {
        // sun_path is 104 bytes on Darwin, and a runtime directory under a deep home can approach
        // it. Failing here with the path in hand beats a truncated connect to the wrong socket.
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let maxPath = MemoryLayout.size(ofValue: addr.sun_path) - 1
        let bytes = Array(path.utf8)
        guard bytes.count <= maxPath else {
            throw Failure.connectFailed("socket path is longer than \(maxPath) bytes: \(path)")
        }
        withUnsafeMutablePointer(to: &addr.sun_path) { raw in
            raw.withMemoryRebound(to: CChar.self, capacity: maxPath + 1) { dst in
                for (i, b) in bytes.enumerated() { dst[i] = CChar(bitPattern: b) }
                dst[bytes.count] = 0
            }
        }

        let sock = socket(AF_UNIX, SOCK_STREAM, 0)
        guard sock >= 0 else { throw Failure.connectFailed(String(cString: strerror(errno))) }

        // Without this, writing to a socket whose peer has gone raises SIGPIPE, whose default
        // disposition kills the process outright — no exception to catch, no crash report worth
        // reading. A daemon restarting mid-write would take the app down with it. With it, the
        // write returns EPIPE and becomes an ordinary reconnect.
        var on: Int32 = 1
        setsockopt(sock, SOL_SOCKET, SO_NOSIGPIPE, &on, socklen_t(MemoryLayout<Int32>.size))

        let size = socklen_t(MemoryLayout<sockaddr_un>.size)
        let ok = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) { connect(sock, $0, size) }
        }
        guard ok == 0 else {
            let why = errno
            close(sock)
            // ENOENT and ECONNREFUSED both mean the same thing to a human: nothing is running.
            // An orphaned socket file left by a SIGKILLed daemon produces the second.
            if why == ENOENT || why == ECONNREFUSED { throw Failure.noDaemon(path: path) }
            throw Failure.connectFailed(String(cString: strerror(why)))
        }
        fd = sock
    }

    deinit { shutdownNow() }

    /// Closing from another thread is how a stream is cancelled: the blocked `read` returns 0 and
    /// the reader unwinds. `shutdown` before `close` so a reader parked in the kernel wakes up
    /// rather than holding a descriptor that has already been reused.
    func shutdownNow() {
        lock.lock()
        defer { lock.unlock() }
        guard fd >= 0 else { return }
        shutdown(fd, SHUT_RDWR)
        close(fd)
        fd = -1
    }

    /// The descriptor is read under the lock and the syscall made on the copy: holding the lock
    /// across a blocking `read` would mean `shutdownNow` — whose whole job is to interrupt that
    /// read — waiting for it to return first.
    private var descriptor: Int32? {
        lock.lock()
        defer { lock.unlock() }
        return fd >= 0 ? fd : nil
    }

    func write(_ data: Data) throws {
        var rest = data
        while !rest.isEmpty {
            guard let fd = descriptor else { throw Failure.closed }
            let written = rest.withUnsafeBytes { buf in
                Darwin.write(fd, buf.baseAddress, buf.count)
            }
            if written <= 0 {
                if errno == EINTR { continue }
                throw Failure.writeFailed(String(cString: strerror(errno)))
            }
            rest = rest.dropFirst(written)
        }
    }

    /// Returns nil at end of stream. A short read is normal, not an error: the caller frames.
    func read(max: Int = 64 * 1024) throws -> Data? {
        var buf = [UInt8](repeating: 0, count: max)
        while true {
            guard let fd = descriptor else { return nil }
            let n = buf.withUnsafeMutableBytes { Darwin.read(fd, $0.baseAddress, max) }
            if n > 0 { return Data(buf[0..<n]) }
            if n == 0 { return nil }
            if errno == EINTR { continue }
            if errno == EBADF || errno == ECONNRESET { return nil }
            throw Failure.closed
        }
    }

    /// Reads to end of stream. For request/response commands, where the daemon answers once and
    /// closes.
    func readToEnd() throws -> Data {
        var out = Data()
        while let chunk = try read() { out.append(chunk) }
        return out
    }
}
