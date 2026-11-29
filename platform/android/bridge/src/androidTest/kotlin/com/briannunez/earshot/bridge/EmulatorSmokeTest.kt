package com.briannunez.earshot.bridge

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.briannunez.earshot.bridge.api.EngineConfig
import com.briannunez.earshot.bridge.api.EngineEvent
import com.briannunez.earshot.bridge.api.EngineEventKind
import com.briannunez.earshot.bridge.api.PlatformTranscriber
import com.briannunez.earshot.bridge.api.Segment
import com.briannunez.earshot.bridge.api.TranscriptionResult
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

/**
 * Runs the real gomobile library on a device through the public bridge API.
 *
 * It records two seconds of silence, waits for the chunk to be saved, runs
 * one round of background jobs, waits for the fake transcript to be stored,
 * and finds it through search. Any engine error event fails the test.
 */
@RunWith(AndroidJUnit4::class)
class EmulatorSmokeTest {
    private lateinit var dataDir: File
    private val events = LinkedBlockingQueue<EngineEvent>()

    @Before
    fun createDataDir() {
        val filesDir = ApplicationProvider.getApplicationContext<Context>().filesDir
        dataDir = File(filesDir, "smoke-${System.nanoTime()}")
        assertTrue("create $dataDir", dataDir.mkdirs())
    }

    @After
    fun deleteDataDir() {
        dataDir.deleteRecursively()
    }

    @Test
    fun recordsTranscribesAndSearchesOnDevice() {
        val config =
            EngineConfig(
                dataDir = dataDir.absolutePath,
                deviceId = "emulator-smoke",
                serverUrl = "",
                authToken = "",
                sampleRate = SAMPLE_RATE,
                channels = 1,
                sharing = false,
            )
        EarshotBridge.create(config) { events.put(it) }.use { engine ->
            engine.registerTranscriber(FakeTranscriber)
            engine.start()
            val frame = ByteArray(SAMPLE_RATE / FRAMES_PER_SECOND * BYTES_PER_SAMPLE)
            repeat(SECONDS * FRAMES_PER_SECOND) { engine.pushPcm(frame) }
            engine.stop()

            val saved = awaitEvent(EngineEventKind.CHUNK_SAVED)
            assertTrue("chunk_saved has a chunk id", saved.chunkId.isNotEmpty())

            // Runs one round of background jobs now instead of waiting for
            // the engine's periodic tick.
            engine.audioFocusGained()
            val transcribed = awaitEvent(EngineEventKind.TRANSCRIPT_SAVED)
            assertEquals(saved.chunkId, transcribed.chunkId)

            val hits = engine.search(QUERY, limit = 10)
            assertNotNull("search hit for the saved chunk: $hits", hits.firstOrNull { it.chunkId == saved.chunkId })
        }
    }

    /** Returns the next event of [kind], failing on an error event or timeout. */
    private fun awaitEvent(kind: EngineEventKind): EngineEvent {
        val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(EVENT_TIMEOUT_SECONDS)
        while (true) {
            val remaining = deadline - System.nanoTime()
            val event =
                events.poll(remaining, TimeUnit.NANOSECONDS)
                    ?: throw AssertionError("no ${kind.wire} event within ${EVENT_TIMEOUT_SECONDS}s")
            if (event.kind == EngineEventKind.ERROR) throw AssertionError("engine error: ${event.message}")
            if (event.kind == kind) return event
        }
    }

    /** Returns a fixed transcript after checking the engine wrote a real WAV file. */
    private object FakeTranscriber : PlatformTranscriber {
        override val engineId: String = "test.emulator.smoke"
        override val engineVersion: String = "1"

        override fun transcribeWav(path: String): TranscriptionResult {
            val wav = File(path)
            check(wav.length() > WAV_HEADER_BYTES) { "$path is ${wav.length()} bytes" }
            return TranscriptionResult(
                language = "en",
                model = "fake",
                text = TRANSCRIPT,
                segments = listOf(Segment(startMs = 0, endMs = SECONDS * MILLIS_PER_SECOND, text = TRANSCRIPT, confidence = 1.0)),
            )
        }
    }

    private companion object {
        const val SAMPLE_RATE = 16_000
        const val BYTES_PER_SAMPLE = 2
        const val FRAMES_PER_SECOND = 10
        const val SECONDS = 2
        const val MILLIS_PER_SECOND = 1_000L
        const val WAV_HEADER_BYTES = 44L
        const val EVENT_TIMEOUT_SECONDS = 30L
        const val TRANSCRIPT = "earshot emulator smoke test"
        const val QUERY = "smoke"
    }
}
