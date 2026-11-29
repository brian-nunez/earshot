package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineConfig
import com.briannunez.earshot.bridge.api.EngineEvent
import com.briannunez.earshot.bridge.api.EngineEventKind
import com.briannunez.earshot.bridge.api.EngineEventSink
import com.briannunez.earshot.bridge.api.EngineException
import com.briannunez.earshot.bridge.api.PlatformTranscriber
import com.briannunez.earshot.bridge.api.RecorderEngine
import com.briannunez.earshot.bridge.api.SearchHit
import com.briannunez.earshot.bridge.api.Segment
import com.briannunez.earshot.bridge.api.TranscriptionResult
import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.lang.ref.WeakReference
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlin.time.Duration
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.Duration.Companion.seconds

@RunWith(RobolectricTestRunner::class)
class BridgeRecorderEngineTest {
    private val config =
        EngineConfig(
            dataDir = "/data/earshot",
            deviceId = "device-1",
            serverUrl = "https://example.test",
            authToken = "token",
            sampleRate = 16_000,
            channels = 1,
            sharing = false,
        )

    private val fake = FakeNativeEngine()
    private val events = mutableListOf<EngineEvent>()
    private var configJson = ""
    private var emit: (String) -> Unit = {}

    private fun engine(
        sink: EngineEventSink = EngineEventSink { events += it },
        timeout: Duration = EarshotBridge.DEFAULT_TRANSCRIPTION_TIMEOUT,
    ) = EarshotBridge.create(config, sink, timeout) { json, onEvent ->
        configJson = json
        emit = onEvent
        fake
    }

    @Test
    fun createPassesConfigAsJson() {
        engine()
        assertEquals(16_000, JSONObject(configJson).getInt("sample_rate"))
        assertEquals("/data/earshot", JSONObject(configJson).getString("data_dir"))
    }

    @Test
    fun createFailureBecomesEngineException() {
        val error =
            assertThrows(EngineException::class.java) {
                EarshotBridge.create(config, {}, 1.seconds) { _, _ -> throw IllegalStateException("bad data_dir") }
            }
        assertEquals("create engine: bad data_dir", error.message)
    }

    @Test
    fun nativeEventsReachTheSinkDecoded() {
        engine()
        emit("""{"kind":"chunk_uploaded","chunk_id":"c1","message":"","at_ms":42}""")
        emit("garbage")
        assertEquals(EngineEvent(EngineEventKind.CHUNK_UPLOADED, "c1", "", 42), events[0])
        assertEquals(EngineEventKind.ERROR, events[1].kind)
    }

    @Test
    fun callsForwardToTheNativeEngine() {
        val engine = engine()
        val pcm = byteArrayOf(1, 0, -1, 127)
        engine.start()
        engine.pushPcm(pcm)
        engine.setSharing(true)
        engine.audioFocusLost()
        engine.audioFocusGained()
        engine.stop()
        engine.close()
        assertEquals(
            listOf("start", "pushPcm", "setSharing(true)", "audioFocusLost", "audioFocusGained", "stop", "close"),
            fake.calls,
        )
        assertArrayEquals(pcm, fake.pushed.single())
    }

    @Test
    fun searchDecodesHits() {
        val engine = engine()
        fake.searchResult = """[{"chunk_id":"c1","started_at_ms":10,"start_ms":1,"end_ms":2,"text":"hi"}]"""
        assertEquals(listOf(SearchHit("c1", 10, 1, 2, "hi")), engine.search("hi", 5))
        assertEquals("search(hi,5)", fake.calls.single())
    }

    @Test
    fun malformedSearchResultBecomesEngineException() {
        val engine = engine()
        fake.searchResult = "{"
        val error = assertThrows(EngineException::class.java) { engine.search("hi", 5) }
        assertEquals(true, error.message?.startsWith("search: malformed result: "))
    }

    @Test
    fun nativeFailuresBecomeEngineExceptions() {
        val engine = engine()
        val cause = IllegalStateException("engine closed")
        fake.failure = cause
        val operations: List<Pair<String, () -> Unit>> =
            listOf(
                "start" to { engine.start() },
                "push pcm" to { engine.pushPcm(ByteArray(2)) },
                "stop" to { engine.stop() },
                "set sharing" to { engine.setSharing(false) },
                "search" to { engine.search("q", 1) },
                "audio focus lost" to { engine.audioFocusLost() },
                "audio focus gained" to { engine.audioFocusGained() },
                "close" to { engine.close() },
                "register transcriber" to { engine.registerTranscriber(StubTranscriber()) },
            )
        operations.forEach { (operation, call) ->
            val error = assertThrows(EngineException::class.java) { call() }
            assertEquals("$operation: engine closed", error.message)
            assertSame(cause, error.cause)
        }
    }

    @Test
    fun failureWithoutMessageNamesTheExceptionType() {
        val engine = engine()
        fake.failure = IllegalStateException()
        val error = assertThrows(EngineException::class.java) { engine.start() }
        assertEquals("start: java.lang.IllegalStateException", error.message)
    }

    @Test
    fun engineExceptionsPassThroughUnwrapped() {
        val engine = engine()
        val original = EngineException("already wrapped")
        fake.failure = original
        assertSame(original, assertThrows(EngineException::class.java) { engine.start() })
    }

    @Test
    fun registeredTranscriberIsAdaptedToJson() {
        val engine = engine()
        engine.registerTranscriber(StubTranscriber())
        val native = checkNotNull(fake.transcriber)
        assertEquals("stub", native.engineId())
        assertEquals("1.0", native.engineVersion())
        val obj = JSONObject(native.transcribeWav("/tmp/chunk.wav"))
        assertEquals("/tmp/chunk.wav", obj.getString("text"))
        assertEquals(250L, obj.getJSONArray("segments").getJSONObject(0).getLong("end_ms"))
    }

    @Test
    fun transcriberFailuresPropagateToTheEngine() {
        val engine = engine()
        val failure = IllegalStateException("model missing")
        engine.registerTranscriber(StubTranscriber(failure))
        val native = checkNotNull(fake.transcriber)
        assertSame(failure, assertThrows(IllegalStateException::class.java) { native.transcribeWav("x.wav") })
    }

    @Test
    fun defaultTranscriptionTimeoutIsFinite() {
        assertEquals(120.seconds, EarshotBridge.DEFAULT_TRANSCRIPTION_TIMEOUT)
    }

    @Test
    fun throwingSinkNeverReachesTheNativeThread() {
        engine(sink = { throw StackOverflowError("sink failed") })
        emit("""{"kind":"error","chunk_id":"","message":"m","at_ms":1}""")
        emit("garbage")
    }

    @Test
    fun closeReleasesTheSink() {
        val engine = engine()
        emit("""{"kind":"error","chunk_id":"","message":"before","at_ms":1}""")
        engine.close()
        emit("""{"kind":"error","chunk_id":"","message":"after","at_ms":2}""")
        assertEquals(listOf("before"), events.map { it.message })
    }

    @Test
    fun closeReleasesTheSinkEvenWhenNativeCloseFails() {
        val engine = engine()
        fake.failure = IllegalStateException("close failed")
        assertThrows(EngineException::class.java) { engine.close() }
        emit("""{"kind":"error","chunk_id":"","message":"after","at_ms":2}""")
        assertTrue(events.isEmpty())
    }

    @Test
    fun closeReleasesTheSinkAndTranscriberOwners() {
        val (sinkOwner, engine) = retainedBySink()
        val transcriberOwner = retainedByEngine { engine.registerTranscriber(OwningTranscriber(it)) }
        // The fake keeps the event callback and the transcriber adapter, the
        // way Go may after close.
        assertNotNull(sinkOwner.get())
        assertNotNull(transcriberOwner.get())
        engine.close()
        assertTrue("sink owner was not released", awaitRelease(sinkOwner))
        assertTrue("transcriber owner was not released", awaitRelease(transcriberOwner))
    }

    @Test
    fun failedCreateReleasesTheSink() {
        var captured: (String) -> Unit = {}
        assertThrows(EngineException::class.java) {
            EarshotBridge.create(config, { events += it }, 1.seconds) { _, onEvent ->
                captured = onEvent
                error("bad data_dir")
            }
        }
        captured("""{"kind":"error","chunk_id":"","message":"late","at_ms":1}""")
        assertTrue(events.isEmpty())
    }

    @Test
    fun transcriberIdentityIsReadOnceAtRegistration() {
        val engine = engine()
        val transcriber = CountingTranscriber()
        engine.registerTranscriber(transcriber)
        val native = checkNotNull(fake.transcriber)
        repeat(3) {
            assertEquals("counting", native.engineId())
            assertEquals("3.0", native.engineVersion())
        }
        assertEquals(2, transcriber.identityReads.get())
    }

    @Test
    fun transcriberIdentityFailureFailsRegistration() {
        val engine = engine()
        val error = assertThrows(EngineException::class.java) { engine.registerTranscriber(CountingTranscriber(fail = true)) }
        assertEquals("register transcriber: identity unavailable", error.message)
    }

    @Test
    fun stuckTranscriptionTimesOutAndIsInterrupted() {
        val engine = engine(timeout = 50.milliseconds)
        val transcriber = HangingTranscriber()
        engine.registerTranscriber(transcriber)
        val native = checkNotNull(fake.transcriber)
        val error = assertThrows(EngineException::class.java) { native.transcribeWav("/tmp/chunk.wav") }
        assertTrue(error.message, error.message.orEmpty().startsWith("transcribe: timed out after "))
        assertTrue("transcriber was not interrupted", transcriber.interrupted.await(10, TimeUnit.SECONDS))
    }

    @Test
    fun closedTranscriberThrows() {
        val engine = engine()
        engine.registerTranscriber(StubTranscriber())
        val native = checkNotNull(fake.transcriber)
        engine.close()
        val error = assertThrows(EngineException::class.java) { native.transcribeWav("/tmp/chunk.wav") }
        assertEquals("transcribe: engine closed", error.message)
        assertEquals("stub", native.engineId())
    }

    @Test
    fun emptyTranscriptionPathIsRejected() {
        val engine = engine()
        engine.registerTranscriber(StubTranscriber())
        val error = assertThrows(EngineException::class.java) { checkNotNull(fake.transcriber).transcribeWav("") }
        assertEquals("transcribe: missing path", error.message)
    }

    /** Registers an object only the engine holds and returns a weak reference to it. */
    private fun retainedByEngine(register: (Any) -> Unit): WeakReference<Any> {
        val owner = Any()
        register(owner)
        return WeakReference(owner)
    }

    /** Creates an engine whose sink holds the only reference to an owner. */
    private fun retainedBySink(): Pair<WeakReference<Any>, RecorderEngine> {
        val owner = Any()
        val engine = engine(sink = OwningSink(owner))
        return WeakReference(owner) to engine
    }

    private class OwningSink(
        private val owner: Any,
    ) : EngineEventSink {
        override fun onEvent(event: EngineEvent) {
            owner.hashCode()
        }
    }

    private class OwningTranscriber(
        private val owner: Any,
    ) : PlatformTranscriber {
        override val engineId = "owning"
        override val engineVersion = "1.0"

        override fun transcribeWav(path: String): TranscriptionResult = TranscriptionResult("en", owner.toString(), "", emptyList())
    }

    private class CountingTranscriber(
        private val fail: Boolean = false,
    ) : PlatformTranscriber {
        val identityReads = AtomicInteger()

        override val engineId: String
            get() {
                identityReads.incrementAndGet()
                check(!fail) { "identity unavailable" }
                return "counting"
            }

        override val engineVersion: String
            get() {
                identityReads.incrementAndGet()
                return "3.0"
            }

        override fun transcribeWav(path: String): TranscriptionResult = TranscriptionResult("en", "m", "", emptyList())
    }

    private class HangingTranscriber : PlatformTranscriber {
        val interrupted = CountDownLatch(1)
        override val engineId = "hanging"
        override val engineVersion = "1.0"

        override fun transcribeWav(path: String): TranscriptionResult {
            try {
                CountDownLatch(1).await()
            } catch (e: InterruptedException) {
                interrupted.countDown()
                throw e
            }
            error("latch released unexpectedly")
        }
    }

    private class StubTranscriber(
        private val failure: Exception? = null,
    ) : PlatformTranscriber {
        override val engineId = "stub"
        override val engineVersion = "1.0"

        override fun transcribeWav(path: String): TranscriptionResult {
            failure?.let { throw it }
            return TranscriptionResult("en", "stub-model", path, listOf(Segment(0, 250, path, 1.0)))
        }
    }
}
