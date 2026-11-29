public import Foundation

/// The recording engine as the app sees it.
///
/// Every method blocks until the engine finishes the operation, so call them
/// from a background task or a dedicated audio queue, never from the main
/// actor. Implementations are safe to call from any thread. Failures are
/// thrown as ``BridgeError/engineFailed(operation:message:)`` by the Go-backed
/// implementation.
///
/// Call ``close()`` once when the engine is no longer needed. No other method
/// may be called after it.
public protocol RecorderEngine: AnyObject, Sendable {
  /// Starts a recording session.
  ///
  /// - Throws: An error when the session cannot start.
  func start() throws

  /// Pushes captured audio into the current session.
  ///
  /// - Parameter pcm: Interleaved signed 16-bit little-endian PCM at the
  ///   configured sample rate and channel count.
  /// - Throws: An error when no session is running or the audio is rejected.
  func push(pcm: Data) throws

  /// Stops the current recording session and flushes buffered audio.
  ///
  /// - Throws: An error when the session cannot stop cleanly.
  func stop() throws

  /// Turns uploading of chunks on or off.
  ///
  /// - Parameter enabled: Whether the engine uploads chunks.
  /// - Throws: An error when the setting cannot change.
  func setSharing(_ enabled: Bool) throws

  /// Searches stored transcripts.
  ///
  /// - Parameters:
  ///   - query: The text to search for.
  ///   - limit: The maximum number of hits to return.
  /// - Returns: The hits, best match first.
  /// - Throws: An error when the search fails.
  func search(query: String, limit: Int) throws -> [SearchHit]

  /// Reports that the system interrupted audio capture.
  ///
  /// - Throws: An error when the engine cannot pause.
  func interruptionBegan() throws

  /// Reports that the system ended an audio interruption.
  ///
  /// - Throws: An error when the engine cannot resume.
  func interruptionEnded() throws

  /// Releases the engine and its resources.
  ///
  /// - Throws: An error when resources could not be released cleanly.
  func close() throws
}

/// Receives events from a ``RecorderEngine``.
///
/// The engine calls ``receive(_:)`` on a thread it owns. Return quickly and
/// hop to your own executor before doing work. Never call back into the
/// engine synchronously from ``receive(_:)``.
public protocol EngineEventSink: Sendable {
  /// Handles one engine event.
  ///
  /// - Parameter event: The event.
  func receive(_ event: EngineEvent)
}

/// A speech recognizer the platform provides to the engine.
///
/// The engine calls it through ``TranscriberRelay``, which waits for
/// ``transcribe(wavURL:)`` on the engine's thread.
public protocol PlatformTranscriber: Sendable {
  /// A stable identifier for the recognizer, such as `apple-speech`.
  var engineID: String { get }

  /// The recognizer's version, recorded with each transcript.
  var engineVersion: String { get }

  /// Transcribes one WAV file.
  ///
  /// - Parameter wavURL: The file URL of a WAV file the engine wrote.
  /// - Returns: The transcript.
  /// - Throws: An error when recognition fails. Check for cancellation,
  ///   which signals a timeout.
  func transcribe(wavURL: URL) async throws -> TranscriptionResult
}
