package com.briannunez.earshot.bridge

import com.briannunez.earshot.bridge.api.EngineException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import java.lang.ref.WeakReference
import java.util.concurrent.atomic.AtomicInteger

/** The adapters Go calls on its own threads. None of them may throw a non-Exception. */
@RunWith(RobolectricTestRunner::class)
class GoAdaptersTest {
    @Test
    fun hostForwardsEventsUntilClosed() {
        val received = mutableListOf<String>()
        val host = GoHost { received += it }
        host.onEvent("one")
        host.onEvent(null)
        assertTrue(host.isOpen)
        host.close()
        assertFalse(host.isOpen)
        host.onEvent("late")
        assertEquals(listOf("one", ""), received)
    }

    @Test
    fun hostSwallowsEverythingTheCallbackThrows() {
        val host = GoHost { throw StackOverflowError("callback failed") }
        host.onEvent("event")
        val failing = GoHost { error("callback failed") }
        failing.onEvent("event")
    }

    @Test
    fun hostReleasesTheCallbackOnClose() {
        val (owner, host) = hostOwning()
        assertNotNull(owner.get())
        host.close()
        assertTrue("callback owner was not released", awaitRelease(owner))
    }

    @Test
    fun transcriberReturnsIdentityCapturedAtRegistration() {
        val native = FakeTranscriber()
        val adapter = GoTranscriber(native)
        repeat(3) {
            assertEquals("fake", adapter.engineID())
            assertEquals("9.9", adapter.engineVersion())
        }
        assertEquals(2, native.identityReads.get())
        native.failIdentity = true
        assertEquals("fake", adapter.engineID())
    }

    @Test
    fun transcriberForwardsTheResult() {
        val adapter = GoTranscriber(FakeTranscriber())
        assertEquals("/tmp/a.wav", adapter.transcribeWAV("/tmp/a.wav"))
        assertEquals("", adapter.transcribeWAV(null))
    }

    @Test
    fun transcriberPassesExceptionsThrough() {
        val failure = IllegalStateException("no model")
        val adapter = GoTranscriber(FakeTranscriber(failure = failure))
        assertSame(failure, assertThrows(IllegalStateException::class.java) { adapter.transcribeWAV("x.wav") })
    }

    @Test
    fun transcriberTurnsErrorsIntoExceptions() {
        val failure = StackOverflowError("deep")
        val adapter = GoTranscriber(FakeTranscriber(failure = failure))
        val error = assertThrows(EngineException::class.java) { adapter.transcribeWAV("x.wav") }
        assertSame(failure, error.cause)
        assertTrue(error.message, error.message.orEmpty().startsWith("transcribe: "))
    }

    @Test
    fun closedTranscriberThrowsAndReleases() {
        val (owner, adapter) = transcriberOwning()
        assertTrue(adapter.isOpen)
        adapter.close()
        assertFalse(adapter.isOpen)
        assertTrue("transcriber owner was not released", awaitRelease(owner))
        val error = assertThrows(EngineException::class.java) { adapter.transcribeWAV("x.wav") }
        assertEquals("transcribe: engine closed", error.message)
        assertEquals("owning", adapter.engineID())
    }

    private fun hostOwning(): Pair<WeakReference<Any>, GoHost> {
        val owner = Any()
        return WeakReference(owner) to GoHost { owner.hashCode() }
    }

    private fun transcriberOwning(): Pair<WeakReference<Any>, GoTranscriber> {
        val owner = Any()
        val native =
            object : NativeTranscriber {
                override fun engineId() = "owning"

                override fun engineVersion() = "1.0"

                override fun transcribeWav(path: String) = owner.toString()
            }
        return WeakReference(owner) to GoTranscriber(native)
    }

    private class FakeTranscriber(
        private val failure: Throwable? = null,
    ) : NativeTranscriber {
        val identityReads = AtomicInteger()

        @Volatile var failIdentity = false

        override fun engineId(): String {
            identityReads.incrementAndGet()
            check(!failIdentity) { "identity unavailable" }
            return "fake"
        }

        override fun engineVersion(): String {
            identityReads.incrementAndGet()
            return "9.9"
        }

        override fun transcribeWav(path: String): String {
            failure?.let { throw it }
            return path
        }
    }
}
