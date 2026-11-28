internal import Earshot
internal import EarshotBridge
internal import Foundation

/// Adapts an ``EngineEventRelay`` to the generated host protocol.
///
/// Go calls ``onEvent(_:)`` on a thread it owns. Go may retain this object
/// after the engine closes, so ``close()`` releases the app's sink through
/// the relay.
final class GoEngineHost: NSObject, EarshotHostProtocol {
  private let relay: EngineEventRelay

  init(relay: EngineEventRelay) {
    self.relay = relay
  }

  func onEvent(_ eventJSON: String?) {
    relay.deliver(eventJSON: eventJSON)
  }

  func close() {
    relay.close()
  }
}
