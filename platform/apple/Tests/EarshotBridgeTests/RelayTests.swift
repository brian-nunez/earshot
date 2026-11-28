import EarshotBridge
import Foundation
import Testing

@Suite("Engine relays")
struct RelayTests {
  @Test("event relay delivers decoded events to the sink")
  func deliversEvents() {
    let sink = RecordingSink()
    let relay = EngineEventRelay(sink: sink)
    relay.deliver(
      eventJSON: #"{"kind":"chunk_uploaded","chunk_id":"c3","message":"","at_ms":7}"#)
    #expect(sink.events == [EngineEvent(kind: .chunkUploaded, chunkID: "c3", atMilliseconds: 7)])
  }

  @Test(
    "event relay turns bad documents into error events",
    arguments: [
      nil, "", "{", #"{"kind":"unknown","chunk_id":"","message":"","at_ms":1}"#,
      #"{"kind":"chunk_saved","at_ms":1}"#,
    ]
  )
  func badEvents(json: String?) {
    let sink = RecordingSink()
    EngineEventRelay(sink: sink).deliver(eventJSON: json)
    #expect(sink.events.count == 1)
    #expect(sink.events.first?.kind == .error)
    #expect(sink.events.first?.chunkID.isEmpty == true)
    let message = sink.events.first?.message ?? ""
    #expect(
      message == "engine sent an empty event"
        || message.hasPrefix("engine sent an undecodable event: ")
    )
    #expect((sink.events.first?.atMilliseconds ?? 0) > 0)
  }

  @Test("event relay drops events after close")
  func dropsAfterClose() {
    let sink = RecordingSink()
    let relay = EngineEventRelay(sink: sink)
    #expect(relay.isOpen)
    relay.close()
    #expect(!relay.isOpen)
    relay.deliver(eventJSON: #"{"kind":"error","chunk_id":"","message":"late","at_ms":1}"#)
    #expect(sink.events.isEmpty)
  }

  @Test("event relay releases its sink and the sink's owner on close")
  func releasesSink() {
    weak var owner: Owner?
    let relay: EngineEventRelay
    do {
      let strongOwner = Owner()
      owner = strongOwner
      relay = EngineEventRelay(sink: RetainingSink(owner: strongOwner))
    }
    #expect(owner != nil)
    relay.close()
    #expect(owner == nil)
  }

  @Test("transcriber relay releases its transcriber and the owner on close")
  func releasesTranscriber() async {
    weak var owner: Owner?
    let relay: TranscriberRelay
    do {
      let strongOwner = Owner()
      owner = strongOwner
      relay = TranscriberRelay(RetainingTranscriber(owner: strongOwner))
    }
    #expect(owner != nil)
    #expect(relay.isOpen)
    relay.close()
    #expect(!relay.isOpen)
    #expect(owner == nil)
    #expect(relay.engineID == "retaining")
    await #expect(throws: BridgeError.closed) {
      try await onBlockingThread { try relay.transcribeWAV(path: "/tmp/chunk.wav") }
    }
  }

  @Test("transcriber relay reads the identity once, at creation")
  func cachesIdentity() {
    let transcriber = RetainingTranscriber(owner: Owner())
    let relay = TranscriberRelay(transcriber)
    #expect(transcriber.reads == 2)
    for _ in 0..<3 {
      #expect(relay.engineID == "retaining")
      #expect(relay.engineVersion == "2.0.0")
    }
    #expect(transcriber.reads == 2)
  }

  @Test("transcriber relay has a finite default timeout")
  func defaultTimeout() {
    let relay = TranscriberRelay(StubTranscriber(outcome: .success(sampleResult)))
    #expect(TranscriberRelay.defaultTimeout == .seconds(120))
    #expect(relay.timeout == TranscriberRelay.defaultTimeout)
  }

  @Test("transcriber relay times out a stuck transcriber and cancels it")
  func timesOut() async throws {
    let transcriber = HangingTranscriber()
    let relay = TranscriberRelay(transcriber, timeout: .milliseconds(50))
    await #expect(throws: BridgeError.timedOut) {
      try await onBlockingThread { try relay.transcribeWAV(path: "/tmp/chunk.wav") }
    }
    let cancelled = try await onBlockingThread {
      transcriber.cancelled.wait(timeout: .now() + .seconds(10)) == .success
    }
    #expect(cancelled)
  }

  @Test("transcriber relay exposes the transcriber's identity")
  func identity() {
    let relay = TranscriberRelay(StubTranscriber(outcome: .success(sampleResult)))
    #expect(relay.engineID == "stub")
    #expect(relay.engineVersion == "1.0.0")
  }

  @Test("transcriber relay returns the result as contract JSON")
  func transcribes() async throws {
    let relay = TranscriberRelay(StubTranscriber(outcome: .success(sampleResult)))
    let json = try await onBlockingThread { try relay.transcribeWAV(path: "/tmp/chunk.wav") }
    #expect(try BridgeJSON.decode(TranscriptionResult.self, from: json) == sampleResult)
  }

  @Test("transcriber relay rejects a missing path", arguments: [nil, ""])
  func missingPath(path: String?) async {
    let relay = TranscriberRelay(StubTranscriber(outcome: .success(sampleResult)))
    await #expect(throws: BridgeError.missingArgument("path")) {
      try await onBlockingThread { try relay.transcribeWAV(path: path) }
    }
  }

  @Test("transcriber relay propagates transcriber errors")
  func propagates() async {
    let failure = ExpectedFailure(reason: "model unavailable")
    let relay = TranscriberRelay(StubTranscriber(outcome: .failure(failure)), timeout: .seconds(5))
    await #expect(throws: failure) {
      try await onBlockingThread { try relay.transcribeWAV(path: "/tmp/chunk.wav") }
    }
  }

  @Test(
    "bridge errors describe themselves",
    arguments: [
      BridgeError.invalidJSON("x"),
      .encodingFailed("x"),
      .missingArgument("path"),
      .blockingCallOnMainThread,
      .timedOut,
      .closed,
      .engineFailed(operation: .search, message: "index locked"),
    ])
  func errorDescriptions(error: BridgeError) {
    #expect(error.errorDescription?.isEmpty == false)
  }

  @Test("engine operations use the Go method names")
  func operationNames() {
    #expect(
      EngineOperation.allCases.map(\.rawValue) == [
        "create", "register_transcriber", "start", "push", "stop", "set_sharing", "search",
        "interruption_began", "interruption_ended", "close",
      ]
    )
  }
}
