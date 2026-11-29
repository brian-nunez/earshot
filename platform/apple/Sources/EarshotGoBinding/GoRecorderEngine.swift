internal import Earshot
public import EarshotBridge
public import Foundation

/// A ``RecorderEngine`` backed by the gomobile-generated Go engine.
///
/// This is the only type that talks to the generated `Earshot` module. The
/// module is imported internally, so no generated type appears in this
/// target's public API. App code depends on ``RecorderEngine`` and creates
/// this type once at its composition root.
///
/// The Go engine serializes calls internally, so the wrapper is safe to call
/// from any thread. Each method blocks until Go returns. Go errors are
/// rethrown as ``BridgeError/engineFailed(operation:message:)``.
public final class GoRecorderEngine: RecorderEngine, @unchecked Sendable {
  // The Go engine is thread-safe and never reassigned after init. The
  // adapters are retained here so their lifetime matches the engine's,
  // whatever the gomobile reference tracker does on the Go side. close()
  // empties them, so a retained adapter holds no app object.
  private let engine: EarshotEngine
  private let host: GoEngineHost
  private let transcriber: GoTranscriber?

  /// Creates and configures a Go engine.
  ///
  /// - Parameters:
  ///   - config: The engine configuration.
  ///   - sink: The sink that receives engine events.
  ///   - transcriber: The platform speech recognizer, if any.
  ///   - transcriptionTimeout: How long one transcription may take before it
  ///     is cancelled. The default is ``TranscriberRelay/defaultTimeout``.
  /// - Throws: ``BridgeError/encodingFailed(_:)`` for an unencodable config or
  ///   ``BridgeError/engineFailed(operation:message:)`` when Go rejects it.
  public init(
    config: EngineConfig,
    sink: any EngineEventSink,
    transcriber: (any PlatformTranscriber)? = nil,
    transcriptionTimeout: Duration = TranscriberRelay.defaultTimeout
  ) throws {
    let configJSON = try BridgeJSON.encode(config)
    let host = GoEngineHost(relay: EngineEventRelay(sink: sink))
    var creationError: NSError?
    guard let engine = EarshotNewEngine(configJSON, host, &creationError) else {
      host.close()
      throw BridgeError.engineFailed(
        operation: .create,
        message: creationError?.localizedDescription ?? "engine returned no value"
      )
    }
    var adapter: GoTranscriber?
    if let transcriber {
      let goTranscriber = GoTranscriber(
        relay: TranscriberRelay(transcriber, timeout: transcriptionTimeout)
      )
      do {
        // The importer renames registerTranscriber because the argument's
        // type ends in "Transcriber".
        try engine.register(goTranscriber)
      } catch {
        try? engine.close()
        host.close()
        goTranscriber.close()
        throw BridgeError.engineFailed(
          operation: .registerTranscriber,
          message: error.localizedDescription
        )
      }
      adapter = goTranscriber
    }
    self.engine = engine
    self.host = host
    self.transcriber = adapter
  }

  /// Starts a recording session.
  ///
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func start() throws {
    try perform(.start) { try engine.start() }
  }

  /// Pushes interleaved signed 16-bit little-endian PCM.
  ///
  /// - Parameter pcm: The audio bytes.
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func push(pcm: Data) throws {
    try perform(.push) { try engine.pushPCM(pcm) }
  }

  /// Stops the current recording session.
  ///
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func stop() throws {
    try perform(.stop) { try engine.stop() }
  }

  /// Turns uploading on or off.
  ///
  /// - Parameter enabled: Whether the engine uploads chunks.
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func setSharing(_ enabled: Bool) throws {
    try perform(.setSharing) { try engine.setSharing(enabled) }
  }

  /// Searches stored transcripts.
  ///
  /// - Parameters:
  ///   - query: The text to search for.
  ///   - limit: The maximum number of hits.
  /// - Returns: The hits, best match first.
  /// - Throws: ``BridgeError/engineFailed(operation:message:)`` or
  ///   ``BridgeError/invalidJSON(_:)``.
  public func search(query: String, limit: Int) throws -> [SearchHit] {
    // gobind declares the result nonnull, so Swift imports this method with
    // an explicit error pointer instead of as throwing.
    let json = try perform(.search) {
      var searchError: NSError?
      let result = engine.search(query, limit: limit, error: &searchError)
      if let searchError { throw searchError }
      return result
    }
    return try BridgeJSON.decodeSearchHits(from: json)
  }

  /// Reports the start of an audio interruption.
  ///
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func interruptionBegan() throws {
    try perform(.interruptionBegan) { try engine.interruptionBegan() }
  }

  /// Reports the end of an audio interruption.
  ///
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func interruptionEnded() throws {
    try perform(.interruptionEnded) { try engine.interruptionEnded() }
  }

  /// Closes the Go engine and releases the sink and transcriber.
  ///
  /// Go may keep the adapters alive after it closes, so they drop their
  /// references to the app's sink and transcriber here, even when Go
  /// reports an error.
  ///
  /// - Throws: ``BridgeError/engineFailed(operation:message:)``.
  public func close() throws {
    defer {
      host.close()
      transcriber?.close()
    }
    try perform(.close) { try engine.close() }
  }

  private func perform<Value>(
    _ operation: EngineOperation,
    _ body: () throws -> Value
  ) throws(BridgeError) -> Value {
    do {
      return try body()
    } catch {
      throw .engineFailed(operation: operation, message: error.localizedDescription)
    }
  }
}
