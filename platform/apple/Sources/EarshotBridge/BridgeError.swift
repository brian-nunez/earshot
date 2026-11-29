public import Foundation

/// The errors the bridge reports.
///
/// Match cases with `catch BridgeError.timedOut` or a `switch` over the value.
/// Engine failures carry the operation that failed and the engine's message.
public enum BridgeError: Error, Equatable, Sendable {
  /// A JSON document did not match its contract. The value describes why.
  case invalidJSON(String)

  /// A value could not be encoded as JSON. The value describes why.
  case encodingFailed(String)

  /// A required argument from the engine was missing or empty. The value
  /// names the argument.
  case missingArgument(String)

  /// A blocking call was made on the main thread, where waiting could
  /// deadlock work isolated to the main actor.
  case blockingCallOnMainThread

  /// A blocking transcription did not finish before its timeout.
  case timedOut

  /// The engine was closed, so the call has nothing to serve it.
  case closed

  /// The engine reported a failure for an operation.
  case engineFailed(operation: EngineOperation, message: String)
}

extension BridgeError: LocalizedError {
  /// A readable description of the error.
  public var errorDescription: String? {
    switch self {
    case .invalidJSON(let reason):
      return "invalid JSON: \(reason)"
    case .encodingFailed(let reason):
      return "JSON encoding failed: \(reason)"
    case .missingArgument(let name):
      return "missing argument: \(name)"
    case .blockingCallOnMainThread:
      return "blocking call on the main thread"
    case .timedOut:
      return "transcription timed out"
    case .closed:
      return "engine closed"
    case .engineFailed(let operation, let message):
      return "engine \(operation.rawValue) failed: \(message)"
    }
  }
}

/// The engine operations that can fail with ``BridgeError/engineFailed(operation:message:)``.
public enum EngineOperation: String, CaseIterable, Sendable {
  /// Creating the engine from its configuration.
  case create

  /// Registering a platform transcriber.
  case registerTranscriber = "register_transcriber"

  /// Starting a recording session.
  case start

  /// Pushing PCM audio.
  case push

  /// Stopping a recording session.
  case stop

  /// Turning sharing on or off.
  case setSharing = "set_sharing"

  /// Searching transcripts.
  case search

  /// Reporting the start of an audio interruption.
  case interruptionBegan = "interruption_began"

  /// Reporting the end of an audio interruption.
  case interruptionEnded = "interruption_ended"

  /// Closing the engine.
  case close
}
