import Testing

/// The import rules that keep gomobile-generated types out of app code.
///
/// Only Sources/EarshotGoBinding may import the generated `Earshot` module,
/// and only with an internal or narrower access level, so the generated
/// module can be swapped without touching any other target.
@Suite("Import boundaries")
struct ImportBoundaryTests {
  private static let generatedModule = "Earshot"
  private static let bindingTarget = "Sources/EarshotGoBinding"

  /// Modules each target may import.
  ///
  /// A target missing here fails the suite.
  private static let allowedImports: [String: Set<String>] = [
    "Sources/EarshotBridge": ["Foundation", "Dispatch", "Synchronization"],
    "Sources/EarshotGoBinding": ["EarshotBridge", "Earshot", "Foundation"],
    "Tests/EarshotBridgeTests": [
      "EarshotBridge", "Foundation", "Dispatch", "Synchronization", "Testing",
    ],
    "Tests/EarshotGoBindingTests": ["EarshotBridge", "EarshotGoBinding", "Foundation", "Testing"],
    "Tests/ArchitectureTests": ["Foundation", "Testing"],
    "Package.swift": ["PackageDescription"],
  ]

  @Test("the scan sees every target")
  func scanCoversTargets() throws {
    let targets = Set(try PackageSources.all().map(\.target))
    #expect(targets.contains("Sources/EarshotBridge"))
    #expect(targets.contains(Self.bindingTarget))
    #expect(targets.contains("Tests/ArchitectureTests"))
  }

  @Test("only EarshotGoBinding imports the generated module")
  func generatedModuleIsConfined() throws {
    var violations: [String] = []
    for file in try PackageSources.all() where file.target != Self.bindingTarget {
      for declaration in try PackageSources.imports(in: file)
      where declaration.module == Self.generatedModule {
        violations.append("\(file.relativePath):\(declaration.line) imports Earshot")
      }
    }
    #expect(violations.isEmpty, "\(violations.joined(separator: "\n"))")
  }

  @Test("EarshotGoBinding imports the generated module internally")
  func generatedModuleIsNotReexported() throws {
    var violations: [String] = []
    var found = false
    for file in try PackageSources.files(in: Self.bindingTarget) {
      for declaration in try PackageSources.imports(in: file)
      where declaration.module == Self.generatedModule {
        found = true
        let level = declaration.accessLevel ?? "default"
        if !["internal", "fileprivate", "private"].contains(level) {
          violations.append("\(file.relativePath):\(declaration.line) uses \(level) import")
        }
      }
    }
    #expect(found, "EarshotGoBinding no longer imports Earshot")
    #expect(violations.isEmpty, "\(violations.joined(separator: "\n"))")
  }

  @Test("every target imports only allowlisted modules")
  func importsAreAllowlisted() throws {
    var violations: [String] = []
    for file in try PackageSources.all() {
      guard let allowed = Self.allowedImports[file.target] else {
        violations.append("\(file.relativePath): target \(file.target) has no import allowlist")
        continue
      }
      for declaration in try PackageSources.imports(in: file)
      where !allowed.contains(declaration.module) {
        violations.append(
          "\(file.relativePath):\(declaration.line) imports \(declaration.module)"
        )
      }
    }
    #expect(violations.isEmpty, "\(violations.joined(separator: "\n"))")
  }
}
