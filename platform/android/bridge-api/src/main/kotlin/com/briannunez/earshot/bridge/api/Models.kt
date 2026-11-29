package com.briannunez.earshot.bridge.api

/**
 * Settings for one recorder engine.
 *
 * [sampleRate] and [channels] describe the PCM passed to
 * [RecorderEngine.pushPcm]. The engine validates every field when it is
 * created and rejects bad values with [EngineException], the same as the
 * Swift bridge. [toString] hides [authToken].
 */
public data class EngineConfig(
    val dataDir: String,
    val deviceId: String,
    val serverUrl: String,
    val authToken: String,
    val sampleRate: Int,
    val channels: Int,
    val sharing: Boolean,
) {
    override fun toString(): String =
        "EngineConfig(dataDir=$dataDir, deviceId=$deviceId, serverUrl=$serverUrl, " +
            "authToken=${if (authToken.isEmpty()) "" else REDACTED}, sampleRate=$sampleRate, " +
            "channels=$channels, sharing=$sharing)"

    private companion object {
        const val REDACTED = "<redacted>"
    }
}

/** The kind of an [EngineEvent], with its [wire] name in the engine's JSON. */
public enum class EngineEventKind(
    public val wire: String,
) {
    /** A PCM chunk was written to disk. */
    CHUNK_SAVED("chunk_saved"),

    /** A chunk was uploaded to the server. */
    CHUNK_UPLOADED("chunk_uploaded"),

    /** A chunk was removed from disk. */
    CHUNK_DELETED("chunk_deleted"),

    /** A transcript was stored for a chunk. */
    TRANSCRIPT_SAVED("transcript_saved"),

    /** The engine hit an error. [EngineEvent.message] describes it. */
    ERROR("error"),
    ;

    public companion object {
        /** Returns the kind named [wire], or null when no kind has that name. */
        public fun fromWire(wire: String): EngineEventKind? = entries.firstOrNull { it.wire == wire }
    }
}

/**
 * One engine event.
 *
 * [chunkId] and [message] are empty when the event has none. [atMs] is Unix
 * time in milliseconds.
 */
public data class EngineEvent(
    val kind: EngineEventKind,
    val chunkId: String,
    val message: String,
    val atMs: Long,
)

/** The text a [PlatformTranscriber] produced for one chunk. */
public data class TranscriptionResult(
    val language: String,
    val model: String,
    val text: String,
    val segments: List<Segment>,
)

/**
 * A timed span of a transcript.
 *
 * [startMs] and [endMs] are offsets from the start of the chunk.
 * [confidence] runs from 0 to 1.
 */
public data class Segment(
    val startMs: Long,
    val endMs: Long,
    val text: String,
    val confidence: Double,
)

/**
 * A transcript match returned by [RecorderEngine.search].
 *
 * [startedAtMs] is the chunk's Unix start time in milliseconds. [startMs]
 * and [endMs] are offsets of the match within the chunk.
 */
public data class SearchHit(
    val chunkId: String,
    val startedAtMs: Long,
    val startMs: Long,
    val endMs: Long,
    val text: String,
)
