import io.gitlab.arturbosch.detekt.extensions.DetektExtension
import org.jlleitschuh.gradle.ktlint.KtlintExtension

plugins {
    alias(libs.plugins.android.library) apply false
    alias(libs.plugins.kotlin.jvm) apply false
    alias(libs.plugins.detekt) apply false
    alias(libs.plugins.ktlint) apply false
}

val ktlintVersion = libs.versions.ktlintCli.get()
val detektConfig = rootProject.file("config/detekt/detekt.yml")

// Every module gets the same formatter and static analysis. Neither tool
// has a baseline, so any finding fails the build.
subprojects {
    apply(plugin = "org.jlleitschuh.gradle.ktlint")
    apply(plugin = "io.gitlab.arturbosch.detekt")

    extensions.configure<KtlintExtension> {
        version.set(ktlintVersion)
        android.set(false)
        ignoreFailures.set(false)
        outputToConsole.set(true)
    }

    extensions.configure<DetektExtension> {
        config.setFrom(detektConfig)
        // detekt's defaults cover main and test sources only.
        source.from("src/androidTest/kotlin")
        buildUponDefaultConfig = true
        parallel = true
        ignoreFailures = false
    }
}
