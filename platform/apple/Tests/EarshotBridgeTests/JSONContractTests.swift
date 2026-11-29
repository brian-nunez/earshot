import EarshotBridge
import Foundation
import Testing

@Suite("JSON contracts")
struct JSONContractTests {
  private let config = EngineConfig(
    dataDirectory: "/var/mobile/earshot",
    deviceID: "device-1",
    serverURL: "https://example.com/api",
    authToken: "secret-token",
    sampleRate: 16_000,
    channels: 1,
    sharing: true
  )

  @Test("config encodes to contract/wire/config.json")
  func configMatchesFixture() throws {
    let fixture = EngineConfig(
      dataDirectory: "/var/mobile/earshot",
      deviceID: "device-1",
      serverURL: "https://earshot.example.com",
      authToken: "token-123",
      sampleRate: 16_000,
      channels: 1,
      sharing: true
    )
    let json = try BridgeJSON.encode(fixture)
    let expected = try WireFixture.text("config.json")
    #expect(try JSONValue.parse(json) == JSONValue.parse(expected))
    #expect(try BridgeJSON.decode(EngineConfig.self, from: expected) == fixture)
  }

  @Test("config encodes with sorted snake_case keys")
  func configEncoding() throws {
    let json = try BridgeJSON.encode(config)
    #expect(
      json
        == #"{"auth_token":"secret-token","channels":1,"data_dir":"/var/mobile/earshot","#
        + #""device_id":"device-1","sample_rate":16000,"server_url":"https://example.com/api","#
        + #""sharing":true}"#
    )
  }

  @Test("contract/wire/events.json decodes into events")
  func eventsMatchFixture() throws {
    let chunk = "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000"
    let events = try BridgeJSON.decode([EngineEvent].self, from: WireFixture.text("events.json"))
    #expect(
      events == [
        EngineEvent(
          kind: .chunkSaved, chunkID: chunk, message: "", atMilliseconds: 1_700_000_000_000),
        EngineEvent(
          kind: .chunkUploaded, chunkID: chunk, message: "", atMilliseconds: 1_700_000_001_000),
        EngineEvent(
          kind: .chunkDeleted, chunkID: chunk, message: "", atMilliseconds: 1_700_000_002_000),
        EngineEvent(
          kind: .transcriptSaved,
          chunkID: chunk,
          message: "device.apple.speech",
          atMilliseconds: 1_700_000_003_000
        ),
        EngineEvent(
          kind: .error, chunkID: "", message: "upload failed", atMilliseconds: 1_700_000_004_000),
      ]
    )
  }

  @Test("contract/wire/search_hits.json decodes into search hits")
  func searchHitsMatchFixture() throws {
    let hits = try BridgeJSON.decodeSearchHits(from: WireFixture.text("search_hits.json"))
    #expect(
      hits == [
        SearchHit(
          chunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000000",
          startedAtMilliseconds: 1_700_000_000_000,
          startMilliseconds: 0,
          endMilliseconds: 800,
          text: "meet at the cafe"
        ),
        SearchHit(
          chunkID: "01HZX3J8Y2B4C6D8E0F2G4H6J8-00000001",
          startedAtMilliseconds: 1_700_000_030_000,
          startMilliseconds: 1_200,
          endMilliseconds: 2_400,
          text: "at noon"
        ),
      ]
    )
  }

  @Test("transcription result encodes to contract/wire/transcriber_result.json")
  func transcriptionMatchesFixture() throws {
    let result = TranscriptionResult(
      language: "en",
      model: "on-device-1",
      text: "meet at the cafe at noon",
      segments: [
        Segment(
          startMilliseconds: 0, endMilliseconds: 800, text: "meet at the cafe", confidence: 0.9),
        Segment(
          startMilliseconds: 1_200, endMilliseconds: 2_400, text: "at noon", confidence: 0.75),
      ]
    )
    let expected = try WireFixture.text("transcriber_result.json")
    #expect(try JSONValue.parse(BridgeJSON.encode(result)) == JSONValue.parse(expected))
    #expect(try BridgeJSON.decode(TranscriptionResult.self, from: expected) == result)
  }

  @Test("config descriptions redact the auth token")
  func configRedaction() {
    #expect(!config.description.contains("secret-token"))
    #expect(!config.debugDescription.contains("secret-token"))
    #expect(config.description.contains("<redacted>"))
    var anonymous = config
    anonymous.authToken = ""
    #expect(!anonymous.description.contains("<redacted>"))
  }

  @Test("every event kind decodes from its wire name", arguments: EngineEvent.Kind.allCases)
  func eventKinds(kind: EngineEvent.Kind) throws {
    let json = #"{"kind":"\#(kind.rawValue)","chunk_id":"c1","message":"m","at_ms":1700000000123}"#
    let event = try BridgeJSON.decode(EngineEvent.self, from: json)
    #expect(event.kind == kind)
    #expect(event.chunkID == "c1")
    #expect(event.message == "m")
    #expect(event.atMilliseconds == 1_700_000_000_123)
    #expect(event.date == Date(timeIntervalSince1970: 1_700_000_000.123))
  }

  @Test("event wire names match the Go contract")
  func eventWireNames() {
    #expect(
      EngineEvent.Kind.allCases.map(\.rawValue) == [
        "chunk_saved", "chunk_uploaded", "chunk_deleted", "transcript_saved", "error",
      ]
    )
  }

  @Test("event round-trips through JSON")
  func eventRoundTrip() throws {
    let event = EngineEvent(kind: .chunkSaved, chunkID: "c9", message: "", atMilliseconds: 42)
    let json = try BridgeJSON.encode(event)
    #expect(json == #"{"at_ms":42,"chunk_id":"c9","kind":"chunk_saved","message":""}"#)
    #expect(try BridgeJSON.decode(EngineEvent.self, from: json) == event)
  }

  @Test(
    "malformed events are rejected",
    arguments: [
      #"{"kind":"chunk_exploded","chunk_id":"","message":"","at_ms":1}"#,
      #"{"kind":"chunk_saved","chunk_id":"","message":""}"#,
      #"{"kind":"chunk_saved","message":"","at_ms":1}"#,
      #"{"kind":"chunk_saved","chunk_id":"","at_ms":1}"#,
      #"{"chunk_id":"","message":"","at_ms":1}"#,
      #"{"kind":"chunk_saved","chunk_id":null,"message":"","at_ms":1}"#,
      #"{"kind":"chunk_saved","chunk_id":"","message":"","at_ms":"soon"}"#,
      #"{"kind":"chunk_saved","chunk_id":"","message":"","at_ms":1.5}"#,
      "not json",
    ]
  )
  func malformedEvents(json: String) {
    #expect {
      try BridgeJSON.decode(EngineEvent.self, from: json)
    } throws: { error in
      guard case BridgeError.invalidJSON = error else {
        return false
      }
      return true
    }
  }

  @Test("transcription result encodes to the transcriber contract")
  func transcriptionEncoding() throws {
    let json = try BridgeJSON.encode(sampleResult)
    #expect(
      json
        == #"{"language":"en-US","model":"on-device","segments":["#
        + #"{"confidence":0.9,"end_ms":400,"start_ms":0,"text":"hello"},"#
        + #"{"confidence":0.75,"end_ms":900,"start_ms":400,"text":"world"}],"#
        + #""text":"hello world"}"#
    )
    #expect(try BridgeJSON.decode(TranscriptionResult.self, from: json) == sampleResult)
  }

  @Test(
    "missing or null segments decode as empty",
    arguments: [
      #"{"language":"en","model":"m","text":"t"}"#,
      #"{"language":"en","model":"m","text":"t","segments":null}"#,
    ]
  )
  func emptySegments(json: String) throws {
    let result = try BridgeJSON.decode(TranscriptionResult.self, from: json)
    #expect(result == TranscriptionResult(language: "en", model: "m", text: "t", segments: []))
  }

  @Test("search hits decode from the search contract")
  func searchHits() throws {
    let json =
      #"[{"chunk_id":"c1","started_at_ms":1000,"start_ms":10,"end_ms":20,"text":"hi"},"#
      + #"{"chunk_id":"c2","started_at_ms":2000,"start_ms":30,"end_ms":40,"text":"yo"}]"#
    let hits = try BridgeJSON.decodeSearchHits(from: json)
    #expect(
      hits == [
        SearchHit(
          chunkID: "c1",
          startedAtMilliseconds: 1_000,
          startMilliseconds: 10,
          endMilliseconds: 20,
          text: "hi"
        ),
        SearchHit(
          chunkID: "c2",
          startedAtMilliseconds: 2_000,
          startMilliseconds: 30,
          endMilliseconds: 40,
          text: "yo"
        ),
      ]
    )
    #expect(try BridgeJSON.decode([SearchHit].self, from: BridgeJSON.encode(hits)) == hits)
  }

  @Test("empty search results decode as empty", arguments: ["null", "[]"])
  func emptySearch(json: String) throws {
    #expect(try BridgeJSON.decodeSearchHits(from: json).isEmpty)
  }

  @Test("a non-array search result is rejected")
  func invalidSearch() {
    #expect {
      try BridgeJSON.decodeSearchHits(from: #"{"chunk_id":"c1"}"#)
    } throws: { error in
      guard case BridgeError.invalidJSON = error else {
        return false
      }
      return true
    }
  }

  @Test("unencodable values report encodingFailed")
  func encodingFailure() {
    #expect {
      try BridgeJSON.encode(Double.nan)
    } throws: { error in
      guard case BridgeError.encodingFailed = error else {
        return false
      }
      return true
    }
  }
}
