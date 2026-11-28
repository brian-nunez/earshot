internal import Dispatch
public import Foundation
internal import Synchronization

/// Calls an async ``PlatformTranscriber`` from synchronous code that may block.
///
/// The engine invokes transcription from a Go callback that must return a
/// value, so it cannot await. ``transcribe(wavURL:)`` starts the async work in
/// a detached task and blocks the calling thread until the work finishes or
/// the timeout passes.
///
/// Threading contract:
/// - Call it only from a thread that may block, such as a thread the Go
///   runtime owns. The async work runs on the global concurrent executor, so
///   blocking the caller cannot starve it.
/// - Calling it on the main thread throws
///   ``BridgeError/blockingCallOnMainThread``, because a transcriber that
///   needs the main actor would otherwise deadlock.
/// - Never call it from a Swift concurrency task. Blocking a cooperative
///   thread can starve the executor the transcriber runs on.
public struct BlockingTranscriber: Sendable {
  /// The wrapped transcriber.
  public let transcriber: any PlatformTranscriber

  /// How long to wait before cancelling the work.
  ///
  /// `nil` waits indefinitely.
  public let timeout: Duration?

  /// Creates a blocking adapter.
  ///
  /// - Parameters:
  ///   - transcriber: The async transcriber to wrap.
  ///   - timeout: How long to wait before cancelling. `nil` waits indefinitely.
  public init(_ transcriber: any PlatformTranscriber, timeout: Duration? = nil) {
    self.transcriber = transcriber
    self.timeout = timeout
  }

  /// Transcribes a WAV file and blocks until the result is ready.
  ///
  /// - Parameter wavURL: The file URL of the WAV file.
  /// - Returns: The transcript.
  /// - Throws: ``BridgeError/blockingCallOnMainThread`` on the main thread,
  ///   ``BridgeError/timedOut`` when the timeout passes first, or the error the
  ///   transcriber throws.
  public func transcribe(wavURL: URL) throws -> TranscriptionResult {
    guard !Thread.isMainThread else {
      throw BridgeError.blockingCallOnMainThread
    }
    let completion = Completion()
    let transcriber = self.transcriber
    let task = Task.detached {
      let outcome: Result<TranscriptionResult, any Error>
      do {
        outcome = .success(try await transcriber.transcribe(wavURL: wavURL))
      } catch {
        outcome = .failure(error)
      }
      completion.finish(outcome)
    }
    guard let outcome = completion.wait(until: deadline()) else {
      task.cancel()
      throw BridgeError.timedOut
    }
    return try outcome.get()
  }

  /// Waits longer than this, about 31 years, are treated as indefinite.
  private static let longestFiniteWait: Double = 1e18

  private func deadline() -> DispatchTime {
    guard let timeout else {
      return .distantFuture
    }
    let nanoseconds = timeout / .nanoseconds(1)
    guard nanoseconds < Self.longestFiniteWait else {
      return .distantFuture
    }
    return .now() + .nanoseconds(Int(max(0, nanoseconds)))
  }
}

/// Hands one result from the detached task to the blocked caller.
private final class Completion: Sendable {
  private let outcome = Mutex<Result<TranscriptionResult, any Error>?>(nil)
  private let signal = DispatchSemaphore(value: 0)

  func finish(_ result: Result<TranscriptionResult, any Error>) {
    outcome.withLock { $0 = result }
    signal.signal()
  }

  func wait(until deadline: DispatchTime) -> Result<TranscriptionResult, any Error>? {
    guard signal.wait(timeout: deadline) == .success else {
      return nil
    }
    return outcome.withLock { $0 }
  }
}
