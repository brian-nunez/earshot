import EarshotBridge
import Foundation
import Synchronization
import Testing

/// An in-memory engine that enforces the session lifecycle.
final class FakeRecorderEngine: RecorderEngine {
  struct State {
    var running = false
    var interrupted = false
    var closed = false
    var sharing = false
    var pushed = Data()
  }

  enum Failure: Error, Equatable {
    case notRunning
    case alreadyRunning
    case closed
  }

  let hits: [SearchHit]
  private let state = Mutex(State())

  init(hits: [SearchHit] = []) {
    self.hits = hits
  }

  var snapshot: State {
    state.withLock { $0 }
  }

  func start() throws {
    try mutate { state in
      guard !state.running else {
        throw Failure.alreadyRunning
      }
      state.running = true
    }
  }

  func push(pcm: Data) throws {
    try mutate { state in
      guard state.running else {
        throw Failure.notRunning
      }
      if !state.interrupted {
        state.pushed.append(pcm)
      }
    }
  }

  func stop() throws {
    try mutate { state in
      guard state.running else {
        throw Failure.notRunning
      }
      state.running = false
    }
  }

  func setSharing(_ enabled: Bool) throws {
    try mutate { $0.sharing = enabled }
  }

  func search(query: String, limit: Int) throws -> [SearchHit] {
    try mutate { _ in }
    return Array(hits.filter { $0.text.contains(query) }.prefix(limit))
  }

  func interruptionBegan() throws {
    try mutate { $0.interrupted = true }
  }

  func interruptionEnded() throws {
    try mutate { $0.interrupted = false }
  }

  func close() throws {
    try mutate { $0.closed = true }
  }

  private func mutate(_ body: (inout State) throws -> Void) throws {
    try state.withLock { state in
      guard !state.closed else {
        throw Failure.closed
      }
      try body(&state)
    }
  }
}

@Suite("RecorderEngine through the app-facing protocol")
struct RecorderEngineTests {
  @Test("PCM encodes as interleaved signed 16-bit little-endian")
  func pcmEncoding() {
    let data = PCMEncoding.interleavedLittleEndian([0, 1, -1, 0x1234, Int16.min, Int16.max])
    #expect(
      Array(data) == [0x00, 0x00, 0x01, 0x00, 0xFF, 0xFF, 0x34, 0x12, 0x00, 0x80, 0xFF, 0x7F]
    )
    #expect(PCMEncoding.interleavedLittleEndian([]).isEmpty)
  }

  @Test("a session records audio and drops it while interrupted")
  func session() throws {
    let fake = FakeRecorderEngine()
    let engine: any RecorderEngine = fake
    try engine.setSharing(true)
    try engine.start()
    try engine.push(pcm: PCMEncoding.interleavedLittleEndian([1, 2]))
    try engine.interruptionBegan()
    try engine.push(pcm: PCMEncoding.interleavedLittleEndian([3]))
    try engine.interruptionEnded()
    try engine.push(pcm: PCMEncoding.interleavedLittleEndian([4]))
    try engine.stop()
    #expect(fake.snapshot.pushed == PCMEncoding.interleavedLittleEndian([1, 2, 4]))
    #expect(fake.snapshot.sharing)
    #expect(!fake.snapshot.running)
  }

  @Test("lifecycle misuse throws")
  func misuse() throws {
    let engine: any RecorderEngine = FakeRecorderEngine()
    #expect(throws: FakeRecorderEngine.Failure.notRunning) { try engine.push(pcm: Data([0, 0])) }
    #expect(throws: FakeRecorderEngine.Failure.notRunning) { try engine.stop() }
    try engine.start()
    #expect(throws: FakeRecorderEngine.Failure.alreadyRunning) { try engine.start() }
    try engine.close()
    #expect(throws: FakeRecorderEngine.Failure.closed) { try engine.search(query: "", limit: 1) }
  }

  @Test("search filters and limits hits")
  func search() throws {
    let hits = (1...3).map {
      SearchHit(
        chunkID: "c\($0)",
        startedAtMilliseconds: 0,
        startMilliseconds: 0,
        endMilliseconds: 1,
        text: "meeting \($0)"
      )
    }
    let engine: any RecorderEngine = FakeRecorderEngine(hits: hits)
    #expect(try engine.search(query: "meeting", limit: 2).map(\.chunkID) == ["c1", "c2"])
    #expect(try engine.search(query: "lunch", limit: 5).isEmpty)
  }

  @Test("an engine is usable across tasks")
  func concurrentPushes() async throws {
    let fake = FakeRecorderEngine()
    try fake.start()
    await withTaskGroup(of: Void.self) { group in
      for sample in 0..<100 {
        group.addTask {
          try? fake.push(pcm: PCMEncoding.interleavedLittleEndian([Int16(sample)]))
        }
      }
    }
    #expect(fake.snapshot.pushed.count == 200)
  }
}
