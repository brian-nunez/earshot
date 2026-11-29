import EarshotBridge
import EarshotGoBinding
import Foundation
import Testing

/// Smoke tests for the Go-backed engine.
///
/// They build and run on macOS only, after `make xcframework` produces Frameworks/Earshot.xcframework.
@Suite("Go-backed RecorderEngine")
struct GoRecorderEngineTests {
  private final class NullSink: EngineEventSink {
    func receive(_ event: EngineEvent) {}
  }

  private final class Owner: Sendable {}

  private final class RetainingSink: EngineEventSink {
    let owner: Owner

    init(owner: Owner) {
      self.owner = owner
    }

    func receive(_ event: EngineEvent) {}
  }

  private static func config(_ directory: URL) -> EngineConfig {
    EngineConfig(
      dataDirectory: directory.path,
      deviceID: "smoke-test",
      serverURL: "",
      authToken: "",
      sampleRate: 16_000,
      channels: 1,
      sharing: false
    )
  }

  private static func temporaryDirectory() throws -> URL {
    let directory = FileManager.default.temporaryDirectory
      .appendingPathComponent("earshot-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
    return directory
  }

  @Test("creates, searches an empty store, and closes")
  func lifecycle() throws {
    let directory = try Self.temporaryDirectory()
    defer { try? FileManager.default.removeItem(at: directory) }
    let engine: any RecorderEngine = try GoRecorderEngine(
      config: Self.config(directory),
      sink: NullSink()
    )
    #expect(try engine.search(query: "anything", limit: 10).isEmpty)
    try engine.close()
  }

  @Test("close releases the sink even though Go may keep the host")
  func closeReleasesSink() throws {
    let directory = try Self.temporaryDirectory()
    defer { try? FileManager.default.removeItem(at: directory) }
    weak var owner: Owner?
    let engine: any RecorderEngine
    do {
      let strongOwner = Owner()
      owner = strongOwner
      engine = try GoRecorderEngine(
        config: Self.config(directory),
        sink: RetainingSink(owner: strongOwner)
      )
    }
    #expect(owner != nil)
    try engine.close()
    #expect(owner == nil)
  }
}
