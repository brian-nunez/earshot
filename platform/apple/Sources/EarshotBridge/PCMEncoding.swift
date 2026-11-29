public import Foundation

/// Builds the PCM byte layout ``RecorderEngine/push(pcm:)`` expects.
public enum PCMEncoding {
  private static let bitsPerByte = 8

  /// Encodes interleaved 16-bit samples as signed little-endian bytes.
  ///
  /// - Parameter samples: Interleaved samples, one per channel per frame.
  /// - Returns: Two bytes per sample, low byte first.
  public static func interleavedLittleEndian(_ samples: [Int16]) -> Data {
    var bytes: [UInt8] = []
    bytes.reserveCapacity(samples.count * MemoryLayout<Int16>.size)
    for sample in samples {
      let bits = UInt16(bitPattern: sample)
      bytes.append(UInt8(truncatingIfNeeded: bits))
      bytes.append(UInt8(truncatingIfNeeded: bits >> bitsPerByte))
    }
    return Data(bytes)
  }
}
