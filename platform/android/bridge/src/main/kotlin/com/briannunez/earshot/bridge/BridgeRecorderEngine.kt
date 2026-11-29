package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineException
import com.briannunez.earshot.bridge.api.PlatformTranscriber
import com.briannunez.earshot.bridge.api.RecorderEngine
import com.briannunez.earshot.bridge.api.SearchHit
import com.briannunez.earshot.bridge.api.TranscriptionResult
import org.json.JSONException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.ExecutionException
import java.util.concurrent.FutureTask
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import java.util.concurrent.atomic.AtomicReference
import kotlin.time.Duration

/**
 * [RecorderEngine] over a [NativeEngine], translating JSON and errors.
 *
 * [close] releases the event sink and every registered transcriber even
 * when the native close fails.
 */
internal class BridgeRecorderEngine(
    private val native: NativeEngine,
    private val relay: EventRelay,
    private val transcriptionTimeout: Duration,
) : RecorderEngine {
    private val transcribers = CopyOnWriteArrayList<TranscriberAdapter>()

    override fun registerTranscriber(transcriber: PlatformTranscriber) =
        nativeCall("register transcriber") {
            val adapter = TranscriberAdapter(transcriber, transcriptionTimeout)
            transcribers += adapter
            native.registerTranscriber(adapter)
        }

    override fun start() = nativeCall("start") { native.start() }

    override fun pushPcm(pcm: ByteArray) = nativeCall("push pcm") { native.pushPcm(pcm) }

    override fun stop() = nativeCall("stop") { native.stop() }

    override fun setSharing(enabled: Boolean) = nativeCall("set sharing") { native.setSharing(enabled) }

    override fun search(
        query: String,
        limit: Long,
    ): List<SearchHit> {
        val json = nativeCall("search") { native.search(query, limit) }
        return try {
            WireFormat.decodeSearchHits(json)
        } catch (e: JSONException) {
            throw EngineException("search: malformed result: ${e.message}", e)
        }
    }

    override fun audioFocusLost() = nativeCall("audio focus lost") { native.audioFocusLost() }

    override fun audioFocusGained() = nativeCall("audio focus gained") { native.audioFocusGained() }

    override fun close() {
        try {
            nativeCall("close") { native.close() }
        } finally {
            relay.close()
            transcribers.forEach(TranscriberAdapter::close)
        }
    }
}

/**
 * Presents a [PlatformTranscriber] to the generated library as JSON.
 *
 * It reads the transcriber's identity once, at registration. Each
 * transcription runs on its own daemon thread, and the caller waits at most
 * [timeout]. On timeout the thread is interrupted and the call throws
 * [EngineException]. [close] releases the transcriber, and later calls throw
 * [EngineException].
 */
internal class TranscriberAdapter(
    transcriber: PlatformTranscriber,
    private val timeout: Duration,
) : NativeTranscriber {
    private val cachedEngineId = transcriber.engineId
    private val cachedEngineVersion = transcriber.engineVersion
    private val target = AtomicReference<PlatformTranscriber?>(transcriber)

    /** Whether the adapter still holds its transcriber. */
    val isOpen: Boolean get() = target.get() != null

    override fun engineId(): String = cachedEngineId

    override fun engineVersion(): String = cachedEngineVersion

    override fun transcribeWav(path: String): String {
        if (path.isEmpty()) throw EngineException("transcribe: missing path")
        val transcriber = target.get() ?: throw EngineException("transcribe: engine closed")
        val task = FutureTask<TranscriptionResult> { transcriber.transcribeWav(path) }
        Thread(task, "earshot-transcriber").apply { isDaemon = true }.start()
        val result =
            try {
                task.get(timeout.inWholeNanoseconds, TimeUnit.NANOSECONDS)
            } catch (e: TimeoutException) {
                task.cancel(true)
                throw EngineException("transcribe: timed out after $timeout", e)
            } catch (e: ExecutionException) {
                throw e.cause ?: e
            }
        return WireFormat.encodeTranscription(result)
    }

    fun close() = target.set(null)
}
