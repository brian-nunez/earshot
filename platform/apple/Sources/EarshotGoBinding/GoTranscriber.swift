internal import Earshot
internal import EarshotBridge
internal import Foundation

/// Adapts a ``TranscriberRelay`` to the generated transcriber protocol.
///
/// Go calls ``transcribeWAV(_:error:)`` on a thread it owns and waits for the
/// result, which matches the relay's blocking contract. The identity
/// methods return the values the relay read at registration. ``close()``
/// releases the app's transcriber through the relay.
final class GoTranscriber: NSObject, EarshotTranscriberProtocol {
  private let relay: TranscriberRelay

  init(relay: TranscriberRelay) {
    self.relay = relay
  }

  func engineID() -> String {
    relay.engineID
  }

  func engineVersion() -> String {
    relay.engineVersion
  }

  // gobind declares the result nonnull, so the protocol takes an explicit
  // error pointer instead of throwing.
  func transcribeWAV(_ path: String?, error errorPointer: NSErrorPointer) -> String {
    do {
      return try relay.transcribeWAV(path: path)
    } catch {
      errorPointer?.pointee = error as NSError
      return ""
    }
  }

  func close() {
    relay.close()
  }
}
