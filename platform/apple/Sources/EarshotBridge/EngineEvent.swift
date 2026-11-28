public import Foundation

/// An event the engine reports while it records, uploads, and transcribes.
///
/// It decodes from the engine's event JSON contract:
/// `{"kind","chunk_id","message","at_ms"}`. Every field is required, and an
/// unknown `kind` fails to decode. The engine sends an empty string for a
/// `chunk_id` or `message` it does not have.
public struct EngineEvent: Codable, Equatable, Sendable {
  /// The kinds of engine event.
  public enum Kind: String, Codable, CaseIterable, Sendable {
    /// The engine wrote an audio chunk to disk.
    case chunkSaved = "chunk_saved"

    /// The engine uploaded an audio chunk.
    case chunkUploaded = "chunk_uploaded"

    /// The engine deleted an audio chunk.
    case chunkDeleted = "chunk_deleted"

    /// The engine stored a transcript for a chunk.
    case transcriptSaved = "transcript_saved"

    /// The engine hit an error. ``EngineEvent/message`` describes it.
    case error
  }

  private static let millisecondsPerSecond = 1_000.0

  /// What happened.
  public var kind: Kind

  /// The chunk the event is about.
  ///
  /// It is empty when the event concerns no chunk.
  public var chunkID: String

  /// A human-readable detail.
  ///
  /// It is empty when the event has none.
  public var message: String

  /// When the event happened, in milliseconds since the Unix epoch.
  public var atMilliseconds: Int64

  /// When the event happened.
  public var date: Date {
    Date(timeIntervalSince1970: Double(atMilliseconds) / Self.millisecondsPerSecond)
  }

  /// Creates an event.
  ///
  /// - Parameters:
  ///   - kind: What happened.
  ///   - chunkID: The chunk the event is about.
  ///   - message: A human-readable detail.
  ///   - atMilliseconds: When it happened, in milliseconds since the Unix epoch.
  public init(kind: Kind, chunkID: String = "", message: String = "", atMilliseconds: Int64) {
    self.kind = kind
    self.chunkID = chunkID
    self.message = message
    self.atMilliseconds = atMilliseconds
  }

  private enum CodingKeys: String, CodingKey {
    case kind
    case chunkID = "chunk_id"
    case message
    case atMilliseconds = "at_ms"
  }
}
