import org.jetbrains.kotlin.gradle.dsl.JvmTarget

// Test-only module that scans every module's sources and build files for
// boundary and bypass violations. It ships nothing.
plugins {
    alias(libs.plugins.kotlin.jvm)
}

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
        allWarningsAsErrors.set(true)
    }
}

dependencies {
    testImplementation(libs.junit)
}

val androidRoot: File = rootProject.projectDir
val scannedFiles =
    fileTree(androidRoot) {
        include("**/*.kt", "**/*.kts", "**/*.java")
        // Tool configuration files that the test rejects outside the root.
        include("**/.editorconfig", "**/.swift-format", "**/.swiftlint.yml", "**/lint.xml", "**/*baseline*.xml")
        exclude("**/build/**", ".gradle/**", ".kotlin/**")
    }

tasks.test {
    inputs.files(scannedFiles).withPropertyName("scannedFiles")
    systemProperty("earshot.androidRoot", androidRoot.absolutePath)
}
