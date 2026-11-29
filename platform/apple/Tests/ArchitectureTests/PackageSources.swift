import Foundation

/// One Swift file in the package, with its path relative to the package root.
struct SourceFile: Sendable {
  let relativePath: String
  let lines: [String]

  /// The `Sources/<Target>` or `Tests/<Target>` directory, or the path itself
  /// for files at the package root.
  var target: String {
    let components = relativePath.split(separator: "/")
    guard components.count > 2 else {
      return relativePath
    }
    return components.prefix(2).joined(separator: "/")
  }

  /// Lines that are code, with whole-line comments removed.
  ///
  /// Each element keeps its one-based line number.
  var codeLines: [(number: Int, text: String)] {
    lines.enumerated().compactMap { index, line in
      line.trimmingCharacters(in: .whitespaces).hasPrefix("//")
        ? nil : (number: index + 1, text: line)
    }
  }
}

/// One `import` declaration.
struct ImportDeclaration: Sendable {
  let module: String
  let accessLevel: String?
  let line: Int
}

/// Errors from reading the package.
enum PackageSourcesError: Error {
  case unreadable(String)
}

/// Reads the package sources relative to this file, so the scan works in any
/// checkout, natively or in the Swift container.
enum PackageSources {
  static let root = URL(fileURLWithPath: #filePath)
    .deletingLastPathComponent()  // ArchitectureTests
    .deletingLastPathComponent()  // Tests
    .deletingLastPathComponent()  // package root

  private static let importPattern =
    #"^\s*(?:@\w+(?:\([^)]*\))?\s+)*"#
    + #"(?:(public|package|internal|fileprivate|private)\s+)?"#
    + #"import\s+(?:(?:typealias|struct|class|enum|protocol|let|var|func)\s+)?"#
    + #"([A-Za-z_][A-Za-z0-9_]*)"#

  /// Every Swift file in Package.swift, Sources, and Tests, sorted by path.
  static func all() throws -> [SourceFile] {
    var files: [SourceFile] = [try read(root.appendingPathComponent("Package.swift"))]
    for directory in ["Sources", "Tests"] {
      let base = root.appendingPathComponent(directory)
      guard
        let enumerator = FileManager.default.enumerator(at: base, includingPropertiesForKeys: nil)
      else {
        throw PackageSourcesError.unreadable(base.path)
      }
      for case let url as URL in enumerator where url.pathExtension == "swift" {
        files.append(try read(url))
      }
    }
    return files.sorted { $0.relativePath < $1.relativePath }
  }

  /// The files under one target directory, such as `Sources/EarshotBridge`.
  static func files(in target: String) throws -> [SourceFile] {
    try all().filter { $0.target == target }
  }

  /// The import declarations in a file.
  static func imports(in file: SourceFile) throws -> [ImportDeclaration] {
    let regex = try Regex(importPattern)
    return file.codeLines.compactMap { number, text in
      guard let match = text.firstMatch(of: regex),
        let module = match.output[2].substring
      else {
        return nil
      }
      return ImportDeclaration(
        module: String(module),
        accessLevel: match.output[1].substring.map(String.init),
        line: number
      )
    }
  }

  /// Build output directories the configuration scan skips.
  private static let buildOutput: Set<String> = [".build", ".swiftpm", "Frameworks"]

  /// File names that would configure a tool for part of the package.
  private static let configurationNames: Set<String> = [
    ".swift-format", ".swiftlint.yml", ".swiftlint.yaml", ".editorconfig", "lint.xml",
  ]

  /// Every tool configuration file inside the package, such as a nested
  /// `.swift-format` or `.swiftlint.yml`, as package-relative paths.
  ///
  /// The package uses only the configuration at the repository root, so
  /// any file listed here would quietly change a check.
  static func configurationFiles() throws -> [String] {
    guard
      let enumerator = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)
    else {
      throw PackageSourcesError.unreadable(root.path)
    }
    var found: [String] = []
    for case let url as URL in enumerator {
      let name = url.lastPathComponent
      if buildOutput.contains(name) {
        enumerator.skipDescendants()
      } else if isConfiguration(name) {
        found.append(try relativePath(of: url))
      }
    }
    return found.sorted()
  }

  /// Whether a file name configures a formatter, linter, or lint baseline.
  static func isConfiguration(_ name: String) -> Bool {
    configurationNames.contains(name)
      || (name.hasSuffix(".xml") && name.lowercased().contains("baseline"))
  }

  private static func relativePath(of url: URL) throws -> String {
    let path = url.standardizedFileURL.path
    let rootPath = root.standardizedFileURL.path + "/"
    guard path.hasPrefix(rootPath) else {
      throw PackageSourcesError.unreadable(path)
    }
    return String(path.dropFirst(rootPath.count))
  }

  private static func read(_ url: URL) throws -> SourceFile {
    let contents = try String(contentsOf: url, encoding: .utf8)
    return SourceFile(
      relativePath: try relativePath(of: url),
      lines: contents.components(separatedBy: "\n")
    )
  }
}
