/// The configuration the engine starts with.
///
/// It encodes to the engine's config JSON contract:
/// `{"data_dir","device_id","server_url","auth_token","sample_rate","channels","sharing"}`.
/// Its descriptions redact ``authToken``.
public struct EngineConfig: Codable, Equatable, Sendable {
  /// The directory where the engine stores chunks and its index.
  public var dataDirectory: String

  /// The stable identifier of this device.
  public var deviceID: String

  /// The base URL of the upload server.
  ///
  /// It is empty when the device never shares.
  public var serverURL: String

  /// The bearer token for the upload server.
  ///
  /// Treat it as a secret.
  public var authToken: String

  /// The PCM sample rate in hertz.
  public var sampleRate: Int

  /// The number of interleaved PCM channels.
  public var channels: Int

  /// Whether the engine uploads chunks to the server.
  public var sharing: Bool

  /// Creates a configuration.
  ///
  /// - Parameters:
  ///   - dataDirectory: The directory where the engine stores its data.
  ///   - deviceID: The stable identifier of this device.
  ///   - serverURL: The base URL of the upload server.
  ///   - authToken: The bearer token for the upload server.
  ///   - sampleRate: The PCM sample rate in hertz.
  ///   - channels: The number of interleaved PCM channels.
  ///   - sharing: Whether the engine uploads chunks.
  public init(
    dataDirectory: String,
    deviceID: String,
    serverURL: String,
    authToken: String,
    sampleRate: Int,
    channels: Int,
    sharing: Bool
  ) {
    self.dataDirectory = dataDirectory
    self.deviceID = deviceID
    self.serverURL = serverURL
    self.authToken = authToken
    self.sampleRate = sampleRate
    self.channels = channels
    self.sharing = sharing
  }

  private enum CodingKeys: String, CodingKey {
    case dataDirectory = "data_dir"
    case deviceID = "device_id"
    case serverURL = "server_url"
    case authToken = "auth_token"
    case sampleRate = "sample_rate"
    case channels
    case sharing
  }
}

extension EngineConfig: CustomStringConvertible, CustomDebugStringConvertible {
  /// A description with the auth token redacted.
  public var description: String {
    let token = authToken.isEmpty ? "" : "<redacted>"
    return "EngineConfig(dataDirectory: \(dataDirectory), deviceID: \(deviceID), "
      + "serverURL: \(serverURL), authToken: \(token), sampleRate: \(sampleRate), "
      + "channels: \(channels), sharing: \(sharing))"
  }

  /// A debug description with the auth token redacted.
  public var debugDescription: String { description }
}
