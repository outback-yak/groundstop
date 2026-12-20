import AVFoundation
import CoreML
import FluidAudio
import Foundation
import Observation

/// Dictation on this Mac: hold to talk, and the words land in the composer for
/// you to read before you send them. The speech model is Cohere Transcribe 2.0
/// Nano (Apache 2.0, 450M parameters) through FluidAudio's Core ML build, on the
/// Neural Engine, so it never competes with the agent's model for the GPU. The
/// audio goes nowhere: not to the daemon, not into a sandbox, not off the Mac.
/// (Why this model: docs/research/dictation.md.)
@MainActor
@Observable
final class Dictation {
    enum Phase: Equatable { case idle, recording, transcribing }

    static let modelName = "Cohere Transcribe 2.0 Nano"
    static let diskBytes = 600_000_000
    /// What it costs in memory, as measured on an M2 Max (macos/README.md): the
    /// app itself grows by about 60 MB with the model loaded. The weights run
    /// on the Neural Engine, whose memory macOS does not charge to the app;
    /// they are about half a gigabyte on disk.
    static let memoryNote = "the app grows by about 60 MB, and the Neural Engine holds the weights, about half a gigabyte, outside the app"

    /// The languages the model knows. Nepali and Hindi are not among them.
    static let languages: [(code: String, name: String)] =
        CohereAsrConfig.Language.allCases.map { ($0.rawValue, $0.englishName) }.sorted { $0.name < $1.name }

    private(set) var phase: Phase = .idle
    private(set) var installed = false
    private(set) var downloading = false
    private(set) var downloadFraction = 0.0
    private(set) var downloadNote = ""
    private(set) var loaded = false
    private(set) var loading = false
    private(set) var level: Float = 0
    private(set) var recordingSince: Date?
    private(set) var micDenied = false
    /// The last request, timed: what the user reads to see it is quick.
    private(set) var lastTiming = ""
    var error: String?

    /// Where finished text goes: the composer that is on screen.
    @ObservationIgnored var sink: ((String) -> Void)?

    @ObservationIgnored private var models: CoherePipeline.LoadedModels?
    @ObservationIgnored private let pipeline = CoherePipeline()
    @ObservationIgnored private let recorder = Recorder()
    @ObservationIgnored private var lastUsed = Date()
    @ObservationIgnored private var idleTask: Task<Void, Never>?
    @ObservationIgnored private var levelTask: Task<Void, Never>?
    @ObservationIgnored private var loadTask: Task<CoherePipeline.LoadedModels, Error>?

    init() {
        installed = Self.modelDirectory() != nil
    }

    var available: Bool { Prefs.shared.dictationEnabled && installed }
    var busy: Bool { phase != .idle }

    /// The folder that holds the model's files, wherever under the speech folder
    /// the download put them.
    static func modelDirectory() -> URL? {
        let root = URL(fileURLWithPath: Paths.speechDir)
        guard let walker = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil, options: [.skipsHiddenFiles]) else { return nil }
        for case let url as URL in walker where url.pathExtension == "mlmodelc" {
            walker.skipDescendants()
            let dir = url.deletingLastPathComponent()
            let names = (try? FileManager.default.contentsOfDirectory(atPath: dir.path)) ?? []
            let hasEncoder = names.contains { $0.hasPrefix("cohere_encoder") && $0.hasSuffix(".mlmodelc") }
            let hasDecoder = names.contains { $0.hasPrefix("cohere_decoder") && $0.hasSuffix(".mlmodelc") }
            if hasEncoder && hasDecoder && names.contains(where: { $0.hasPrefix("vocab") }) { return dir }
        }
        return nil
    }

    // MARK: The model's files

    /// Downloads the model: about 0.6 GB, once.
    func install() async {
        guard !downloading else { return }
        downloading = true
        downloadFraction = 0
        downloadNote = "Looking up the files…"
        error = nil
        defer { downloading = false }
        do {
            let root = URL(fileURLWithPath: Paths.speechDir)
            try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
            try await ModelHub.download(.cohereTranscribe2NanoCoreml, to: root) { [weak self] progress in
                Task { @MainActor in
                    guard let self else { return }
                    self.downloadFraction = progress.fractionCompleted
                    switch progress.phase {
                    case .listing: self.downloadNote = "Looking up the files…"
                    case .downloading(let done, let total): self.downloadNote = "Downloading · file \(min(done + 1, total)) of \(total)"
                    case .compiling(let name): self.downloadNote = "Preparing \(name)…"
                    }
                }
            }
            installed = Self.modelDirectory() != nil
            if !installed { error = "The speech model's files did not all arrive. Try again." }
            downloadFraction = 1
            if installed {
                // macOS prepares a model for the Neural Engine on its first load,
                // which takes about twenty seconds, once. Do it now, not when the
                // user first talks.
                downloadNote = "Preparing the model for the Neural Engine (about 20 seconds, once)…"
                _ = try? await load()
            }
        } catch {
            self.error = "The speech model could not be downloaded: \(error.localizedDescription)"
        }
    }

    /// Deletes the model's files and frees its memory.
    func uninstall() {
        unload()
        try? FileManager.default.removeItem(atPath: Paths.speechDir)
        installed = false
    }

    // MARK: Loading and unloading

    /// Loads the model if it is not in memory. The first load after a download
    /// compiles it for the Neural Engine and takes a while; later ones are quick.
    @discardableResult
    func load() async throws -> CoherePipeline.LoadedModels {
        if let models { return models }
        if let loadTask { return try await loadTask.value }
        guard let dir = Self.modelDirectory() else { throw DictationError.notInstalled }
        loading = true
        let task = Task.detached(priority: .userInitiated) {
            try await CoherePipeline.loadModels(
                encoderDir: dir, decoderDir: dir, vocabDir: dir, model: .transcribe2Nano, wordTimestamps: false)
        }
        loadTask = task
        defer {
            loading = false
            loadTask = nil
        }
        let m = try await task.value
        models = m
        loaded = true
        lastUsed = Date()
        watchIdle()
        return m
    }

    func unload() {
        models = nil
        loaded = false
        idleTask?.cancel()
        idleTask = nil
    }

    /// Frees the model after the idle time the user chose: a small Mac wants
    /// the half gigabyte the Neural Engine holds back for a sandbox.
    private func watchIdle() {
        idleTask?.cancel()
        idleTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(30))
                guard let self, !Task.isCancelled else { return }
                let minutes = Prefs.shared.dictationIdleMinutes
                if minutes > 0, self.phase == .idle, Date().timeIntervalSince(self.lastUsed) > Double(minutes) * 60 {
                    self.unload()
                    return
                }
            }
        }
    }

    // MARK: Talking

    func toggle() {
        switch phase {
        case .idle: Task { await begin() }
        case .recording: Task { await end() }
        case .transcribing: break
        }
    }

    func begin() async {
        guard phase == .idle, available else { return }
        error = nil
        switch AVCaptureDevice.authorizationStatus(for: .audio) {
        case .authorized:
            break
        case .notDetermined:
            guard await AVCaptureDevice.requestAccess(for: .audio) else {
                micDenied = true
                return
            }
        default:
            micDenied = true
            error = "Groundstop may not use the microphone. Allow it in System Settings › Privacy & Security › Microphone."
            return
        }
        micDenied = false
        do {
            try recorder.start()
        } catch {
            self.error = "The microphone did not start: \(error.localizedDescription)"
            return
        }
        phase = .recording
        recordingSince = Date()
        // Warm the model while the user talks, so that letting go is quick.
        Task { try? await self.load() }
        levelTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(60))
                guard let self, self.phase == .recording else { return }
                self.level = self.recorder.level
                // Two minutes is more than a request needs; stop there.
                if let since = self.recordingSince, Date().timeIntervalSince(since) > 120 { await self.end() }
            }
        }
    }

    /// Stops listening without transcribing.
    func cancel() {
        guard phase == .recording else { return }
        _ = recorder.stop()
        levelTask?.cancel()
        phase = .idle
        level = 0
        recordingSince = nil
    }

    /// Stops listening and writes what was said into the composer.
    func end() async {
        guard phase == .recording else { return }
        levelTask?.cancel()
        let (samples, rate) = recorder.stop()
        level = 0
        recordingSince = nil
        let seconds = Double(samples.count) / max(rate, 1)
        guard seconds > 0.3 else {
            phase = .idle
            return
        }
        phase = .transcribing
        defer { phase = .idle }
        do {
            let text = try await transcribe(samples: samples, sampleRate: rate)
            lastUsed = Date()
            if text.isEmpty {
                error = "Nothing was heard. Check which microphone is the input in System Settings › Sound."
            } else {
                sink?(text)
            }
        } catch {
            self.error = "Could not transcribe: \(error.localizedDescription)"
        }
    }

    /// Transcribes mono samples at any rate. Used by the composer and by the
    /// self-check in Settings.
    func transcribe(samples: [Float], sampleRate: Double) async throws -> String {
        let models = try await load()
        let language = CohereAsrConfig.Language(rawValue: Prefs.shared.dictationLanguage)
        let mode: CohereAsrConfig.TranscriptMode = Prefs.shared.dictationMode == "verbatim" ? .verbatim : .clean
        let pipeline = self.pipeline
        let started = Date()
        let result = try await Task.detached(priority: .userInitiated) {
            let audio = try AudioConverter(sampleRate: 16000).resample(samples, from: sampleRate)
            return try await pipeline.transcribeLong(audio: audio, models: models, language: language, transcriptMode: mode)
        }.value
        let took = Date().timeIntervalSince(started)
        lastTiming = String(format: "%.1f s of speech in %.2f s", Double(samples.count) / max(sampleRate, 1), took)
        return result.text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Transcribes an audio file: the self-check, and the command line's test.
    func transcribe(file: URL) async throws -> String {
        let audio = try AVAudioFile(forReading: file)
        let format = audio.processingFormat
        guard let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(audio.length)) else {
            throw DictationError.unreadable
        }
        try audio.read(into: buffer)
        guard let channel = buffer.floatChannelData?[0] else { throw DictationError.unreadable }
        let samples = Array(UnsafeBufferPointer(start: channel, count: Int(buffer.frameLength)))
        return try await transcribe(samples: samples, sampleRate: format.sampleRate)
    }
}

enum DictationError: Error, LocalizedError {
    case notInstalled, unreadable

    var errorDescription: String? {
        switch self {
        case .notInstalled: return "The speech model is not downloaded."
        case .unreadable: return "The audio could not be read."
        }
    }
}

/// Records the microphone into memory: the first channel, at the device's own
/// rate. Nothing is written to disk.
final class Recorder: @unchecked Sendable {
    private let engine = AVAudioEngine()
    private let lock = NSLock()
    private var samples: [Float] = []
    private var rate: Double = 48000
    private var currentLevel: Float = 0

    var level: Float {
        lock.lock()
        defer { lock.unlock() }
        return currentLevel
    }

    func start() throws {
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else {
            throw NSError(domain: "Groundstop", code: 1, userInfo: [NSLocalizedDescriptionKey: "no microphone is connected"])
        }
        lock.lock()
        samples.removeAll(keepingCapacity: true)
        rate = format.sampleRate
        currentLevel = 0
        lock.unlock()
        input.removeTap(onBus: 0)
        input.installTap(onBus: 0, bufferSize: 2048, format: format) { [weak self] buffer, _ in
            guard let self, let channel = buffer.floatChannelData?[0] else { return }
            let count = Int(buffer.frameLength)
            let chunk = UnsafeBufferPointer(start: channel, count: count)
            var sum: Float = 0
            for v in chunk { sum += v * v }
            let rms = count > 0 ? (sum / Float(count)).squareRoot() : 0
            // Speech sits around -40 to -10 dBFS; map that onto 0 to 1.
            let db = 20 * log10(max(rms, 1e-6))
            let shown = max(0, min(1, (db + 50) / 40))
            self.lock.lock()
            self.samples.append(contentsOf: chunk)
            self.currentLevel = self.currentLevel * 0.6 + shown * 0.4
            self.lock.unlock()
        }
        engine.prepare()
        try engine.start()
    }

    func stop() -> (samples: [Float], rate: Double) {
        engine.inputNode.removeTap(onBus: 0)
        engine.stop()
        lock.lock()
        defer { lock.unlock() }
        let out = samples
        samples.removeAll()
        currentLevel = 0
        return (out, rate)
    }
}
