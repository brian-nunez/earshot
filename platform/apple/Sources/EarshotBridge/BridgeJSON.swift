internal import Foundation

/// Encodes and decodes the JSON documents that cross the engine boundary.
///
/// Encoding sorts keys, so equal values always produce identical documents.
public enum BridgeJSON {
  /// Encodes a value as a UTF-8 JSON document.
  ///
  /// - Parameter value: The value to encode.
  /// - Returns: The JSON document.
  /// - Throws: ``BridgeError/encodingFailed(_:)`` when the value cannot be encoded.
  public static func encode<Value: Encodable>(_ value: Value) throws(BridgeError) -> String {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    let data: Data
    do {
      data = try encoder.encode(value)
    } catch {
      throw .encodingFailed(String(describing: error))
    }
    guard let json = String(data: data, encoding: .utf8) else {
      throw .encodingFailed("encoder produced invalid UTF-8")
    }
    return json
  }

  /// Decodes a JSON document.
  ///
  /// - Parameters:
  ///   - type: The type to decode.
  ///   - json: The JSON document.
  /// - Returns: The decoded value.
  /// - Throws: ``BridgeError/invalidJSON(_:)`` when the document does not match the type.
  public static func decode<Value: Decodable>(
    _ type: Value.Type,
    from json: String
  ) throws(BridgeError) -> Value {
    do {
      return try JSONDecoder().decode(type, from: Data(json.utf8))
    } catch {
      throw .invalidJSON(String(describing: error))
    }
  }

  /// Decodes the engine's search result array.
  ///
  /// A JSON `null` decodes as an empty array, which is how the engine
  /// encodes an empty result.
  ///
  /// - Parameter json: The JSON document.
  /// - Returns: The hits, in the engine's order.
  /// - Throws: ``BridgeError/invalidJSON(_:)`` when the document is not a hit array.
  public static func decodeSearchHits(from json: String) throws(BridgeError) -> [SearchHit] {
    try decode([SearchHit]?.self, from: json) ?? []
  }
}
