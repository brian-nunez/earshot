import EarshotBridge
import Foundation
import Synchronization

/// Runs blocking work on a dedicated thread, the way a Go callback arrives.
func onBlockingThread<Value: Sendable>(
  _ body: @escaping @Sendable () throws -> Value
) async throws -> Value {
  try await withCheckedThrowingContinuation { continuation in
    let thread = Thread {
      continuation.resume(with: Result { try body() })
    }
    thread.start()
  }
}

/// An error a test double throws on purpose.
struct ExpectedFailure: Error, Equatable {
  let reason: String
}

/// Records every event it receives.
final class RecordingSink: EngineEventSink {
  private let received = Mutex<[EngineEvent]>([])

  var events: [EngineEvent] {
    received.withLock { $0 }
  }

  func receive(_ event: EngineEvent) {
    received.withLock { $0.append(event) }
  }
}

/// A transcriber that returns a fixed result or error.
struct StubTranscriber: PlatformTranscriber {
  let engineID = "stub"
  let engineVersion = "1.0.0"
  let outcome: Result<TranscriptionResult, ExpectedFailure>

  func transcribe(wavURL: URL) async throws -> TranscriptionResult {
    try outcome.get()
  }
}

/// A transcriber that hops to the main actor before returning.
struct MainActorTranscriber: PlatformTranscriber {
  let engineID = "main-actor"
  let engineVersion = "1.0.0"
  let result: TranscriptionResult

  func transcribe(wavURL: URL) async throws -> TranscriptionResult {
    await MainActor.run { result }
  }
}

/// A transcriber that waits until cancelled and then reports it.
struct HangingTranscriber: PlatformTranscriber {
  let engineID = "hanging"
  let engineVersion = "1.0.0"
  let cancelled = DispatchSemaphore(value: 0)

  func transcribe(wavURL: URL) async throws -> TranscriptionResult {
    try await withTaskCancellationHandler {
      try await Task.sleep(for: .seconds(60))
      throw ExpectedFailure(reason: "not cancelled")
    } onCancel: {
      cancelled.signal()
    }
  }
}

let sampleResult = TranscriptionResult(
  language: "en-US",
  model: "on-device",
  text: "hello world",
  segments: [
    Segment(startMilliseconds: 0, endMilliseconds: 400, text: "hello", confidence: 0.9),
    Segment(startMilliseconds: 400, endMilliseconds: 900, text: "world", confidence: 0.75),
  ]
)

/// Reads the shared wire contract fixtures in contract/wire at the repository
/// root, so the Go, Swift, and Kotlin tests check the same documents.
enum WireFixture {
  static let directory = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent()  // EarshotBridgeTests
    .deletingLastPathComponent()  // Tests
    .deletingLastPathComponent()  // platform/apple
    .deletingLastPathComponent()  // platform
    .deletingLastPathComponent()  // repository root
    .appendingPathComponent("contract/wire")

  /// The text of one fixture file.
  static func text(_ name: String) throws -> String {
    try String(contentsOf: directory.appendingPathComponent(name), encoding: .utf8)
  }
}

/// A JSON document as a tree of values, so two documents compare by value
/// regardless of key order and whitespace.
enum JSONValue: Decodable, Equatable {
  case null
  case bool(Bool)
  case number(Double)
  case string(String)
  case array([Self])
  case object([String: Self])

  init(from decoder: any Decoder) throws {
    let container = try decoder.singleValueContainer()
    if container.decodeNil() {
      self = .null
    } else if let value = try? container.decode(Bool.self) {
      self = .bool(value)
    } else if let value = try? container.decode(Double.self) {
      self = .number(value)
    } else if let value = try? container.decode(String.self) {
      self = .string(value)
    } else if let value = try? container.decode([Self].self) {
      self = .array(value)
    } else {
      self = .object(try container.decode([String: Self].self))
    }
  }

  /// Parses a JSON document.
  static func parse(_ json: String) throws -> Self {
    try JSONDecoder().decode(Self.self, from: Data(json.utf8))
  }
}

/// An object that only exists to be retained, so a test can watch it go.
final class Owner: Sendable {}

/// A sink that retains its owner, the way an app's sink usually does.
final class RetainingSink: EngineEventSink {
  let owner: Owner

  init(owner: Owner) {
    self.owner = owner
  }

  func receive(_ event: EngineEvent) {}
}

/// A transcriber that retains its owner and counts identity reads.
final class RetainingTranscriber: PlatformTranscriber {
  let owner: Owner
  private let identityReads = Mutex(0)

  init(owner: Owner) {
    self.owner = owner
  }

  var reads: Int {
    identityReads.withLock { $0 }
  }

  var engineID: String {
    identityReads.withLock { $0 += 1 }
    return "retaining"
  }

  var engineVersion: String {
    identityReads.withLock { $0 += 1 }
    return "2.0.0"
  }

  func transcribe(wavURL: URL) async throws -> TranscriptionResult {
    sampleResult
  }
}
