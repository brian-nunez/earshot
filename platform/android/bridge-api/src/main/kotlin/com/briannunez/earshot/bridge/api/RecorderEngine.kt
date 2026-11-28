package com.briannunez.earshot.bridge.api

/**
 * The recorder engine as the app sees it.
 *
 * An engine records interleaved signed 16-bit little-endian PCM into chunks,
 * transcribes them through a registered [PlatformTranscriber], and reports
 * progress to the [EngineEventSink] it was created with. Every method throws
 * [EngineException] when the engine reports an error. Calls are safe from any
 * thread. [close] releases native resources, and the engine is unusable after
 * it.
 */
public interface RecorderEngine : AutoCloseable {
    /** Registers [transcriber] as the engine that turns saved chunks into text. */
    public fun registerTranscriber(transcriber: PlatformTranscriber)

    /** Starts a recording session. */
    public fun start()

    /** Appends interleaved signed 16-bit little-endian PCM to the session. */
    public fun pushPcm(pcm: ByteArray)

    /** Stops the session and flushes the current chunk. */
    public fun stop()

    /** Turns uploading recorded chunks to the server on or off. */
    public fun setSharing(enabled: Boolean)

    /** Returns up to [limit] transcript matches for [query], best match first. */
    public fun search(
        query: String,
        limit: Long,
    ): List<SearchHit>

    /** Tells the engine the platform took audio focus away. */
    public fun audioFocusLost()

    /** Tells the engine the platform returned audio focus. */
    public fun audioFocusGained()

    /** Releases the engine and its native resources. */
    override fun close()
}

/**
 * Receives engine events.
 *
 * The engine calls [onEvent] on its own thread. Implementations return
 * quickly, hand work to another thread, and do not throw.
 */
public fun interface EngineEventSink {
    /** Handles one engine event. */
    public fun onEvent(event: EngineEvent)
}

/**
 * A speech-to-text engine provided by the platform.
 *
 * The engine calls [transcribeWav] on a background thread for each saved
 * chunk. A thrown exception becomes an engine error for that chunk.
 */
public interface PlatformTranscriber {
    /** Stable identifier of the speech-to-text engine. */
    public val engineId: String

    /** Version of the speech-to-text engine or model. */
    public val engineVersion: String

    /** Transcribes the 16-bit PCM WAV file at [path]. */
    public fun transcribeWav(path: String): TranscriptionResult
}

/** Reports a failure inside the recorder engine. */
public class EngineException(
    message: String,
    cause: Throwable? = null,
) : Exception(message, cause)
