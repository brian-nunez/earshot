/// One transcript match returned by ``RecorderEngine/search(query:limit:)``.
///
/// It decodes from `{"chunk_id","started_at_ms","start_ms","end_ms","text"}`.
public struct SearchHit: Codable, Equatable, Sendable {
  /// The chunk that contains the match.
  public var chunkID: String

  /// When the chunk started recording, in milliseconds since the Unix epoch.
  public var startedAtMilliseconds: Int64

  /// The start offset of the match within the chunk, in milliseconds.
  public var startMilliseconds: Int64

  /// The end offset of the match within the chunk, in milliseconds.
  public var endMilliseconds: Int64

  /// The matching transcript text.
  public var text: String

  /// Creates a search hit.
  ///
  /// - Parameters:
  ///   - chunkID: The chunk that contains the match.
  ///   - startedAtMilliseconds: When the chunk started, in Unix milliseconds.
  ///   - startMilliseconds: The start offset of the match, in milliseconds.
  ///   - endMilliseconds: The end offset of the match, in milliseconds.
  ///   - text: The matching transcript text.
  public init(
    chunkID: String,
    startedAtMilliseconds: Int64,
    startMilliseconds: Int64,
    endMilliseconds: Int64,
    text: String
  ) {
    self.chunkID = chunkID
    self.startedAtMilliseconds = startedAtMilliseconds
    self.startMilliseconds = startMilliseconds
    self.endMilliseconds = endMilliseconds
    self.text = text
  }

  private enum CodingKeys: String, CodingKey {
    case chunkID = "chunk_id"
    case startedAtMilliseconds = "started_at_ms"
    case startMilliseconds = "start_ms"
    case endMilliseconds = "end_ms"
    case text
  }
}
