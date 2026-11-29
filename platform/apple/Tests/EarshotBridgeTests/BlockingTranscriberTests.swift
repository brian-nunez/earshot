import EarshotBridge
import Foundation
import Testing

@Suite("Blocking transcriber adapter")
struct BlockingTranscriberTests {
  private let wavURL = URL(fileURLWithPath: "/tmp/chunk.wav")

  @Test("returns the async result to a blocking thread")
  func success() async throws {
    let adapter = BlockingTranscriber(StubTranscriber(outcome: .success(sampleResult)))
    let url = wavURL
    let result = try await onBlockingThread { try adapter.transcribe(wavURL: url) }
    #expect(result == sampleResult)
  }

  @Test("rethrows the transcriber's error")
  func failure() async {
    let failure = ExpectedFailure(reason: "no speech")
    let adapter = BlockingTranscriber(StubTranscriber(outcome: .failure(failure)))
    let url = wavURL
    await #expect(throws: failure) {
      try await onBlockingThread { try adapter.transcribe(wavURL: url) }
    }
  }

  @Test("serves a transcriber isolated to the main actor without deadlock")
  func mainActorTranscriber() async throws {
    let adapter = BlockingTranscriber(MainActorTranscriber(result: sampleResult))
    let url = wavURL
    let result = try await onBlockingThread { try adapter.transcribe(wavURL: url) }
    #expect(result == sampleResult)
  }

  @Test("times out and cancels the async work")
  func timeout() async throws {
    let transcriber = HangingTranscriber()
    let adapter = BlockingTranscriber(transcriber, timeout: .milliseconds(50))
    let url = wavURL
    await #expect(throws: BridgeError.timedOut) {
      try await onBlockingThread { try adapter.transcribe(wavURL: url) }
    }
    let cancelled = try await onBlockingThread {
      transcriber.cancelled.wait(timeout: .now() + .seconds(10)) == .success
    }
    #expect(cancelled)
  }

  @Test("finishes within a generous timeout")
  func withinTimeout() async throws {
    let adapter = BlockingTranscriber(
      StubTranscriber(outcome: .success(sampleResult)),
      timeout: .seconds(30)
    )
    let url = wavURL
    let result = try await onBlockingThread { try adapter.transcribe(wavURL: url) }
    #expect(result == sampleResult)
    #expect(adapter.timeout == .seconds(30))
  }

  // Swift Testing on Linux runs main actor work off the process main thread,
  // so only Apple platforms can reach the main-thread guard from a test.
  #if canImport(Darwin)
    @Test("refuses to block the main thread")
    @MainActor
    func mainThread() {
      let adapter = BlockingTranscriber(StubTranscriber(outcome: .success(sampleResult)))
      #expect(throws: BridgeError.blockingCallOnMainThread) {
        try adapter.transcribe(wavURL: wavURL)
      }
    }
  #endif
}
