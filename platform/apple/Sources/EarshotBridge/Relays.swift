internal import Foundation
internal import Synchronization

/// Turns the engine's event JSON into ``EngineEvent`` values for a sink.
///
/// The Go binding forwards every event string here. A document that does not
/// match the event contract reaches the sink as an ``EngineEvent/Kind/error``
/// event, so no event is dropped silently.
///
/// The relay holds the sink until ``close()``. Go may keep the relay alive
/// after the engine closes, so closing it releases the sink and everything
/// the sink retains. Events that arrive after ``close()`` are dropped.
public final class EngineEventRelay: Sendable {
  private static let millisecondsPerSecond = 1_000.0

  private let target: Mutex<(any EngineEventSink)?>

  /// Creates a relay.
  ///
  /// - Parameter sink: The sink that receives decoded events.
  public init(sink: any EngineEventSink) {
    target = Mutex(sink)
  }

  /// Whether the relay still holds its sink.
  public var isOpen: Bool {
    target.withLock { $0 != nil }
  }

  /// Decodes one event document and delivers it to the sink.
  ///
  /// It does nothing after ``close()``.
  ///
  /// - Parameter eventJSON: The event document from the engine.
  public func deliver(eventJSON: String?) {
    guard let sink = target.withLock({ $0 }) else {
      return
    }
    sink.receive(Self.event(from: eventJSON))
  }

  /// Releases the sink.
  ///
  /// Events that arrive later are dropped.
  public func close() {
    target.withLock { $0 = nil }
  }

  /// Decodes one event document.
  ///
  /// - Parameter eventJSON: The event document from the engine.
  /// - Returns: The decoded event, or an error event that describes why the
  ///   document could not be decoded.
  public static func event(from eventJSON: String?) -> EngineEvent {
    guard let eventJSON, !eventJSON.isEmpty else {
      return failure("engine sent an empty event")
    }
    do {
      return try BridgeJSON.decode(EngineEvent.self, from: eventJSON)
    } catch {
      return failure("engine sent an undecodable event: \(error.localizedDescription)")
    }
  }

  private static func failure(_ message: String) -> EngineEvent {
    let now = Date().timeIntervalSince1970 * millisecondsPerSecond
    return EngineEvent(kind: .error, message: message, atMilliseconds: Int64(now))
  }
}

/// Serves the engine's transcriber callback from a ``PlatformTranscriber``.
///
/// The Go binding forwards the engine's string-based calls here. The relay
/// blocks through ``BlockingTranscriber`` and inherits its threading contract.
/// Every call has a finite timeout, so a stuck transcriber cannot hold the
/// engine open forever.
///
/// The relay reads the transcriber's identity once, when it is created. It
/// holds the transcriber until ``close()``, which releases it. Calls after
/// ``close()`` throw ``BridgeError/closed``.
public final class TranscriberRelay: Sendable {
  /// The timeout a relay uses when none is given: 120 seconds.
  public static let defaultTimeout: Duration = .seconds(120)

  /// The transcriber's identifier, read when the relay was created.
  public let engineID: String

  /// The transcriber's version, read when the relay was created.
  public let engineVersion: String

  /// How long one transcription may take before it is cancelled.
  public let timeout: Duration

  private let blocking: Mutex<BlockingTranscriber?>

  /// Creates a relay.
  ///
  /// - Parameters:
  ///   - transcriber: The platform transcriber to serve.
  ///   - timeout: How long one transcription may take.
  public init(
    _ transcriber: any PlatformTranscriber,
    timeout: Duration = TranscriberRelay.defaultTimeout
  ) {
    engineID = transcriber.engineID
    engineVersion = transcriber.engineVersion
    self.timeout = timeout
    blocking = Mutex(BlockingTranscriber(transcriber, timeout: timeout))
  }

  /// Whether the relay still holds its transcriber.
  public var isOpen: Bool {
    blocking.withLock { $0 != nil }
  }

  /// Transcribes the WAV file at a path and encodes the result.
  ///
  /// - Parameter path: The file system path of the WAV file.
  /// - Returns: The transcriber result JSON document.
  /// - Throws: ``BridgeError/missingArgument(_:)`` for a missing path,
  ///   ``BridgeError/closed`` after ``close()``, any error
  ///   ``BlockingTranscriber/transcribe(wavURL:)`` throws, or
  ///   ``BridgeError/encodingFailed(_:)``.
  public func transcribeWAV(path: String?) throws -> String {
    guard let path, !path.isEmpty else {
      throw BridgeError.missingArgument("path")
    }
    guard let blocking = blocking.withLock({ $0 }) else {
      throw BridgeError.closed
    }
    let result = try blocking.transcribe(wavURL: URL(fileURLWithPath: path))
    return try BridgeJSON.encode(result)
  }

  /// Releases the transcriber.
  ///
  /// Later calls throw ``BridgeError/closed``.
  public func close() {
    blocking.withLock { $0 = nil }
  }
}
