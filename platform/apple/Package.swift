// swift-tools-version: 6.3

import PackageDescription

// Every target compiles in Swift 6 language mode with complete concurrency
// checking, warnings promoted to errors, and explicit import access levels.
let strictSettings: [SwiftSetting] = [
  .enableUpcomingFeature("ExistentialAny"),
  .enableUpcomingFeature("InternalImportsByDefault"),
  .enableUpcomingFeature("MemberImportVisibility"),
  .treatAllWarnings(as: .error),
]

var products: [Product] = [
  .library(name: "EarshotBridge", targets: ["EarshotBridge"])
]

var targets: [Target] = [
  .target(name: "EarshotBridge", swiftSettings: strictSettings),
  .testTarget(
    name: "EarshotBridgeTests",
    dependencies: ["EarshotBridge"],
    swiftSettings: strictSettings
  ),
  .testTarget(name: "ArchitectureTests", swiftSettings: strictSettings),
]

// The gomobile framework exists only for Apple platforms and is built on
// macOS with `make -C platform/apple xcframework`. Linux builds and tests
// EarshotBridge alone.
#if os(macOS)
  products.append(.library(name: "EarshotGoBinding", targets: ["EarshotGoBinding"]))
  targets += [
    .binaryTarget(name: "Earshot", path: "Frameworks/Earshot.xcframework"),
    .target(
      name: "EarshotGoBinding",
      dependencies: ["EarshotBridge", "Earshot"],
      swiftSettings: strictSettings
    ),
    .testTarget(
      name: "EarshotGoBindingTests",
      dependencies: ["EarshotBridge", "EarshotGoBinding"],
      swiftSettings: strictSettings
    ),
  ]
#endif

let package = Package(
  name: "EarshotApple",
  platforms: [.iOS(.v26), .macOS(.v26)],
  products: products,
  targets: targets,
  swiftLanguageModes: [.v6]
)
