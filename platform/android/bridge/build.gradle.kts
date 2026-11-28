// Native bridge. This is the only module that depends on the
// gomobile-generated library, so the generated types never reach app code.
plugins {
    alias(libs.plugins.android.library)
}

// Android SDK levels come from make/development.mk, which also installs the
// SDK, so the two never drift apart.
val toolPins: Map<String, String> =
    rootProject
        .file("../../make/development.mk")
        .readLines()
        .mapNotNull { Regex("""^([A-Z0-9_]+)\s*[?:]?=\s*(\S+)""").find(it)?.destructured }
        .associate { (name, value) -> name to value }

fun pin(name: String): String = toolPins[name] ?: error("$name is not set in make/development.mk")

android {
    namespace = "com.briannunez.earshot.bridge"
    compileSdk = pin("ANDROID_COMPILE_SDK").toInt()
    buildToolsVersion = pin("ANDROID_BUILD_TOOLS")

    defaultConfig {
        minSdk = pin("ANDROID_MIN_SDK").toInt()
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    lint {
        abortOnError = true
        warningsAsErrors = true
        checkAllWarnings = true
        checkTestSources = true
        // These checks compare pins against versions published online, so
        // their result changes without any change here. Version bumps are
        // deliberate edits to gradle/libs.versions.toml.
        disable += setOf("GradleDependency", "NewerVersionAvailable", "AndroidGradlePluginVersion")
    }

    testOptions {
        unitTests.isIncludeAndroidResources = false
    }
}

kotlin {
    explicitApi()
    compilerOptions {
        allWarningsAsErrors.set(true)
    }
}

// Robolectric loads its Android framework jar through Gradle, so dependency
// verification covers it and tests never download at run time.
val robolectricRuntime: Configuration =
    configurations.create("robolectricRuntime") {
        isCanBeConsumed = false
        isTransitive = false
    }

dependencies {
    api(project(":bridge-api"))
    implementation(files("libs/earshot.aar"))

    testImplementation(libs.junit)
    testImplementation(libs.robolectric)
    robolectricRuntime(libs.robolectricAndroidAll)

    // The emulator smoke test runs the real generated library on a device.
    androidTestImplementation(libs.junit)
    androidTestImplementation(libs.androidxTestCore)
    androidTestImplementation(libs.androidxTestRunner)
    androidTestImplementation(libs.androidxTestExtJunit)
}

// The shared wire contract fixtures at the repository root. Go, Swift, and
// Kotlin tests read the same files.
val contractDir: File = rootProject.file("../../contract/wire")

tasks.withType<Test>().configureEach {
    val jars = robolectricRuntime
    inputs.files(jars).withPropertyName("robolectricRuntime")
    inputs.dir(contractDir).withPropertyName("contractFixtures")
    systemProperty("earshot.contractDir", contractDir.absolutePath)
    doFirst {
        systemProperty("robolectric.offline", "true")
        systemProperty("robolectric.dependency.dir", jars.singleFile.parentFile.absolutePath)
    }
}
