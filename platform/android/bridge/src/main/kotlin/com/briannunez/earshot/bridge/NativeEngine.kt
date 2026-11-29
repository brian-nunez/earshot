package com.briannunez.earshot.bridge

/**
 * The generated engine's surface at the JSON level.
 *
 * [GoNativeEngineFactory] creates it over the gomobile library. Tests implement
 * it with a fake, so they run without the native library.
 */
internal interface NativeEngine {
    fun registerTranscriber(transcriber: NativeTranscriber)

    fun start()

    fun pushPcm(pcm: ByteArray)

    fun stop()

    fun setSharing(enabled: Boolean)

    fun search(
        query: String,
        limit: Long,
    ): String

    fun audioFocusLost()

    fun audioFocusGained()

    fun close()
}

/** A transcriber at the JSON level, as the generated library calls it. */
internal interface NativeTranscriber {
    fun engineId(): String

    fun engineVersion(): String

    fun transcribeWav(path: String): String
}

/** Creates a [NativeEngine] that reports each event as JSON to [onEvent]. */
internal fun interface NativeEngineFactory {
    fun create(
        configJson: String,
        onEvent: (String) -> Unit,
    ): NativeEngine
}
