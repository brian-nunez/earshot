import Testing

/// Rules that keep checks honest and library code free of crash and log paths.
///
/// The package takes its formatter and linter settings from the repository
/// root only, so a nested configuration file fails the suite.
///
/// Marker strings are split so this file never matches its own scan.
@Suite("Source hygiene")
struct SourceHygieneTests {
  /// Text that bypasses a linter, formatter, or test anywhere in the package.
  private static let bypassMarkers = [
    "swiftlint" + ":disable",
    "swift-format" + "-ignore",
    "XCT" + "Skip",
    ".disabled" + "(",
    ".enabled" + "(if",
    "withKnown" + "Issue",
  ]

  /// Calls and operators library code must not use.
  ///
  /// Looking classes up by name would reach generated types without an import the boundary
  /// tests can see.
  private static let forbiddenInSources = [
    #"\bprint\("#,
    #"\bdebugPrint\("#,
    #"\bdump\("#,
    #"\bNSLog\("#,
    #"\bfatalError\("#,
    #"\bpreconditionFailure\("#,
    #"\btry!"#,
    #"\bas!"#,
    #"\bNSClassFromString\("#,
  ]

  /// Concurrency escape hatches the pure-Swift bridge must not use.
  private static let forbiddenInBridge = [
    #"@unchecked\s+Sendable"#,
    #"nonisolated\(unsafe\)"#,
  ]

  @Test("no file bypasses lint, format, or tests")
  func noBypassMarkers() throws {
    var violations: [String] = []
    for file in try PackageSources.all() {
      for (index, line) in file.lines.enumerated() {
        for marker in Self.bypassMarkers where line.contains(marker) {
          violations.append("\(file.relativePath):\(index + 1) contains \(marker)")
        }
      }
    }
    #expect(violations.isEmpty, "\(violations.joined(separator: "\n"))")
  }

  @Test("no nested formatter or linter configuration exists")
  func noNestedConfiguration() throws {
    let found = try PackageSources.configurationFiles()
    #expect(found.isEmpty, "\(found.joined(separator: "\n"))")
  }

  @Test(
    "configuration names are recognized",
    arguments: [
      ".swift-format", ".swiftlint.yml", ".editorconfig", "lint.xml", "lint-baseline.xml",
      "detekt-Baseline.xml",
    ]
  )
  func recognizesConfiguration(name: String) {
    #expect(PackageSources.isConfiguration(name))
  }

  @Test("ordinary files are not configuration", arguments: ["Package.swift", "baseline.json"])
  func ignoresOrdinaryFiles(name: String) {
    #expect(!PackageSources.isConfiguration(name))
  }

  @Test("library sources never print, crash, or force")
  func noForbiddenCalls() throws {
    let violations = try Self.matches(Self.forbiddenInSources) {
      $0.relativePath.hasPrefix("Sources/")
    }
    #expect(violations.isEmpty, "\(violations.joined(separator: "\n"))")
  }

  @Test("the bridge never opts out of concurrency checking")
  func noConcurrencyEscapes() throws {
    let violations = try Self.matches(Self.forbiddenInBridge) {
      $0.target == "Sources/EarshotBridge"
    }
    #expect(violations.isEmpty, "\(violations.joined(separator: "\n"))")
  }

  private static func matches(
    _ patterns: [String],
    in include: (SourceFile) -> Bool
  ) throws -> [String] {
    let regexes = try patterns.map { (pattern: $0, regex: try Regex($0)) }
    var violations: [String] = []
    for file in try PackageSources.all() where include(file) {
      for (number, text) in file.codeLines {
        for entry in regexes where text.contains(entry.regex) {
          violations.append("\(file.relativePath):\(number) matches \(entry.pattern)")
        }
      }
    }
    return violations
  }
}
