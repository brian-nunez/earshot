package com.briannunez.earshot.architecture

import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.io.File

/**
 * Enforces the bridge boundary and the no-bypass rules across every module
 * of the Android build. It is the Kotlin counterpart of the Go
 * internal/archtest boundary test.
 *
 * Banned tokens are assembled from parts so this file never matches its own
 * rules.
 */
class ImportBoundaryTest {
    private val root = File(checkNotNull(System.getProperty("earshot.androidRoot")) { "earshot.androidRoot is not set" })

    private val generatedPackage = listOf("com", "briannunez", "earshot", "bind").joinToString(".")

    private val sources: List<File> by lazy {
        root
            .walkTopDown()
            .onEnter { it.name != "build" && !it.name.startsWith(".") }
            .filter { it.isFile && (it.extension == "kt" || it.extension == "java") }
            .toList()
    }

    private val buildFiles: List<File> by lazy {
        root
            .walkTopDown()
            .onEnter { it.name != "build" && !it.name.startsWith(".") }
            .filter { it.isFile && it.name.endsWith(".gradle.kts") }
            .toList()
    }

    private val configurationFiles: List<File> by lazy {
        root
            .walkTopDown()
            .onEnter { it.name != "build" && !it.name.startsWith(".") }
            .filter { it.isFile && isConfiguration(it.name) }
            .toList()
    }

    private fun isConfiguration(name: String): Boolean =
        name in setOf(".swift-format", ".swiftlint.yml", ".swiftlint.yaml", ".editorconfig", "lint.xml") ||
            (name.endsWith(".xml") && name.contains("baseline", ignoreCase = true))

    private fun File.relative(): String = relativeTo(root).invariantSeparatorsPath

    private fun violations(
        files: List<File>,
        matches: (path: String, line: String) -> Boolean,
    ): List<String> =
        files.flatMap { file ->
            val path = file.relative()
            file.readLines().mapIndexedNotNull { index, line ->
                if (matches(path, line)) "$path:${index + 1}: ${line.trim()}" else null
            }
        }

    private fun assertNone(
        rule: String,
        found: List<String>,
    ) {
        if (found.isNotEmpty()) fail("$rule\n" + found.joinToString("\n"))
    }

    @Test
    fun scanFindsEveryModule() {
        val modules = sources.map { it.relative().substringBefore('/') }.toSet()
        assertTrue("scanned modules: $modules", modules.containsAll(setOf("bridge-api", "bridge", "architecture")))
    }

    @Test
    fun onlyBridgeMainUsesGeneratedTypes() {
        assertNone(
            "Only bridge/src/main may reference $generatedPackage. App code uses :bridge-api.",
            violations(sources) { path, line -> !path.startsWith("bridge/src/main/") && line.contains(generatedPackage) },
        )
    }

    @Test
    fun bridgeApiStaysFrameworkFree() {
        val forbidden = Regex("""^\s*import\s+(android|androidx|org\.json)\.""")
        assertNone(
            ":bridge-api must not import Android framework or org.json types.",
            violations(sources) { path, line -> path.startsWith("bridge-api/") && forbidden.containsMatchIn(line) },
        )
    }

    @Test
    fun noBypassesOrDebugOutput() {
        // Matches every suppression annotation, with or without a use-site
        // target such as file or get.
        val suppression = Regex("@(\\w+:)?" + "Suppress")
        val banned =
            listOf(
                "ktlint" + "-disable",
                "@" + "Ignore",
                "@" + "Disabled",
                "Assume" + ".",
                "println" + "(",
                "!" + "!",
            )
        assertNone(
            "Fix the finding instead of suppressing, skipping, printing, or asserting non-null.",
            violations(sources) { _, line -> suppression.containsMatchIn(line) || banned.any { line.contains(it) } },
        )
    }

    @Test
    fun onlyBridgeMainUsesTheGomobileRuntime() {
        // The gomobile runtime lives in the package named go, which holds Seq and Universe.
        val runtime = Regex("""\b""" + "go" + """\.(Seq|Universe)\b|^\s*import\s+""" + "go" + """\.""")
        assertNone(
            "Only bridge/src/main may reference the gomobile runtime package.",
            violations(sources) { path, line -> !path.startsWith("bridge/src/main/") && runtime.containsMatchIn(line) },
        )
    }

    @Test
    fun generatedTypesNeverReachPublicApi() {
        // A file that touches generated types declares nothing public, so no
        // generated type can leak through a public signature or typealias.
        val explicitPublic = Regex("""\b""" + "public" + """\b""")
        val implicitPublic =
            Regex(
                """^(?:(?:data|sealed|abstract|open|enum|annotation|value|inline|fun|const|lateinit|suspend|operator|infix)\s+)*""" +
                    """(?:class|interface|object|fun|val|var|typealias)\b""",
            )
        val comment = Regex("""^\s*(//|/\*|\*)""")
        val bindingFiles = sources.filter { file -> file.readLines().any { it.contains(generatedPackage) } }
        assertTrue("no file references $generatedPackage", bindingFiles.isNotEmpty())
        assertNone(
            "Files that reference $generatedPackage declare only internal or private symbols.",
            violations(bindingFiles) { _, line ->
                !comment.containsMatchIn(line) && (explicitPublic.containsMatchIn(line) || implicitPublic.containsMatchIn(line))
            },
        )
    }

    @Test
    fun noReflectiveClassLookup() {
        val lookup = "Class" + ".forName" + "("
        assertNone(
            "Reflection by class name bypasses the import boundary.",
            violations(sources) { _, line -> line.contains(lookup) },
        )
    }

    @Test
    fun noNestedToolConfiguration() {
        // The root .editorconfig and config/detekt/detekt.yml configure
        // every module. Any other configuration file would change a check
        // for part of the tree.
        val found = configurationFiles.map { it.relative() }.filter { it != ".editorconfig" }
        assertNone("Remove nested formatter, linter, and baseline configuration.", found)
    }

    @Test
    fun configurationNamesAreRecognized() {
        listOf(".swift-format", ".swiftlint.yml", ".editorconfig", "lint.xml", "lint-baseline.xml", "detekt-Baseline.xml")
            .forEach { assertTrue(it, isConfiguration(it)) }
        listOf("build.gradle.kts", "baseline.json", "verification-metadata.xml")
            .forEach { assertTrue(it, !isConfiguration(it)) }
    }

    @Test
    fun onlyBridgeDependsOnTheGeneratedLibrary() {
        val aar = "." + "aar"
        assertNone(
            "Only bridge/build.gradle.kts may depend on the generated library.",
            violations(buildFiles) { path, line -> path != "bridge/build.gradle.kts" && line.contains(aar) },
        )
    }
}
