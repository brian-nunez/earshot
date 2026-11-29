import org.jetbrains.kotlin.gradle.dsl.JvmTarget

// App-facing contract for the recorder engine. Pure Kotlin/JVM: no Android
// framework, no JSON library, and no gomobile-generated types.
plugins {
    alias(libs.plugins.kotlin.jvm)
}

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

kotlin {
    explicitApi()
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
        allWarningsAsErrors.set(true)
    }
}

dependencies {
    testImplementation(libs.junit)
}
