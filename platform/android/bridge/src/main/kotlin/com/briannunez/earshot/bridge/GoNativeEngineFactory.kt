package com.briannunez.earshot.bridge

import com.briannunez.earshot.bind.earshot.Earshot
import com.briannunez.earshot.bind.earshot.Engine
import com.briannunez.earshot.bind.earshot.Host
import com.briannunez.earshot.bind.earshot.Transcriber
import com.briannunez.earshot.bridge.api.EngineException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicReference

// This file is the only place that touches gomobile-generated types.
// Swapping the generated library means rewriting this file alone. Every
// declaration here stays internal or private, so no generated type reaches
// the public API.

/** Creates engines from the gomobile-generated library. */
internal object GoNativeEngineFactory : NativeEngineFactory {
    override fun create(
        configJson: String,
        onEvent: (String) -> Unit,
    ): NativeEngine {
        val host = GoHost(onEvent)
        var created = false
        try {
            val engine = GoNativeEngine(Earshot.newEngine(configJson, host), host)
            created = true
            return engine
        } finally {
            if (!created) host.close()
        }
    }
}

/**
 * Closes the generated engine, then empties the adapters Go may still hold,
 * so they no longer reach any app object.
 */
private class GoNativeEngine(
    private val engine: Engine,
    private val host: GoHost,
) : NativeEngine {
    private val transcribers = CopyOnWriteArrayList<GoTranscriber>()

    override fun registerTranscriber(transcriber: NativeTranscriber) {
        val adapter = GoTranscriber(transcriber)
        transcribers += adapter
        engine.registerTranscriber(adapter)
    }

    override fun start() = engine.start()

    override fun pushPcm(pcm: ByteArray) = engine.pushPCM(pcm)

    override fun stop() = engine.stop()

    override fun setSharing(enabled: Boolean) = engine.setSharing(enabled)

    override fun search(
        query: String,
        limit: Long,
    ): String = engine.search(query, limit)

    override fun audioFocusLost() = engine.audioFocusLost()

    override fun audioFocusGained() = engine.audioFocusGained()

    override fun close() {
        try {
            engine.close()
        } finally {
            host.close()
            transcribers.forEach(GoTranscriber::close)
        }
    }
}

/**
 * Receives events on Go threads. The callback sits in a reference that
 * [close] clears. Nothing thrown by the callback reaches Go.
 */
internal class GoHost(
    onEvent: (String) -> Unit,
) : Host {
    private val target = AtomicReference<((String) -> Unit)?>(onEvent)

    /** Whether the host still holds its callback. */
    val isOpen: Boolean get() = target.get() != null

    override fun onEvent(eventJSON: String?) {
        val deliver = target.get() ?: return
        runCatching { deliver(eventJSON.orEmpty()) }
    }

    fun close() = target.set(null)
}

/**
 * Serves transcription on Go threads. The identity comes from values read at
 * registration, so those calls never run app code. Any throwable from the
 * transcriber reaches Go as an [Exception], which gomobile turns into a Go
 * error. [close] releases the transcriber.
 */
internal class GoTranscriber(
    transcriber: NativeTranscriber,
) : Transcriber {
    private val cachedEngineId = transcriber.engineId()
    private val cachedEngineVersion = transcriber.engineVersion()
    private val target = AtomicReference<NativeTranscriber?>(transcriber)

    /** Whether the adapter still holds its transcriber. */
    val isOpen: Boolean get() = target.get() != null

    override fun engineID(): String = cachedEngineId

    override fun engineVersion(): String = cachedEngineVersion

    override fun transcribeWAV(path: String?): String {
        val transcriber = target.get() ?: throw EngineException("transcribe: engine closed")
        return runCatching { transcriber.transcribeWav(path.orEmpty()) }.getOrElse { throw it.asException() }
    }

    fun close() = target.set(null)

    private fun Throwable.asException(): Exception = this as? Exception ?: EngineException("transcribe: $this", this)
}
