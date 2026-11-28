package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineConfig
import com.briannunez.earshot.bridge.api.EngineEventSink
import com.briannunez.earshot.bridge.api.RecorderEngine
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds

/** Creates recorder engines backed by the earshot Go engine. */
public object EarshotBridge {
    /** How long one transcription may take when [create] gets no timeout. */
    public val DEFAULT_TRANSCRIPTION_TIMEOUT: Duration = 120.seconds

    /**
     * Creates an engine with [config] that reports events to [sink].
     *
     * [sink] comes last, so a trailing lambda can supply it.
     *
     * Each transcription by a registered
     * [com.briannunez.earshot.bridge.api.PlatformTranscriber] is cancelled and
     * fails after [transcriptionTimeout], so a stuck transcriber cannot block
     * [RecorderEngine.close] forever. Closing the engine releases [sink] and
     * every registered transcriber.
     *
     * Throws [com.briannunez.earshot.bridge.api.EngineException] when the
     * engine rejects the configuration.
     */
    public fun create(
        config: EngineConfig,
        transcriptionTimeout: Duration = DEFAULT_TRANSCRIPTION_TIMEOUT,
        sink: EngineEventSink,
    ): RecorderEngine = create(config, sink, transcriptionTimeout, GoNativeEngineFactory)

    internal fun create(
        config: EngineConfig,
        sink: EngineEventSink,
        transcriptionTimeout: Duration,
        factory: NativeEngineFactory,
    ): RecorderEngine {
        val relay = EventRelay(sink)
        var created = false
        try {
            val native = nativeCall("create engine") { factory.create(WireFormat.encodeConfig(config), relay::deliver) }
            created = true
            return BridgeRecorderEngine(native, relay, transcriptionTimeout)
        } finally {
            if (!created) relay.close()
        }
    }
}
