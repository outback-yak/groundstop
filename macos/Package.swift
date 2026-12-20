// swift-tools-version: 6.2
import PackageDescription

// The Groundstop Mac app: a native front end to the daemon (docs/API.md).
// Built with Swift Package Manager alone, so it needs the Command Line
// Tools and not Xcode; scripts/build-app.sh makes the .app bundle.
let package = Package(
    name: "GroundstopApp",
    platforms: [.macOS(.v26)],
    dependencies: [
        // On-device dictation: Cohere Transcribe 2.0 Nano through Core ML on the
        // Neural Engine. No traits: speech-to-text only, without the text-to-speech
        // and diarization subsystems.
        .package(url: "https://github.com/FluidInference/FluidAudio", exact: "0.18.7", traits: [])
    ],
    targets: [
        .executableTarget(
            name: "Groundstop",
            dependencies: [.product(name: "FluidAudio", package: "FluidAudio")],
            path: "Sources/Groundstop",
            swiftSettings: [.swiftLanguageMode(.v5)]
        )
    ]
)
