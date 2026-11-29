/// The transcript a ``PlatformTranscriber`` produces for one audio file.
///
/// It encodes to the engine's transcriber result JSON contract:
/// `{"language","model","text","segments":[...]}`. Missing or null
/// `segments` decode as an empty array.
public struct TranscriptionResult: Codable, Equatable, Sendable {
  /// The BCP 47 language tag of the transcript.
  public var language: String

  /// The name of the model that produced the transcript.
  public var model: String

  /// The full transcript text.
  public var text: String

  /// The timed segments of the transcript, in order.
  public var segments: [Segment]

  /// Creates a transcription result.
  ///
  /// - Parameters:
  ///   - language: The BCP 47 language tag.
  ///   - model: The model name.
  ///   - text: The full transcript text.
  ///   - segments: The timed segments, in order.
  public init(language: String, model: String, text: String, segments: [Segment]) {
    self.language = language
    self.model = model
    self.text = text
    self.segments = segments
  }

  /// Decodes a result, defaulting missing or null segments to empty.
  ///
  /// - Parameter decoder: The decoder to read from.
  /// - Throws: `DecodingError` when a required field is missing or invalid.
  public init(from decoder: any Decoder) throws {
    let container = try decoder.container(keyedBy: CodingKeys.self)
    language = try container.decode(String.self, forKey: .language)
    model = try container.decode(String.self, forKey: .model)
    text = try container.decode(String.self, forKey: .text)
    segments = try container.decodeIfPresent([Segment].self, forKey: .segments) ?? []
  }

  private enum CodingKeys: String, CodingKey {
    case language
    case model
    case text
    case segments
  }
}

/// A timed span of a transcript.
///
/// It encodes as `{"start_ms","end_ms","text","confidence"}`.
public struct Segment: Codable, Equatable, Sendable {
  /// The start offset within the audio file, in milliseconds.
  public var startMilliseconds: Int64

  /// The end offset within the audio file, in milliseconds.
  public var endMilliseconds: Int64

  /// The text spoken in the span.
  public var text: String

  /// The recognizer's confidence, from 0 to 1.
  public var confidence: Double

  /// Creates a segment.
  ///
  /// - Parameters:
  ///   - startMilliseconds: The start offset, in milliseconds.
  ///   - endMilliseconds: The end offset, in milliseconds.
  ///   - text: The text spoken in the span.
  ///   - confidence: The recognizer's confidence, from 0 to 1.
  public init(startMilliseconds: Int64, endMilliseconds: Int64, text: String, confidence: Double) {
    self.startMilliseconds = startMilliseconds
    self.endMilliseconds = endMilliseconds
    self.text = text
    self.confidence = confidence
  }

  private enum CodingKeys: String, CodingKey {
    case startMilliseconds = "start_ms"
    case endMilliseconds = "end_ms"
    case text
    case confidence
  }
}
